package dataasset

import (
	"context"
	"crypto/sha256"
	"database/sql"
	"errors"
	"fmt"
	"github.com/gin-gonic/gin"
	"github.com/google/uuid"
	"sort"
	"strings"
)

type writeObject struct {
	kind, id, owner, table, col, objectID, columnID, mode string
	version                                               int
	base, source, local                                   sql.NullString
}

func loadWriteObject(ctx context.Context, tx *sql.Tx, scope, kind, id string) (writeObject, error) {
	o := writeObject{kind: kind, id: id}
	name, _, e := targetInTable(kind)
	if e != nil {
		return o, e
	}
	from := " FROM asset_tables x JOIN asset_scopes s ON x.scope_id=s.id"
	identity := "s.owner,x.table_name,'-',x.object_id,0"
	if name == "asset_columns" {
		from = " FROM asset_columns x JOIN asset_tables t ON t.id=x.table_id JOIN asset_scopes s ON s.id=t.scope_id AND t.presence='PRESENT' AND t.identity_slot=0"
		identity = "s.owner,t.table_name,x.column_name,t.object_id,x.internal_column_id"
	}
	e = tx.QueryRowContext(ctx, "SELECT "+identity+",x.meaning_mode,x.version,x.base_comment,x.source_comment,x.local_text"+from+" WHERE s.id=:1 AND x.id=:2 AND x.identity_slot=0 AND x.presence='PRESENT' FOR UPDATE OF x.version", scope, id).Scan(&o.owner, &o.table, &o.col, &o.objectID, &o.columnID, &o.mode, &o.version, &o.base, &o.source, &o.local)
	return o, e
}
func (o writeObject) read(ctx context.Context, db queryDB) (sql.NullString, error) {
	var v sql.NullString
	q := "SELECT cm.comments FROM all_objects o JOIN all_tab_comments cm ON cm.owner=o.owner AND cm.table_name=o.object_name WHERE o.owner=:1 AND o.object_name=:2 AND o.object_id=:3 AND o.object_type='TABLE' AND o.subobject_name IS NULL"
	args := []any{o.owner, o.table, o.objectID}
	if o.kind == "COLUMN" {
		q = "SELECT cm.comments FROM all_objects o JOIN all_tab_cols c ON c.owner=o.owner AND c.table_name=o.object_name LEFT JOIN all_col_comments cm ON cm.owner=c.owner AND cm.table_name=c.table_name AND cm.column_name=c.column_name WHERE o.owner=:1 AND o.object_name=:2 AND o.object_id=:3 AND c.column_name=:4 AND c.internal_column_id=:5 AND o.object_type='TABLE' AND o.subobject_name IS NULL"
		args = append(args, o.col, o.columnID)
	}
	err := db.QueryRowContext(ctx, q, args...).Scan(&v)
	return v, err
}
func (o writeObject) path() string {
	path := recIdent(o.owner) + "." + recIdent(o.table)
	if o.kind == "COLUMN" {
		path += "." + recIdent(o.col)
	}
	return path
}
func (o writeObject) statement(target sql.NullString) string {
	return "COMMENT ON " + o.kind + " " + o.path() + " IS '" + strings.ReplaceAll(target.String, "'", "''") + "'"
}
func (o writeObject) desired(action string) (sql.NullString, error) {
	if action == "CLEAR" {
		return sql.NullString{}, nil
	}
	if action != "WRITE" || o.mode != "CUSTOM" || !o.local.Valid || strings.TrimSpace(o.local.String) == "" {
		return sql.NullString{}, invalid("写回需要已保存的非空人工释义，清除源注释请使用 CLEAR")
	}
	return o.local, nil
}
func nullableText(v sql.NullString) any {
	if !v.Valid {
		return nil
	}
	return v.String
}
func openWriter(ctx context.Context, s *Session, scope gin.H) (*sql.DB, func(), error) {
	id, ok := scope["writeDsId"].(string)
	if !ok || id == "" || scope["enabled"] != true {
		return nil, nil, invalid("范围已停用或未配置直连写连接")
	}
	db, done, e := s.Acquire(ctx, id)
	if e != nil {
		return nil, nil, e
	}
	fp, e := ReadFingerprint(ctx, db, "DIRECT")
	if e != nil || fp != scope["targetFingerprint"] {
		done()
		if e != nil {
			return nil, nil, e
		}
		return nil, nil, stale("写连接目标数据库或 PDB 已变化")
	}
	return db, done, nil
}
func checkText(ctx context.Context, db queryDB, v sql.NullString) error {
	if !v.Valid {
		return nil
	}
	if strings.ContainsRune(v.String, 0) {
		return invalid("注释中含不可写字符")
	}
	var n int
	e := db.QueryRowContext(ctx, "SELECT LENGTHB(:1) FROM dual", v.String).Scan(&n)
	if e != nil {
		return e
	}
	if n > 4000 {
		return invalid("源库注释超过 4000 字节")
	}
	return nil
}
func preview(c *gin.Context, s *Session) (any, error) {
	var b struct {
		ScopeID string
		Items   []meaningChange
	}
	if c.ShouldBindJSON(&b) != nil || len(b.Items) == 0 || len(b.Items) > 200 {
		return nil, invalid("请选中 1 至 200 项注释")
	}
	ctx := c.Request.Context()
	scope, e := scopeInfo(ctx, s.DB, s, b.ScopeID, false)
	if e != nil {
		return nil, e
	}
	writer, release, e := openWriter(ctx, s, scope)
	if e != nil {
		return nil, e
	}
	defer release()
	token := uuid.NewString()
	out := []gin.H{}
	e = inTx(ctx, s.DB, func(tx *sql.Tx) error {
		var rid int64
		_, e := tx.ExecContext(ctx, `INSERT INTO asset_runs(scope_id,kind,request_key,actor_id,generation,status,lease_token,lease_until) VALUES(:1,'PREVIEW',:2,:3,:4,'PREVIEW',:5,SYSTIMESTAMP+INTERVAL '10' MINUTE) RETURNING id INTO :6`, b.ScopeID, token, s.Actor, scope["generation"], token, sql.Out{Dest: &rid})
		if e != nil {
			return e
		}
		for _, i := range b.Items {
			o, e := loadWriteObject(ctx, tx, b.ScopeID, i.Type, i.ID)
			if e != nil {
				return e
			}
			target, validation := o.desired(i.Action)
			live, e := o.read(ctx, writer)
			reason := ""
			switch {
			case e == sql.ErrNoRows:
				reason = "源对象身份已变更"
			case e != nil:
				return e
			case o.version != i.Version:
				reason = "本地版本已变化"
			case validation != nil:
				reason = validation.Error()
			case live != target && (live != o.source || o.mode == "CUSTOM" && live != o.base):
				reason = "源注释已变化，请同步并处理冲突"
			}
			if reason == "" {
				if e = checkText(ctx, writer, target); e != nil {
					reason = "注释无法按源库字符集写入，请核对文本长度"
				}
			}
			status := "READY"
			if reason != "" {
				status = "BLOCKED"
			}
			var item int64
			_, e = tx.ExecContext(ctx, `INSERT INTO asset_run_items(run_id,target_type,target_id,expected_version,object_id,internal_column_id,base_text,old_text,desired_text,action,status,error_message) VALUES(:1,:2,:3,:4,:5,:6,:7,:8,:9,:10,:11,:12) RETURNING id INTO :13`, rid, i.Type, i.ID, i.Version, o.objectID, o.columnID, nullableText(o.base), nullableText(live), nullableText(target), i.Action, status, reason, sql.Out{Dest: &item})
			if e != nil {
				return e
			}
			out = append(out, gin.H{"itemId": fmt.Sprint(item), "path": o.path(), "oldText": nullableText(live), "targetText": nullableText(target), "writable": reason == "", "reason": reason})
		}
		return nil
	})
	return gin.H{"previewToken": token, "items": out}, e
}

type submitInput struct {
	PreviewToken, RequestKey string
	ItemIDs                  []string
}

func submitWrite(c *gin.Context, s *Session) (any, error) {
	var b submitInput
	if c.ShouldBindJSON(&b) != nil {
		return nil, invalid("写回请求无效")
	}
	id, e := enqueueWrite(c.Request.Context(), s, b, false)
	return gin.H{"runId": id}, e
}

// Retry copies only recoverable items. Both paths retain the original fixed
// versions, identities and baseline values, including after a process restart.
func enqueueWrite(ctx context.Context, s *Session, b submitInput, retry bool) (string, error) {
	if len(b.ItemIDs) == 0 || len(b.ItemIDs) > 200 || b.RequestKey == "" || len(b.RequestKey) > 128 {
		return "", invalid("请选择写回项并提供请求键")
	}
	ids := append([]string(nil), b.ItemIDs...)
	sort.Strings(ids)
	for i, id := range ids {
		if !validAssetID(id) || i > 0 && id == ids[i-1] {
			return "", invalid("写回项 ID 无效或重复")
		}
	}
	hash := fmt.Sprintf("%x", sha256.Sum256([]byte(b.PreviewToken+"/"+strings.Join(ids, ","))))
	var result string
	e := inTx(ctx, s.DB, func(tx *sql.Tx) error {
		var src, scope string
		where := "kind='PREVIEW' AND lease_token=:1 AND actor_id=:2"
		args := []any{b.PreviewToken, s.Actor}
		if retry {
			where = "kind='WRITEBACK' AND id=:1 AND status IN ('PARTIAL','FAILED')"
			args = args[:1]
		}
		e := tx.QueryRowContext(ctx, "SELECT id,scope_id FROM asset_runs WHERE "+where, args...).Scan(&src, &scope)
		if e == sql.ErrNoRows {
			return stale("预览凭据或原任务无效")
		}
		if e != nil {
			return e
		}
		r, e := scopeInfo(ctx, tx, s, scope, true)
		if e != nil {
			return e
		}
		var prev string
		e = tx.QueryRowContext(ctx, "SELECT id,request_hash FROM asset_runs WHERE kind='WRITEBACK' AND actor_id=:1 AND request_key=:2", s.Actor, b.RequestKey).Scan(&result, &prev)
		if e == nil {
			if prev != hash {
				return stale("请求键已用于其他内容")
			}
			return nil
		}
		if e != sql.ErrNoRows {
			return e
		}
		if r["enabled"] != true || r["writeDsId"] == nil {
			return invalid("范围未启用写连接")
		}
		if !retry {
			var n int
			if e = tx.QueryRowContext(ctx, "SELECT count(*) FROM asset_runs WHERE id=:1 AND lease_until>SYSTIMESTAMP AND generation=:2", src, r["generation"]).Scan(&n); e != nil {
				return e
			}
			if n == 0 {
				return stale("预览已过期，请重新比较")
			}
		}
		var busy int
		if e = tx.QueryRowContext(ctx, "SELECT COUNT(*) FROM asset_runs WHERE scope_id=:1 AND status IN ('QUEUED','RUNNING')", scope).Scan(&busy); e != nil {
			return e
		}
		if busy > 0 {
			return stale("该范围已有任务执行中")
		}
		var rid int64
		_, e = tx.ExecContext(ctx, `INSERT INTO asset_runs(scope_id,kind,request_key,request_hash,actor_id,generation) VALUES(:1,'WRITEBACK',:2,:3,:4,:5) RETURNING id INTO :6`, scope, b.RequestKey, hash, s.Actor, r["generation"], sql.Out{Dest: &rid})
		if e != nil {
			return e
		}
		result = fmt.Sprint(rid)
		status := "READY"
		if retry {
			status = "FAILED"
		}
		for _, id := range ids {
			res, e := tx.ExecContext(ctx, `INSERT INTO asset_run_items(run_id,target_type,target_id,expected_version,object_id,internal_column_id,base_text,old_text,desired_text,action,status) SELECT :1,target_type,target_id,expected_version,object_id,internal_column_id,base_text,old_text,desired_text,action,'QUEUED' FROM asset_run_items i WHERE run_id=:2 AND i.id=:3 AND i.status=:4
 AND ((i.target_type='COLUMN' AND EXISTS (SELECT 1 FROM asset_columns c WHERE c.id=i.target_id AND c.presence='PRESENT' AND c.version=i.expected_version AND c.internal_column_id=i.internal_column_id))
 OR (i.target_type='TABLE' AND EXISTS (SELECT 1 FROM asset_tables t WHERE t.id=i.target_id AND t.presence='PRESENT' AND t.version=i.expected_version AND t.object_id=i.object_id)))`, rid, src, id, status)
			if e != nil {
				return e
			}
			n, e := res.RowsAffected()
			if e != nil {
				return e
			}
			if n != 1 {
				return stale("所选项或释义版本已变化，请重新预览")
			}
		}
		return audit(ctx, tx, scope, s.Actor, "RUN", result, "WRITEBACK_SUBMIT", gin.H{"sourceRun": src}, gin.H{"itemIds": ids})
	})
	return result, e
}

var errWriterDenied = errors.New("写回权限已撤销")
