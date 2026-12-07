package dataasset

import (
	"github.com/gin-gonic/gin"
	"strings"
)

const runFields = `TO_CHAR(r.id) "id",TO_CHAR(r.scope_id) "scopeId",TO_CHAR(r.table_id) "tableId",r.kind "kind",r.status "status",r.generation "generation",r.error_code "errorCode",r.error_message "errorMessage",r.started_at "startedAt",r.finished_at "finishedAt",r.attempt "attempt",r.counts_json "counts"`
const runJoin = " FROM asset_runs r JOIN asset_scopes s ON s.id=r.scope_id "

func pull(c *gin.Context, s *Session) (any, error) {
	var b struct {
		ScopeID, TableID, RequestKey string
		ConfirmEmpty                 bool
	}
	if c.ShouldBindJSON(&b) != nil {
		return nil, invalid("采集参数无效")
	}
	ctx := c.Request.Context()
	if _, e := scopeInfo(ctx, s.DB, s, b.ScopeID, false); e != nil {
		return nil, e
	}
	if b.ConfirmEmpty {
		if !s.Admin {
			return nil, apiError{403, "确认空范围需要管理权限", nil}
		}
		if b.TableID != "" {
			return nil, invalid("仅全量范围可确认空清单")
		}
		id, e := EnqueueConfirmedEmptyPull(ctx, s.DB, b.ScopeID, s.Actor, b.RequestKey)
		return gin.H{"runId": id}, e
	}
	id, e := EnqueuePull(ctx, s.DB, b.ScopeID, b.TableID, s.Actor, b.RequestKey)
	return gin.H{"runId": id}, e
}
func runs(c *gin.Context, s *Session) (any, error) {
	var p params
	where := " WHERE r.kind<>'PREVIEW' AND " + p.scope("s", s.Roles)
	if v := c.Query("scopeId"); v != "" {
		where += " AND s.id=" + p.bind(v)
	}
	id := c.Param("id")
	if id == "" {
		return catPage(c, s.DB, runFields, runJoin+where, "r.id DESC", p, 0, c.Query("cursor"))
	}
	where += " AND r.id=" + p.bind(id)
	r, e := assetOne(c.Request.Context(), s.DB, "SELECT "+runFields+runJoin+where, p...)
	if e != nil {
		return nil, e
	}
	if !strings.HasSuffix(c.FullPath(), "/items") {
		return r, nil
	}
	itemParams := params{id}
	itemsFrom := " FROM asset_run_items i WHERE i.run_id=:1"
	if status := c.Query("status"); status != "" {
		itemsFrom += " AND i.status=" + itemParams.bind(status)
	}
	return catPage(c, s.DB, `TO_CHAR(i.id) "id",TO_CHAR(i.target_id) "targetId",i.target_type "type",i.action "action",i.old_text "oldText",i.desired_text "targetText",i.readback_text "readbackText",i.status "status",i.error_message "reason",CASE WHEN i.target_type='TABLE' THEN (SELECT t.table_name FROM asset_tables t WHERE t.id=i.target_id) ELSE (SELECT t.table_name||'.'||c.column_name FROM asset_columns c JOIN asset_tables t ON t.id=c.table_id WHERE c.id=i.target_id) END "path"`, itemsFrom, "i.id", itemParams, 0, c.Query("cursor"))
}
