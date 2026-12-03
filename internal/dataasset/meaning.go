package dataasset

import (
	"context"
	"database/sql"
	"fmt"

	"github.com/gin-gonic/gin"
)

type meaningChange struct {
	Type, ID, Action, Text string
	Version                int
}

func targetInTable(kind string) (string, string, error) {
	switch kind {
	case "TABLE":
		return "asset_tables", "id", nil
	case "COLUMN":
		return "asset_columns", "table_id", nil
	}
	return "", "", invalid("释义对象类型无效")
}
func lockMeaning(ctx context.Context, tx *sql.Tx, kind, table, id string) (gin.H, error) {
	name, parent, e := targetInTable(kind)
	if e != nil {
		return nil, e
	}
	row, e := assetOne(ctx, tx, "SELECT "+meaningFields("x")+" FROM "+name+" x WHERE x.id=:1 AND x."+parent+"=:2 FOR UPDATE", id, table)
	if e == nil {
		markDiff(row)
	}
	return row, e
}
func saveMeanings(c *gin.Context, s *Session) (any, error) {
	var body struct{ Items []meaningChange }
	if c.ShouldBindJSON(&body) != nil || len(body.Items) == 0 || len(body.Items) > 1000 {
		return nil, invalid("请选择要保存的表或字段")
	}
	ctx := c.Request.Context()
	table := c.Param("id")
	out := []gin.H{}
	e := inTx(ctx, s.DB, func(tx *sql.Tx) error {
		t, e := tableInfo(ctx, tx, s, table)
		if e != nil {
			return e
		}
		for _, item := range body.Items {
			old, e := lockMeaning(ctx, tx, item.Type, table, item.ID)
			if e != nil {
				return e
			}
			if old["version"] != item.Version {
				return apiError{409, "字段释义已更新", gin.H{"conflicts": []gin.H{{"type": item.Type, "id": item.ID, "expectedVersion": item.Version, "currentVersion": old["version"], "currentText": old["effectiveText"]}}}}
			}
			mode := "CUSTOM"
			var local any = item.Text
			base := old["sourceComment"]
			switch item.Action {
			case "SET":
			case "KEEP_LOCAL":
				if old["mode"] != "CUSTOM" {
					return invalid("当前没有人工释义")
				}
				local = old["localText"]
			case "FOLLOW":
				mode = "FOLLOW"
				local = nil
				base = nil
			default:
				return invalid("不支持的释义操作")
			}
			name, _, _ := targetInTable(item.Type)
			_, e = tx.ExecContext(ctx, "UPDATE "+name+" SET meaning_mode=:1,local_text=:2,base_comment=:3,updated_by=:4,updated_at=SYSTIMESTAMP,version=version+1 WHERE id=:5", mode, meaningLOB(local), meaningLOB(base), s.Actor, item.ID)
			if e != nil {
				return e
			}
			updated, e := lockMeaning(ctx, tx, item.Type, table, item.ID)
			if e != nil {
				return e
			}
			updated["type"] = item.Type
			if e = audit(ctx, tx, fmt.Sprint(t["scopeId"]), s.Actor, item.Type, item.ID, item.Action, old, updated); e != nil {
				return e
			}
			out = append(out, updated)
		}
		return nil
	})
	return gin.H{"items": out}, e
}

func meaningLOB(value any) any { s, _ := value.(string); return textLob(s) }
