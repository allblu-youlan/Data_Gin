package dataasset

import (
	"bytes"
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"github.com/gin-gonic/gin"
	"net/http/httptest"
	"testing"
)

// The two local databases exercise independent DDL commits and catalog transactions.
// A source-side trigger denies one column, and a second session changes another.
func TestWritebackPreviewPartialReadbackAndRetry(t *testing.T) {
	ctx := t.Context()
	catalog := retailDB(t, retailAssetSchema+`
 ALTER TABLE asset_scopes ADD write_ds_id TEXT;
 ALTER TABLE asset_scopes ADD last_success_at;
 ALTER TABLE asset_scopes ADD version DEFAULT 1;
 ALTER TABLE asset_tables ADD identity_slot DEFAULT 0;
 ALTER TABLE asset_columns ADD identity_slot DEFAULT 0;
 ALTER TABLE asset_columns ADD source_observed_at;
 CREATE TABLE asset_runs(id INTEGER PRIMARY KEY,scope_id TEXT,actor_id TEXT,kind,request_key,request_hash,generation,status DEFAULT 'QUEUED',lease_token,lease_until,counts_json,started_at,finished_at,attempt DEFAULT 0);
 CREATE TABLE asset_run_items(id INTEGER PRIMARY KEY,run_id INTEGER,target_type,target_id TEXT,expected_version,object_id TEXT,internal_column_id TEXT,base_text,old_text,desired_text,action,status,error_message,readback_text);
 INSERT INTO asset_tables(id,scope_id,table_name,object_id,presence) VALUES('7','1','REGIONS','123','PRESENT');
 INSERT INTO asset_scope_roles VALUES('1','9',null);
 `)
	source := retailDB(t, `CREATE TABLE dual(id);INSERT INTO dual VALUES(1);
 CREATE TABLE v$database(dbid,db_unique_name);INSERT INTO v$database VALUES(101,'TEST');
 CREATE TABLE global_name(global_name);INSERT INTO global_name VALUES('TESTPDB');
 CREATE TABLE all_objects(owner,object_name,object_type,subobject_name,object_id TEXT);INSERT INTO all_objects VALUES('SHOP','REGIONS','TABLE',null,'123');
 CREATE TABLE all_tab_cols(owner,table_name,column_name,internal_column_id TEXT);
 CREATE TABLE all_col_comments(owner,table_name,column_name,comments);
 CREATE TRIGGER refuse_update BEFORE UPDATE ON all_col_comments WHEN NEW.column_name='NO_GRANT' BEGIN SELECT RAISE(ABORT,'simulated permission denied');END;
 `)
	fp, e := ReadFingerprint(ctx, source, "DIRECT")
	if e != nil {
		t.Fatal(e)
	}
	retailExec(t, catalog, "INSERT INTO asset_scopes(id,owner,read_ds_id,write_ds_id,access_path,target_fingerprint,enabled) VALUES('1','SHOP','5','6','DIRECT',:1,1)", fp)
	var changes []gin.H
	for i, col := range []string{"REGION_NAME", "NO_GRANT", "CONCURRENT"} {
		id := fmt.Sprint(i + 1)
		retailExec(t, source, "INSERT INTO all_col_comments VALUES('SHOP','REGIONS',:1,'区域')", col)
		retailExec(t, source, "INSERT INTO all_tab_cols VALUES('SHOP','REGIONS',:1,:2)", col, id)
		retailExec(t, catalog, "INSERT INTO asset_columns(id,table_id,column_name,internal_column_id,version,source_comment,base_comment,meaning_mode,local_text,presence) VALUES(:1,'7',:2,:3,2,'区域','区域','CUSTOM','销售区域名称','PRESENT')", id, col, id)
		changes = append(changes, gin.H{"type": "COLUMN", "id": id, "version": 2, "action": "WRITE"})
	}
	s := &Session{DB: catalog, Actor: "42", Roles: []string{"9"}, Acquire: func(_ context.Context, id string) (*sql.DB, func(), error) {
		if id != "6" {
			t.Fatalf("unexpected write datasource %s", id)
		}
		return source, func() {}, nil
	}}
	invoke := func(fn endpoint, b any) any {
		t.Helper()
		payload, _ := json.Marshal(b)
		c, _ := gin.CreateTestContext(httptest.NewRecorder())
		c.Request = httptest.NewRequest("POST", "/", bytes.NewReader(payload))
		r, e := fn(c, s)
		if e != nil {
			t.Fatal(e)
		}
		return r
	}
	pv := invoke(preview, gin.H{"scopeId": "1", "items": changes}).(gin.H)
	selected := []string{}
	for _, i := range pv["items"].([]gin.H) {
		if i["writable"] != true || i["oldText"] != "区域" {
			t.Fatal(i)
		}
		selected = append(selected, i["itemId"].(string))
	}
	body := submitInput{PreviewToken: pv["previewToken"].(string), ItemIDs: selected, RequestKey: "three-fields"}
	run := invoke(submitWrite, body).(gin.H)["runId"].(string)
	if got := invoke(submitWrite, body).(gin.H)["runId"]; got != run {
		t.Fatal("相同请求没有复用批次", got)
	}
	retailExec(t, source, "UPDATE all_col_comments SET comments='DBA 修改' WHERE column_name='CONCURRENT'")
	worker := func() {
		t.Helper()
		handled, e := ProcessNextWrite(ctx, catalog, func(context.Context, string) (*Session, error) { return s, nil })
		if e != nil || !handled {
			t.Fatalf("worker %v %v", handled, e)
		}
	}
	for range changes {
		worker()
	}
	var state string
	if e = catalog.QueryRow("SELECT status FROM asset_runs WHERE id=:1", run).Scan(&state); e != nil || state != "PARTIAL" {
		t.Fatal(state, e)
	}
	states := []string{"APPLIED", "FAILED", "CONFLICT"}
	live := []string{"销售区域名称", "区域", "DBA 修改"}
	failedID := ""
	for i, col := range []string{"REGION_NAME", "NO_GRANT", "CONCURRENT"} {
		var st, readback, itemID, direct string
		e = catalog.QueryRow("SELECT status,readback_text,id FROM asset_run_items WHERE run_id=:1 AND target_id=:2", run, fmt.Sprint(i+1)).Scan(&st, &readback, &itemID)
		if e != nil || st != states[i] || readback != live[i] {
			t.Fatal(st, readback, e)
		}
		if e = source.QueryRow("SELECT comments FROM all_col_comments WHERE column_name=:1", col).Scan(&direct); e != nil || direct != readback {
			t.Fatal(direct, e)
		}
		if st == "FAILED" {
			failedID = itemID
		}
	}
	retailExec(t, source, "DROP TRIGGER refuse_update")
	retryID, e := enqueueWrite(ctx, s, submitInput{PreviewToken: run, ItemIDs: []string{failedID}, RequestKey: "retry-failed"}, true)
	if e != nil {
		t.Fatal(e)
	}
	// Simulate a process loss after source DDL but before catalog accounting.
	item, claimed, err := claimWriteItem(ctx, catalog, retryID, "lost-worker")
	if err != nil || !claimed {
		t.Fatal(claimed, err)
	}
	retailExec(t, source, "UPDATE all_col_comments SET comments='销售区域名称' WHERE column_name='NO_GRANT'")
	retailExec(t, catalog, "UPDATE asset_runs SET lease_until='2000-01-01' WHERE id=:1", retryID)
	retailExec(t, catalog, "UPDATE asset_columns SET version=version+1,local_text='更新的本地标题' WHERE id='2'")
	worker()
	var recovered, latest string
	if e = catalog.QueryRow("SELECT status FROM asset_run_items WHERE id=:1", item.id).Scan(&recovered); e != nil || recovered != "ALREADY_APPLIED" {
		t.Fatal(recovered, e)
	}
	if e = catalog.QueryRow("SELECT local_text FROM asset_columns WHERE id='2'").Scan(&latest); e != nil || latest != "更新的本地标题" {
		t.Fatal(latest, e)
	}
	if e = catalog.QueryRow("SELECT status FROM asset_runs WHERE id=:1", retryID).Scan(&state); e != nil || state != "SUCCEEDED" {
		t.Fatal(state, e)
	}
	// An edit after a preview must reject submission before any new job can run.
	fresh := invoke(preview, gin.H{"scopeId": "1", "items": []gin.H{{"type": "COLUMN", "id": "1", "version": 3, "action": "WRITE"}}}).(gin.H)
	retailExec(t, catalog, "UPDATE asset_columns SET version=version+1 WHERE id=1")
	_, e = enqueueWrite(ctx, s, submitInput{PreviewToken: fresh["previewToken"].(string), ItemIDs: []string{fresh["items"].([]gin.H)[0]["itemId"].(string)}, RequestKey: "stale"}, false)
	var problem apiError
	if !errors.As(e, &problem) || problem.status != 409 {
		t.Fatal("提交过期预览未拒绝", e)
	}

}
