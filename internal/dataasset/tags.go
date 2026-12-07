package dataasset

import (
	"database/sql"
	"fmt"
	"github.com/gin-gonic/gin"
	"strings"
)

const tagFields = `TO_CHAR(id) "id",TO_CHAR(parent_id) "parentId",name "name",sort_order "sort",version "version"`

func tags(c *gin.Context, s *Session) (any, error) {
	return catPage(c, s.DB, tagFields, " FROM asset_tags ", "parent_id,sort_order,name,id", nil, 0, c.Query("cursor"))
}
func changeTag(c *gin.Context, s *Session) (any, error) { return mutateTag(c, s, false) }
func deleteTag(c *gin.Context, s *Session) (any, error) { return mutateTag(c, s, true) }
func mutateTag(c *gin.Context, s *Session, remove bool) (any, error) {
	var b struct {
		Name     *string
		ParentID *string
		Version  int
		Sort     *int
	}
	if remove && c.Query("version") != "" {
		if _, err := fmt.Sscan(c.Query("version"), &b.Version); err != nil {
			return nil, invalid("标签版本无效")
		}
	} else if c.ShouldBindJSON(&b) != nil {
		return nil, invalid("标签参数无效")
	}
	ctx := c.Request.Context()
	id := c.Param("id")
	var out gin.H
	e := inTx(ctx, s.DB, func(tx *sql.Tx) error {
		// Tree edits are infrequent. Serialize them across replicas to prevent two concurrent moves forming a cycle.
		if _, e := tx.ExecContext(ctx, "LOCK TABLE asset_tags IN EXCLUSIVE MODE"); e != nil {
			return e
		}
		name := ""
		parent := "0"
		sort := 0
		if id != "" {
			r, e := assetOne(ctx, tx, "SELECT "+tagFields+" FROM asset_tags WHERE id=:1", id)
			if e != nil {
				return e
			}
			if r["version"] != b.Version {
				return stale("标签已更新")
			}
			name = fmt.Sprint(r["name"])
			parent = fmt.Sprint(r["parentId"])
			sort = r["sort"].(int)
		}
		if remove {
			var children, bindings int
			e := tx.QueryRowContext(ctx, "SELECT (SELECT COUNT(*) FROM asset_tags WHERE parent_id=:1),(SELECT COUNT(*) FROM asset_table_tags WHERE tag_id=:2) FROM dual", id, id).Scan(&children, &bindings)
			if e != nil {
				return e
			}
			if children+bindings > 0 {
				return apiError{409, "请先移动子标签或解除表绑定", gin.H{"children": children, "bindings": bindings}}
			}
			_, e = tx.ExecContext(ctx, "DELETE FROM asset_tags WHERE id=:1", id)
			return e
		}
		if b.Name != nil {
			name = strings.TrimSpace(*b.Name)
		}
		if b.ParentID != nil {
			parent = *b.ParentID
		}
		if b.Sort != nil {
			sort = *b.Sort
		}
		if name == "" || parent == "" {
			return invalid("标签名称或父节点为空")
		}
		if parent != "0" {
			var found int
			if e := tx.QueryRowContext(ctx, "SELECT 1 FROM asset_tags WHERE id=:1", parent).Scan(&found); e != nil {
				return e
			}
			if id != "" {
				var n int
				if e := tx.QueryRowContext(ctx, "SELECT COUNT(*) FROM (SELECT id FROM asset_tags START WITH id=:1 CONNECT BY PRIOR id=parent_id) WHERE id=:2", id, parent).Scan(&n); e != nil {
					return e
				}
				if n > 0 {
					return invalid("不能移动到自身或子标签下")
				}
			}
		}
		if id == "" {
			var n int64
			_, e := tx.ExecContext(ctx, "INSERT INTO asset_tags(name,parent_id,sort_order) VALUES(:1,:2,:3) RETURNING id INTO :4", name, parent, sort, sql.Out{Dest: &n})
			if e != nil {
				return e
			}
			id = fmt.Sprint(n)
		} else {
			_, e := tx.ExecContext(ctx, "UPDATE asset_tags SET name=:1,parent_id=:2,sort_order=:3,version=version+1 WHERE id=:4", name, parent, sort, id)
			if e != nil {
				return e
			}
		}
		var e error
		out, e = assetOne(ctx, tx, "SELECT "+tagFields+" FROM asset_tags WHERE id=:1", id)
		return e
	})
	return out, e
}
func tableTags(c *gin.Context, s *Session) (any, error) {
	var b struct {
		TableIDs, AddTagIDs, RemoveTagIDs []string
		Versions                          map[string]int
	}
	if c.ShouldBindJSON(&b) != nil || len(b.TableIDs) == 0 {
		return nil, invalid("请选择表与标签")
	}
	ctx := c.Request.Context()
	e := inTx(ctx, s.DB, func(tx *sql.Tx) error {
		for _, id := range b.TableIDs {
			t, e := tableInfo(ctx, tx, s, id)
			if e != nil {
				return e
			}
			res, e := tx.ExecContext(ctx, "UPDATE asset_tables SET tag_version=tag_version+1 WHERE id=:1 AND tag_version=:2", id, b.Versions[id])
			if e != nil {
				return e
			}
			n, e := res.RowsAffected()
			if e != nil {
				return e
			}
			if n != 1 {
				return stale("表标签已更新")
			}
			for _, tag := range b.RemoveTagIDs {
				if _, e = tx.ExecContext(ctx, "DELETE FROM asset_table_tags WHERE table_id=:1 AND tag_id=:2", id, tag); e != nil {
					return e
				}
			}
			for _, tag := range b.AddTagIDs {
				if _, e = tx.ExecContext(ctx, `INSERT INTO asset_table_tags(table_id,tag_id,created_by) SELECT :1,:2,:3 FROM dual WHERE NOT EXISTS (SELECT 1 FROM asset_table_tags WHERE table_id=:4 AND tag_id=:5)`, id, tag, s.Actor, id, tag); e != nil {
					return e
				}
			}
			if e = audit(ctx, tx, fmt.Sprint(t["scopeId"]), s.Actor, "TABLE", id, "TAG", nil, b); e != nil {
				return e
			}
		}
		return nil
	})
	return gin.H{"tableIds": b.TableIDs}, e
}
