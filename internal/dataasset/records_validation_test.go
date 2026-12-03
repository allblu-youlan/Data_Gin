package dataasset

import (
	"context"
	"database/sql"
	"errors"
	"github.com/gin-gonic/gin"
	"net/http/httptest"
	"os/exec"
	"strings"
	"testing"
)

func TestRecordEndpointsRejectMalformedRequests(t *testing.T) {
	s := &Session{Close: func() {}}
	g := gin.New()
	var granted string
	RegisterRecords(g.Group(""), Access{Open: func(*gin.Context) (*Session, error) { return s, nil }, Require: func(code string) gin.HandlerFunc { return func(c *gin.Context) { granted = code } }})
	tests := []struct{ path, body, permission string }{
		{"/systems/X/members/1/rows/search", "{}", "asset.records.read"},
		{"/systems/1/members/1/rows/search", `{"limit":101}`, "asset.records.read"},
		{"/systems/1/members/1/rows/search", `{"filters":[{"columnId":"abc","value":"x"}]}`, "asset.records.read"},
		{"/systems/1/members/1/rows/search", `{"sql":"SELECT * FROM ANY_TABLE"}`, "asset.records.read"},
		{"/systems/1/members/1/rows/search", `{}{}`, "asset.records.read"},
		{"/systems/1/members/1/rows/detail", `{"rowRef":"` + strings.Repeat("x", 260<<10) + `"}`, "asset.records.read"},
		{"/systems", `{"systemCode":"x","name":"` + strings.Repeat("字", 201) + `"}`, "asset.admin"},
	}
	for _, tt := range tests {
		w := httptest.NewRecorder()
		g.ServeHTTP(w, httptest.NewRequest("POST", tt.path, strings.NewReader(tt.body)))
		if w.Code != 400 || granted != tt.permission {
			t.Fatalf("%s got %d perm %s", tt.path, w.Code, granted)
		}
	}
}
func TestRecordAdminScopeAndCandidateDatabaseIdentity(t *testing.T) {
	if _, e := exec.LookPath("python3"); e != nil {
		t.Skip("Python SQLite fixture unavailable")
	}
	db := retailDB(t, `
 CREATE TABLE asset_systems(id TEXT,enabled,updated_by);
 CREATE TABLE asset_scopes(id TEXT,owner,enabled,read_ds_id,access_path,target_fingerprint);
 CREATE TABLE asset_tables(id TEXT,scope_id TEXT,table_name,object_id,presence);
 CREATE TABLE asset_system_tables(id TEXT,system_id TEXT,table_id TEXT,display_name,browse_enabled,row_key_json,display_columns_json,version,sort_json);
 CREATE TABLE asset_scope_roles(scope_id TEXT,role_id TEXT);
 CREATE TABLE asset_constraints(id TEXT,scope_id TEXT,owner,constraint_name,table_id TEXT,r_owner,r_constraint_name,constraint_type,status,validated);
 CREATE TABLE asset_constraint_columns(constraint_id TEXT,column_id TEXT,position);
 INSERT INTO asset_systems VALUES('1',1,'7');
 INSERT INTO asset_scopes VALUES('1','SALES',1,'1','DIRECT','dbA'),('2','BASE',1,'2','DIRECT','dbB');
 INSERT INTO asset_tables VALUES('1','1','ORDERS',111,'PRESENT'),('2','2','CUSTOMERS',112,'PRESENT');
 INSERT INTO asset_system_tables VALUES('1','1','1','订单',1,'["11"]','["11"]',1,NULL),('2','1','2','客户',1,'["21"]','["21"]',1,NULL);
 INSERT INTO asset_scope_roles VALUES('1','10');
 INSERT INTO asset_constraints VALUES('11','1','SALES','FK_CUSTOMER','1','BASE','PK_CUSTOMER','R','ENABLED','VALIDATED'),('21','2','BASE','PK_CUSTOMER','2',NULL,NULL,'P','ENABLED','VALIDATED');
 INSERT INTO asset_constraint_columns VALUES('11','11',1),('21','21',1);
 `)
	s := &Session{DB: db, Actor: "7", Roles: []string{"10"}}
	ctx := context.Background()
	if _, e := recSaveSystem(ctx, s, "1", recSystem{Code: "X", Name: "X", Enabled: false, Version: 1}); !errors.Is(e, sql.ErrNoRows) {
		t.Fatalf("PATCH across hidden scope: %v", e)
	}
	retailExec(t, db, "INSERT INTO asset_scope_roles VALUES('2','10')")
	if e := recAdminSystem(ctx, s, "1"); e != nil {
		t.Fatal(e)
	}
	candidates, e := recCandidates(ctx, s, "1")
	if e != nil || len(candidates) != 0 {
		t.Fatal("cross-database candidate", candidates, e)
	}
	retailExec(t, db, "UPDATE asset_scopes SET target_fingerprint='dbA' WHERE id='2'")
	candidates, e = recCandidates(ctx, s, "1")
	if e != nil || len(candidates) != 1 || candidates[0].From != "1" || candidates[0].To != "2" {
		t.Fatal(candidates, e)
	}
}

func TestDeclaredRecordKeyRequiresWholeNonNullConstraint(t *testing.T) {
	if _, e := exec.LookPath("python3"); e != nil {
		t.Skip("Python SQLite fixture unavailable")
	}
	db := retailDB(t, `
 CREATE TABLE all_constraints(owner,constraint_name,table_name,constraint_type,status,validated);
 CREATE TABLE all_cons_columns(owner,constraint_name,table_name,column_name);
 CREATE TABLE all_tab_cols(owner,table_name,column_name,nullable);
 INSERT INTO all_constraints VALUES('S','U_CUSTOMER','Orders','U','ENABLED','VALIDATED');
 INSERT INTO all_cons_columns VALUES('S','U_CUSTOMER','Orders','ORG'),('S','U_CUSTOMER','Orders','CUSTOMER_ID');
 INSERT INTO all_tab_cols VALUES('S','Orders','ORG','N'),('S','Orders','CUSTOMER_ID','N');
 `)
	table := sampleRecTable()
	ctx := context.Background()
	check := func(want bool) {
		t.Helper()
		got, e := recDeclaredKey(ctx, db, "", table)
		if e != nil || got != want {
			t.Fatalf("explicit key %v want %v: %v", table.Keys, want, e)
		}
	}
	check(true)
	table.Keys = []string{"2"}
	check(false)
	table.Keys = []string{"2", "1"}
	check(true)
	retailExec(t, db, "UPDATE all_tab_cols SET nullable='Y' WHERE column_name='ORG'")
	check(false)
}
