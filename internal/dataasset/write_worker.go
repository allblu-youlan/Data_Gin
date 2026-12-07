package dataasset

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"strings"

	"github.com/gin-gonic/gin"
	"github.com/google/uuid"
)

type WorkerSession func(ctx context.Context, actor string) (*Session, error)
type writeItem struct {
	id, kind, target, action, object, column, status string
	version                                          int
	old, desired                                     sql.NullString
}
type writeResult struct {
	status, reason string
	readback       sql.NullString
}

func (i writeItem) reconcile(ctx context.Context, tx *sql.Tx, s *Session, scope gin.H) (writeResult, error) {
	rejected := func(msg string) (writeResult, error) { return writeResult{status: "CONFLICT", reason: msg}, nil }
	o, e := loadWriteObject(ctx, tx, fmt.Sprint(scope["id"]), i.kind, i.target)
	if e == sql.ErrNoRows {
		return rejected("资产或字段已失效，请重新采集")
	}
	if e != nil {
		return writeResult{}, e
	}
	if o.objectID != i.object || o.columnID != i.column {
		return rejected("资产物理身份已变化")
	}
	writer, done, e := openWriter(ctx, s, scope)
	if e != nil {
		return i.unavailable("写连接不可用或目标身份已变化"), nil
	}
	defer done()
	conn, e := writer.Conn(ctx)
	if e != nil {
		return i.unavailable("无法连接写入目标"), nil
	}
	defer conn.Close()
	live, e := o.read(ctx, conn)
	if e == sql.ErrNoRows {
		return rejected("源对象已变化，请重新同步")
	}
	if e != nil {
		return i.unavailable("无法读取源注释"), nil
	}
	applied := "ALREADY_APPLIED"
	if live != i.desired {
		if live != i.old || o.version != i.version {
			return writeResult{"CONFLICT", "本地释义版本或源注释已变化", live}, nil
		}
		if e = checkText(ctx, conn, i.desired); e != nil {
			return writeResult{"FAILED", "注释超长或不符合源库字符集要求", live}, nil
		}
		_, ddlErr := conn.ExecContext(ctx, o.statement(i.desired))
		live, e = o.read(ctx, conn)
		if e != nil {
			return writeResult{"VERIFY_PENDING", "写入结果待重新连接后核验", live}, nil
		}
		if live != i.desired {
			if ddlErr != nil && live == i.old {
				return writeResult{"FAILED", "Oracle 未应用注释，请检查目标账号的 COMMENT 权限与字符限制", live}, nil
			}
			return writeResult{"CONFLICT", "源库回读值与目标不同", live}, nil
		}
		applied = "APPLIED"
	} else if o.version != i.version && o.source == live {
		return writeResult{"ALREADY_APPLIED", "源库已经是目标值", live}, nil
	}
	// A previous process may have completed the DDL before its catalog commit.
	// Keep a newer local edit and its versioned diff when reconciling that result.
	name, _, _ := targetInTable(i.kind)
	patch := "source_comment=:1,base_comment=:2,source_observed_at=SYSTIMESTAMP,version=version+1"
	if i.action == "CLEAR" && o.version == i.version {
		patch += ",meaning_mode='FOLLOW',local_text=NULL"
	}
	_, e = tx.ExecContext(ctx, "UPDATE "+name+" SET "+patch+" WHERE id=:3", nullableText(live), nullableText(live), o.id)
	if e != nil {
		return writeResult{}, e
	}
	_, e = tx.ExecContext(ctx, "UPDATE asset_scopes SET generation=generation+1 WHERE id=:1", scope["id"])
	return writeResult{status: applied, readback: live}, e
}
func (i writeItem) unavailable(msg string) writeResult {
	status := "FAILED"
	if i.status == "VERIFY_PENDING" {
		status = "VERIFY_PENDING"
	}
	return writeResult{status: status, reason: msg}
}

const availableWrite = `kind='WRITEBACK' AND (status='QUEUED' OR (status='RUNNING' AND lease_until<=SYSTIMESTAMP))`

// Mark the item before crossing the catalog/source transaction boundary. If the
// process dies after COMMENT, a replacement knows that a readback is outstanding.
func claimWriteItem(ctx context.Context, db *sql.DB, run, token string) (writeItem, bool, error) {
	var item writeItem
	var claimed bool
	e := inTx(ctx, db, func(tx *sql.Tx) error {
		res, e := tx.ExecContext(ctx, "UPDATE asset_runs SET status='RUNNING',lease_token=:1,lease_until=SYSTIMESTAMP+INTERVAL '45' SECOND,started_at=COALESCE(started_at,SYSTIMESTAMP),attempt=attempt+1 WHERE id=:2 AND "+availableWrite, token, run)
		if e != nil {
			return e
		}
		n, e := res.RowsAffected()
		if e != nil || n != 1 {
			return e
		}
		claimed = true
		e = tx.QueryRowContext(ctx, `SELECT id,target_type,target_id,action,object_id,internal_column_id,status,expected_version,old_text,desired_text FROM asset_run_items WHERE run_id=:1 AND status IN ('QUEUED','VERIFY_PENDING') ORDER BY CASE WHEN status='QUEUED' THEN 0 ELSE 1 END,id FETCH FIRST 1 ROW ONLY`, run).Scan(&item.id, &item.kind, &item.target, &item.action, &item.object, &item.column, &item.status, &item.version, &item.old, &item.desired)
		if e == sql.ErrNoRows {
			return nil
		}
		if e != nil {
			return e
		}
		if item.status == "QUEUED" {
			_, e = tx.ExecContext(ctx, "UPDATE asset_run_items SET status='VERIFY_PENDING' WHERE id=:1", item.id)
		}
		return e
	})
	return item, claimed, e
}

// One item is committed at a time. A live transaction locks the run while
// touching the source. Expired claims can be taken over after a replica exits.
func ProcessNextWrite(ctx context.Context, db *sql.DB, session WorkerSession) (bool, error) {
	var run, actor, scopeID string
	e := db.QueryRowContext(ctx, "SELECT id,actor_id,scope_id FROM asset_runs WHERE "+availableWrite+" ORDER BY id FETCH FIRST 1 ROW ONLY").Scan(&run, &actor, &scopeID)
	if e == sql.ErrNoRows {
		return false, nil
	}
	if e != nil {
		return false, e
	}
	token := uuid.NewString()
	item, claimed, e := claimWriteItem(ctx, db, run, token)
	if !claimed || e != nil {
		return false, e
	}
	s, authErr := session(ctx, actor)
	if authErr != nil && !errors.Is(authErr, errWriterDenied) {
		return true, authErr
	}
	e = inTx(ctx, db, func(tx *sql.Tx) error {
		var lease string
		if e := tx.QueryRowContext(ctx, "SELECT lease_token FROM asset_runs WHERE id=:1 AND status='RUNNING' FOR UPDATE", run).Scan(&lease); e != nil {
			return e
		}
		if lease != token {
			return stale("写回任务已接管")
		}
		var scope gin.H
		var e error
		if authErr == nil {
			// All registered paths to the same physical OWNER share this lock order.
			_, e = assetRows(ctx, tx, `SELECT s.id "id" FROM asset_scopes s WHERE (s.target_fingerprint,s.owner) IN (SELECT target_fingerprint,owner FROM asset_scopes WHERE id=:1) ORDER BY s.id FOR UPDATE`, scopeID)
			if e != nil {
				return e
			}
			scope, e = scopeInfo(ctx, tx, s, scopeID, false)
			if errors.Is(e, sql.ErrNoRows) {
				authErr = errWriterDenied
			} else if e != nil {
				return e
			}
		}
		if authErr != nil {
			_, e = tx.ExecContext(ctx, "UPDATE asset_run_items SET status='FAILED',error_message='写回权限已撤销' WHERE run_id=:1 AND status IN ('QUEUED','VERIFY_PENDING')", run)
			if e != nil {
				return e
			}
		} else if item.id != "" {
			out, e := item.reconcile(ctx, tx, s, scope)
			if e != nil {
				return e
			}
			_, e = tx.ExecContext(ctx, "UPDATE asset_run_items SET status=:1,error_message=:2,readback_text=:3 WHERE id=:4", out.status, out.reason, nullableText(out.readback), item.id)
			if e != nil {
				return e
			}
			if e = audit(ctx, tx, scopeID, actor, item.kind, item.target, "WRITEBACK_RESULT", gin.H{"runId": run, "old": nullableText(item.old), "desired": nullableText(item.desired)}, gin.H{"readback": nullableText(out.readback), "status": out.status}); e != nil {
				return e
			}
		}
		var remaining, pending, success, conflicts, total int
		e = tx.QueryRowContext(ctx, `SELECT COUNT(CASE WHEN status='QUEUED' THEN 1 END),COUNT(CASE WHEN status='VERIFY_PENDING' THEN 1 END),COUNT(CASE WHEN status IN ('APPLIED','ALREADY_APPLIED') THEN 1 END),COUNT(CASE WHEN status='CONFLICT' THEN 1 END),COUNT(*) FROM asset_run_items WHERE run_id=:1`, run).Scan(&remaining, &pending, &success, &conflicts, &total)
		if e != nil {
			return e
		}
		counts, _ := json.Marshal(map[string]int{"total": total, "success": success, "failed": total - remaining - pending - success - conflicts, "conflict": conflicts, "pending": pending, "queued": remaining})
		if remaining+pending > 0 {
			delay := "SYSTIMESTAMP"
			if remaining == 0 {
				delay += " + INTERVAL '30' SECOND"
			}
			_, e = tx.ExecContext(ctx, "UPDATE asset_runs SET counts_json=:1,lease_until="+delay+" WHERE id=:2", string(counts), run)
			return e
		}
		state := "SUCCEEDED"
		if success == 0 {
			state = "FAILED"
		} else if success != total {
			state = "PARTIAL"
		}
		_, e = tx.ExecContext(ctx, "UPDATE asset_runs SET status=:1,counts_json=:2,finished_at=SYSTIMESTAMP,lease_until=NULL WHERE id=:3", state, string(counts), run)
		return e
	})
	return true, e
}
func DeniedWorker() error { return errWriterDenied }

func retry(c *gin.Context, s *Session) (any, error) {
	var b submitInput
	if c.ShouldBindJSON(&b) != nil || strings.TrimSpace(b.RequestKey) == "" {
		return nil, invalid("重试需要新请求键")
	}
	ctx := c.Request.Context()
	id := c.Param("id")
	var p params
	where := " WHERE r.id=" + p.bind(id) + " AND " + p.scope("s", s.Roles)
	r, e := assetOne(ctx, s.DB, "SELECT "+runFields+runJoin+where, p...)
	if e != nil {
		return nil, e
	}
	if r["kind"] == "PULL" {
		if !s.Manage {
			return nil, apiError{403, "需要采集权限", nil}
		}
		if r["status"] != "FAILED" {
			return nil, stale("仅失败的采集任务可重试")
		}
		table, _ := r["tableId"].(string)
		id, e = EnqueuePull(ctx, s.DB, fmt.Sprint(r["scopeId"]), table, s.Actor, b.RequestKey)
	} else if r["kind"] == "WRITEBACK" {
		if !s.Writeback {
			return nil, apiError{403, "需要写回权限", nil}
		}
		b.PreviewToken = id
		id, e = enqueueWrite(ctx, s, b, true)
	} else {
		return nil, invalid("任务类型不支持重试")
	}
	return gin.H{"runId": id}, e
}
