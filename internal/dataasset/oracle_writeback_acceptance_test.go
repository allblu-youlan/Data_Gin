package dataasset

import (
	"bytes"
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"net/http/httptest"
	"testing"

	"github.com/gin-gonic/gin"
	"github.com/google/uuid"
)

// Drives the same endpoint handlers and worker as the application with a
// test-only session. All source DDL is confined to the two retail fixture
// columns in the OWNER whose direct write DSN was explicitly supplied.
func verifyOracleCommentWriteback(t *testing.T, ctx context.Context, asset, reader, writer *sql.DB, scope string, acquire func(context.Context, string) (*sql.DB, func(), error)) {
	t.Helper()
	for _, q := range []string{
		"UPDATE asset_scopes SET write_ds_id=710003 WHERE id=:1",
		"MERGE INTO asset_scope_roles r USING(SELECT :1 scope_id,719999 role_id FROM dual) x ON(x.scope_id=r.scope_id AND x.role_id=r.role_id) WHEN NOT MATCHED THEN INSERT(scope_id,role_id) VALUES(x.scope_id,x.role_id)",
	} {
		if _, e := asset.ExecContext(ctx, q, scope); e != nil {
			t.Fatal(e)
		}
	}
	session := &Session{DB: asset, Actor: "1", Roles: []string{"719999"}, Manage: true, Writeback: true, Acquire: acquire}
	var table string
	if e := asset.QueryRowContext(ctx, "SELECT id FROM asset_tables WHERE scope_id=:1 AND table_name='ASSET_DEMO_REGIONS' AND presence='PRESENT'", scope).Scan(&table); e != nil {
		t.Fatal(e)
	}
	local := []meaningChange{{Type: "COLUMN", Action: "SET", Text: "销售区域名称"}, {Type: "COLUMN", Action: "SET", Text: "销售区域编码"}}
	for i, name := range []string{"REGION_NAME", "REGION_ID"} {
		e := asset.QueryRowContext(ctx, "SELECT id,version FROM asset_columns WHERE table_id=:1 AND presence='PRESENT' AND column_name=:2", table, name).Scan(&local[i].ID, &local[i].Version)
		if e != nil {
			t.Fatal(e)
		}
	}
	invoke := func(method string, handler endpoint, body any) (any, error) {
		t.Helper()
		b, e := json.Marshal(body)
		if e != nil {
			t.Fatal(e)
		}
		c, _ := gin.CreateTestContext(httptest.NewRecorder())
		c.Request = httptest.NewRequest(method, "/", bytes.NewReader(b)).WithContext(ctx)
		c.Request.Header.Set("Content-Type", "application/json")
		c.Params = gin.Params{{Key: "id", Value: table}}
		return handler(c, session)
	}
	if _, e := invoke("PATCH", saveMeanings, gin.H{"items": local}); e != nil {
		t.Fatal(e)
	}
	session.Actor = "2"
	_, conflict := invoke("PATCH", saveMeanings, gin.H{"items": local})
	var errAPI apiError
	if !errors.As(conflict, &errAPI) || errAPI.status != 409 {
		t.Fatal("编辑冲突没有返回 409", conflict)
	}
	session.Actor = "1"
	// Pin an independent read connection throughout the DDL and readback.
	check, e := reader.Conn(ctx)
	if e != nil {
		t.Fatal(e)
	}
	defer check.Close()
	verify := func(name, want string) {
		t.Helper()
		var actual string
		e := check.QueryRowContext(ctx, "SELECT comments FROM user_col_comments WHERE table_name='ASSET_DEMO_REGIONS' AND column_name=:1", name).Scan(&actual)
		if e != nil || actual != want {
			t.Fatalf("%s 注释=%q，期望 %q: %v", name, actual, want, e)
		}
	}
	verify("REGION_NAME", "区域名称")
	verify("REGION_ID", "区域编码")
	for i := range local {
		local[i].Version++
		local[i].Action = "WRITE"
	}
	pr, e := invoke("POST", preview, gin.H{"scopeId": scope, "items": local})
	if e != nil {
		t.Fatal(e)
	}
	data := pr.(gin.H)
	selected := []string{}
	for _, item := range data["items"].([]gin.H) {
		if item["writable"] != true {
			t.Fatal(item)
		}
		selected = append(selected, fmt.Sprint(item["itemId"]))
	}
	runData, e := invoke("POST", submitWrite, submitInput{PreviewToken: data["previewToken"].(string), ItemIDs: selected, RequestKey: uuid.NewString()})
	if e != nil {
		t.Fatal(e)
	}
	run := runData.(gin.H)["runId"]
	// Simulate a concurrent source DBA touching only the second approved item.
	if _, e := writer.ExecContext(ctx, "COMMENT ON COLUMN ASSET_DEMO_REGIONS.REGION_ID IS '外部更新的编码'"); e != nil {
		t.Fatal(e)
	}
	for i := 0; i < 2; i++ {
		handled, e := ProcessNextWrite(ctx, asset, func(_ context.Context, actor string) (*Session, error) {
			if actor != session.Actor {
				return nil, DeniedWorker()
			}
			return session, nil
		})
		if e != nil || !handled {
			t.Fatal("未完成独立写回项目", e)
		}
	}
	verify("REGION_NAME", "销售区域名称")
	verify("REGION_ID", "外部更新的编码")
	var state string
	if e := asset.QueryRowContext(ctx, "SELECT status FROM asset_runs WHERE id=:1", run).Scan(&state); e != nil || state != "PARTIAL" {
		t.Fatal("写回批次状态", state, e)
	}
	for i, want := range []string{"APPLIED", "CONFLICT"} {
		if e := asset.QueryRowContext(ctx, "SELECT status FROM asset_run_items WHERE run_id=:1 AND target_id=:2", run, local[i].ID).Scan(&state); e != nil || state != want {
			t.Fatal("写回明细状态", state, e)
		}
	}
}
