package dataasset

import (
	"bytes"
	"context"
	"database/sql"
	"database/sql/driver"
	"encoding/json"
	"fmt"
	"io"
	"net/http/httptest"
	"os/exec"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"testing"

	"github.com/gin-gonic/gin"
	"github.com/godror/godror"
)

// Exercise real predicates, joins, projections and keyset pagination with two separate
// local SQLite databases. The adapter only translates the Oracle syntax used by this fixture.
const fixtureSQLBridge = `
import json,re,sqlite3,sys
db=sqlite3.connect(sys.argv[1],isolation_level=None)
db.create_function("NVL",2,lambda a,b: b if a is None else a)
db.create_function("TO_CHAR",1,lambda v: str(v) if v is not None else None)
db.create_function("LENGTHB",1,lambda v: len(v.encode("utf-8")))
for line in sys.stdin:
 try:
  q,params=json.loads(line)
  q=re.sub(r"FETCH FIRST (\d+) ROWS? ONLY",r"LIMIT \1",q)
  if q == "LOCK TABLE asset_tags IN EXCLUSIVE MODE":
   q = "UPDATE asset_tags SET id=id WHERE 0"
  q=re.sub(r" FOR UPDATE OF [a-z.]+","",q)
  q=re.sub(r"OFFSET (:\d+) ROWS FETCH NEXT (:\d+) ROWS ONLY",r"LIMIT \2 OFFSET \1",q)
  q=re.sub(r"SELECT id FROM asset_tags START WITH id=(:[0-9]+) CONNECT BY PRIOR id=parent_id",r"WITH RECURSIVE tree(id) AS (SELECT id FROM asset_tags WHERE id=\1 UNION ALL SELECT t.id FROM asset_tags t JOIN tree ON t.parent_id=tree.id) SELECT id FROM tree",q)
  q=re.sub(r"RETURNING id INTO :[0-9]+","",q)
  q=re.sub(r"SYSTIMESTAMP\s*\+\s*INTERVAL '(\d+)' (SECOND|MINUTE)",lambda m:"datetime('now','+"+m[1]+" "+m[2]+"')",q)
  comment=re.fullmatch(r"""COMMENT ON COLUMN "([^"]+)"\."([^"]+)"\."([^"]+)" IS '((?:[^']|'')*)'""",q,re.S)
  if comment:
   owner,table,col,value=comment.groups()
   params=[value.replace("''","'") or None,owner,table,col]
   q="UPDATE all_col_comments SET comments=? WHERE owner=? AND table_name=? AND column_name=?"
  q=q.replace("JSON_OBJECT('elapsedMs' VALUE", "JSON_OBJECT('elapsedMs',").replace(" FOR UPDATE", "").replace("SYSTIMESTAMP","CURRENT_TIMESTAMP")
  if q.startswith("--setup"):
   db.executescript(q)
   result={}
  else:
   cur=db.execute(q,params)
   result={"Affected":cur.rowcount,"LastID":cur.lastrowid}
   if cur.description: result.update(Names=[c[0] for c in cur.description],Rows=cur.fetchall())
 except Exception as e: result={"Error":str(e)}
 print(json.dumps(result),flush=True)
`

type retailFixtureConn struct {
	process *exec.Cmd
	input   io.WriteCloser
	encode  *json.Encoder
	decode  *json.Decoder
}
type retailFixtureDriver struct{}
type retailRows struct {
	Names    []string
	Rows     [][]any
	LastID   int64
	Affected int64
	Error    string
}

func (retailFixtureDriver) Open(path string) (driver.Conn, error) {
	process := exec.Command("python3", "-c", fixtureSQLBridge, path)
	input, e := process.StdinPipe()
	if e != nil {
		return nil, e
	}
	output, e := process.StdoutPipe()
	if e != nil {
		return nil, e
	}
	if e = process.Start(); e != nil {
		return nil, e
	}
	return &retailFixtureConn{process, input, json.NewEncoder(input), json.NewDecoder(output)}, nil
}
func (c *retailFixtureConn) Close() error              { c.input.Close(); return c.process.Wait() }
func (c *retailFixtureConn) Begin() (driver.Tx, error) { _, e := c.run("BEGIN", nil); return c, e }
func (c *retailFixtureConn) BeginTx(_ context.Context, _ driver.TxOptions) (driver.Tx, error) {
	return c.Begin()
}

func (c *retailFixtureConn) Commit() error                       { _, e := c.run("COMMIT", nil); return e }
func (c *retailFixtureConn) Rollback() error                     { _, e := c.run("ROLLBACK", nil); return e }
func (c *retailFixtureConn) Prepare(string) (driver.Stmt, error) { return nil, driver.ErrSkip }
func (c *retailFixtureConn) run(query string, args []driver.NamedValue) (*retailRows, error) {
	params := map[string]any{}
	for _, a := range args {
		name := a.Name
		if name == "" {
			name = fmt.Sprint(a.Ordinal)
		}
		params[name] = a.Value
	}
	if e := c.encode.Encode([]any{query, params}); e != nil {
		return nil, e
	}
	var r retailRows
	if e := c.decode.Decode(&r); e != nil {
		return nil, e
	}
	if r.Error != "" {
		return nil, fmt.Errorf("fixture SQL %s: %s", query, r.Error)
	}
	return &r, nil
}
func (c *retailFixtureConn) CheckNamedValue(v *driver.NamedValue) error {
	if lob, ok := v.Value.(godror.Lob); ok {
		b, e := io.ReadAll(lob.Reader)
		if e != nil {
			return e
		}
		v.Value = string(b)
		return nil
	}
	if _, ok := v.Value.(sql.Out); ok {
		return nil
	}
	return driver.ErrSkip
}
func (c *retailFixtureConn) ExecContext(ctx context.Context, q string, args []driver.NamedValue) (driver.Result, error) {
	r, e := c.run(q, args)
	if e != nil {
		return nil, e
	}
	for _, a := range args {
		if o, ok := a.Value.(sql.Out); ok {
			*o.Dest.(*int64) = r.LastID
		}
	}
	return driver.RowsAffected(r.Affected), nil
}
func (c *retailFixtureConn) QueryContext(ctx context.Context, q string, args []driver.NamedValue) (driver.Rows, error) {
	return c.run(q, args)
}
func (r *retailRows) Columns() []string { return r.Names }
func (r *retailRows) Close() error      { return nil }
func (r *retailRows) Next(to []driver.Value) error {
	if len(r.Rows) == 0 {
		return io.EOF
	}
	for i, v := range r.Rows[0] {
		to[i] = v
	}
	r.Rows = r.Rows[1:]
	return nil
}

var retailRegister sync.Once

func retailDB(t *testing.T, schema string) *sql.DB {
	t.Helper()
	retailRegister.Do(func() { sql.Register("retail_records_fixture", retailFixtureDriver{}) })
	path := filepath.Join(t.TempDir(), "fixture.sqlite")
	db, e := sql.Open("retail_records_fixture", path)
	if e != nil {
		t.Fatal(e)
	}
	t.Cleanup(func() { db.Close() })
	retailExec(t, db, "--setup\n"+schema)
	return db
}

const retailSourceSchema = `
CREATE TABLE v$database(dbid,db_unique_name);
INSERT INTO v$database VALUES(9,'retail');
CREATE TABLE global_name(global_name);
INSERT INTO global_name VALUES('testpdb');
CREATE TABLE all_col_comments(column_name,comments);
INSERT INTO all_col_comments VALUES('region_name','region_name');
CREATE TABLE all_tab_cols(owner,table_name,column_name,internal_column_id,data_type);
CREATE TABLE all_objects(owner,object_name,object_type,subobject_name,object_id TEXT);
CREATE TABLE orders(org TEXT,order_id TEXT,customer TEXT);
INSERT INTO orders VALUES('A','O100','C07'),('A','O101','C07'),('A','O102','C07'),('B','O200','C07');
CREATE TABLE customers(org TEXT,customer TEXT,region TEXT);
INSERT INTO customers VALUES('B','C07','R99'),('A','C07','R03');
CREATE TABLE regions(region TEXT,parent TEXT,manager TEXT,region_name TEXT);
INSERT INTO regions VALUES('R03','R01','M2','两广'),('R01',NULL,'M1','华南'),('R99',NULL,'M9','华北');
CREATE TABLE organizations(manager TEXT,name TEXT);
INSERT INTO organizations VALUES('M1','管理组织一'),('M2','管理组织二'),('M9','管理组织九');
`
const retailAssetSchema = `
CREATE TABLE asset_scopes(id TEXT,owner,read_ds_id,access_path,target_fingerprint,enabled,generation DEFAULT 1);
CREATE TABLE asset_systems(id TEXT,name,system_code,enabled,version,updated_by);
CREATE TABLE asset_system_tables(id TEXT,system_id TEXT,table_id TEXT,display_name,browse_enabled,row_key_json,display_columns_json,version,sort_json);
CREATE TABLE asset_tables(id TEXT,scope_id TEXT,table_name,object_id,presence,tag_version DEFAULT 1,version DEFAULT 1,meaning_mode DEFAULT 'FOLLOW',source_comment,local_text,base_comment);
CREATE TABLE asset_columns(id TEXT,table_id TEXT,column_name,data_type,internal_column_id,version,source_comment,meaning_mode,local_text,presence,hidden_column,user_generated,column_id,base_comment,updated_by,updated_at);
CREATE TABLE asset_scope_roles(scope_id TEXT,role_id TEXT,record_policy_json);
CREATE TABLE asset_relations(id TEXT,system_id TEXT,from_member_id TEXT,to_member_id TEXT,name,reverse_name,origin,constraint_id,status,version);
CREATE TABLE asset_relation_columns(relation_id TEXT,from_column_id TEXT,to_column_id TEXT,position);
CREATE TABLE asset_audit_events(scope_id,target_type,target_id,actor_id,action,after_json,result,before_json);
INSERT INTO asset_systems VALUES('1','零售系统','retail',1,1,7);
INSERT INTO asset_relations VALUES('1','1','1','2','客户','客户订单','MANUAL',NULL,'ACTIVE',1),('2','1','2','3','区域','区域客户','MANUAL',NULL,'ACTIVE',1),('3','1','3','3','上级区域','下级区域','MANUAL',NULL,'ACTIVE',1),('4','1','3','4','管理组织','管理区域','MANUAL',NULL,'ACTIVE',1);
INSERT INTO asset_relation_columns VALUES('1','11','21',1),('1','13','22',2),('2','23','31',1),('3','32','31',1),('4','33','41',1);
`

func retailExec(t *testing.T, db *sql.DB, q string, args ...any) {
	t.Helper()
	if _, e := db.ExecContext(context.Background(), q, args...); e != nil {
		t.Fatal(e)
	}
}
func retailEnvironment(t *testing.T) (*Session, *sql.DB, map[string]recPolicy) {
	t.Helper()
	if _, e := exec.LookPath("python3"); e != nil {
		t.Skip("requires Python 3 with SQLite for the local API fixture")
	}
	t.Setenv("DATA_ASSET_ROW_KEY", strings.Repeat("a", 32))
	src, assets := retailDB(t, retailSourceSchema), retailDB(t, retailAssetSchema)
	fp, e := ReadFingerprint(context.Background(), src, "DIRECT")
	if e != nil {
		t.Fatal(e)
	}
	retailExec(t, assets, "INSERT INTO asset_scopes(id,owner,read_ds_id,access_path,target_fingerprint,enabled) VALUES('1','main','5','DIRECT',:1,1)", fp)
	grants := map[string]recPolicy{}
	samples := []struct {
		name       string
		cols, keys []string
	}{
		{"orders", []string{"org", "order_id", "customer"}, []string{"11", "12"}}, {"customers", []string{"org", "customer", "region"}, []string{"21", "22"}}, {"regions", []string{"region", "parent", "manager", "region_name"}, []string{"31"}}, {"organizations", []string{"manager", "name"}, []string{"41"}}}
	for i, sample := range samples {
		id := fmt.Sprint(i + 1)
		cols := []string{}
		retailExec(t, assets, `INSERT INTO asset_tables(id,scope_id,table_name,object_id,presence) VALUES(:1,'1',:2,:3,'PRESENT')`, id, sample.name, id)
		retailExec(t, src, `INSERT INTO all_objects VALUES('main',:1,'TABLE',NULL,:2)`, sample.name, id)
		for j, name := range sample.cols {
			cid := fmt.Sprintf("%d%d", i+1, j+1)
			cols = append(cols, cid)
			retailExec(t, assets, `INSERT INTO asset_columns(id,table_id,column_name,data_type,internal_column_id,version,source_comment,meaning_mode,local_text,presence,hidden_column,user_generated,column_id) VALUES(:1,:2,:3,'VARCHAR2',:4,1,:3,'FOLLOW',NULL,'PRESENT',0,1,:4)`, cid, id, name, j+1)
			retailExec(t, src, `INSERT INTO all_tab_cols VALUES('main',:1,:2,:3,'VARCHAR2')`, sample.name, name, j+1)
		}
		retailExec(t, assets, `INSERT INTO asset_system_tables VALUES(:1,'1',:1,:2,1,:3,:4,1,NULL)`, id, sample.name, recArray(sample.keys), recArray(cols))
		grants[id] = recPolicy{Columns: cols, Relations: []string{"1", "2", "3", "4"}}
	}
	// The same number exists in two organisations. Authorise both to test the actual composite join.
	policy, _ := json.Marshal(map[string]any{"members": grants})
	retailExec(t, assets, "INSERT INTO asset_scope_roles VALUES('1','10',:1)", string(policy))
	sess := &Session{DB: assets, Actor: "7", Roles: []string{"10"}, Close: func() {}, Acquire: func(context.Context, string) (*sql.DB, func(), error) { return src, func() {}, nil }}
	if err := recAdminSystem(context.Background(), sess, "1"); err != nil {
		t.Fatal(err)
	}
	return sess, src, grants
}
func TestRetailRecordAPI(t *testing.T) {
	sess, src, grants := retailEnvironment(t)
	assets := sess.DB
	engine := gin.New()
	readAllowed := true
	access := Access{Open: func(*gin.Context) (*Session, error) { return sess, nil }, Require: func(perm string) gin.HandlerFunc {
		return func(c *gin.Context) {
			if perm == "asset.records.read" && !readAllowed {
				c.AbortWithStatus(403)
				return
			}
			c.Next()
		}
	}}
	RegisterRecords(engine.Group("/api"), access)
	engine.PATCH("/api/tables/:id/meanings", access.handle(200, saveMeanings))
	call := func(path string, req recQuery, want int) recPage {
		t.Helper()
		payload, _ := json.Marshal(req)
		w := httptest.NewRecorder()
		r := httptest.NewRequest("POST", "/api/systems/1/"+path, bytes.NewReader(payload))
		r.Header.Set("Content-Type", "application/json")
		engine.ServeHTTP(w, r)
		if w.Code != want {
			t.Fatalf("%s got %d want %d: %s", path, w.Code, want, w.Body.String())
		}
		var envelope struct {
			Data recPage `json:"data"`
		}
		if want == 200 {
			if e := json.Unmarshal(w.Body.Bytes(), &envelope); e != nil {
				t.Fatal(e)
			}
		}
		return envelope.Data
	}
	link := func(row recRow, id, direction string) recQuery {
		t.Helper()
		if !slices.ContainsFunc(row.Links, func(l recLink) bool { return l.Relation == id && l.Direction == direction }) {
			t.Fatal("link unavailable", id, direction, row.Links)
		}
		return recQuery{Ref: row.Ref, Direction: direction, Limit: 1}
	}
	list := call("members/1/rows/search", recQuery{Filters: []recFilter{{"12", "O100"}}}, 200)
	order := call("members/1/rows/detail", recQuery{Ref: list.Items[0].Ref}, 200).Items[0]
	customer := call("relations/1/follow", link(order, "1", "forward"), 200).Items[0]
	if *customer.Values["21"] != "A" || *customer.Values["23"] != "R03" {
		t.Fatal("wrong organisation", customer)
	}
	reverse := link(customer, "1", "reverse")
	first := call("relations/1/follow", reverse, 200)
	reverse.Cursor = first.Next
	second := call("relations/1/follow", reverse, 200)
	if *first.Items[0].Values["12"] != "O100" || *second.Items[0].Values["12"] != "O101" {
		t.Fatal("reverse page")
	}
	reverse.Sort = []recSort{{"12", "DESC"}}
	reverse.Cursor = ""
	desc := call("relations/1/follow", reverse, 200)
	reverse.Cursor = desc.Next
	if *desc.Items[0].Values["12"] != "O102" || *call("relations/1/follow", reverse, 200).Items[0].Values["12"] != "O101" {
		t.Fatal("反向降序分页")
	}
	retailExec(t, assets, "UPDATE asset_relations SET version=version+1 WHERE id='1'")
	call("relations/1/follow", reverse, 409)
	region := call("relations/2/follow", link(customer, "2", "forward"), 200).Items[0]
	parent := call("relations/3/follow", link(region, "3", "forward"), 200).Items[0]
	org := call("relations/4/follow", link(parent, "4", "forward"), 200).Items[0]
	if *parent.Values["31"] != "R01" || *org.Values["42"] != "管理组织一" {
		t.Fatal(parent, org)
	}
	// The next request must reload field meanings and cannot reuse projected rows.
	save := func(payload string, want int) {
		t.Helper()
		w := httptest.NewRecorder()
		r := httptest.NewRequest("PATCH", "/api/tables/3/meanings", strings.NewReader(payload))
		r.Header.Set("Content-Type", "application/json")
		engine.ServeHTTP(w, r)
		if w.Code != want {
			t.Fatalf("save meanings got %d: %s", w.Code, w.Body.String())
		}
	}
	save(`{"items":[{"type":"COLUMN","id":"34","version":1,"action":"SET","text":"销售区域名称"}]}`, 200)
	// A stale second editor must roll back the other change in their batch.
	save(`{"items":[{"type":"COLUMN","id":"32","version":1,"action":"SET","text":"其它更改"},{"type":"COLUMN","id":"34","version":1,"action":"SET","text":"过期草稿"}]}`, 409)
	var version int
	if e := assets.QueryRow("SELECT version FROM asset_columns WHERE id='32'").Scan(&version); e != nil || version != 1 {
		t.Fatalf("failed batch leaked update %v %v", version, e)
	}
	var sourceComment string
	if e := src.QueryRow("SELECT comments FROM all_col_comments WHERE column_name='region_name'").Scan(&sourceComment); e != nil || sourceComment != "region_name" {
		t.Fatal(sourceComment, e)
	}
	renamed := call("members/3/rows/detail", recQuery{Ref: parent.Ref}, 200)
	if !slices.ContainsFunc(renamed.Columns, func(c recColumn) bool { return c.ID == "34" && c.Meaning == "销售区域名称" && c.Version == 2 }) {
		t.Fatal(renamed.Columns)
	}
	retailExec(t, src, "INSERT INTO customers VALUES('A','C07','R01')")
	call("relations/1/follow", link(order, "1", "forward"), 409)
	retailExec(t, src, "DELETE FROM customers WHERE org='A' AND region='R01'")
	p := grants["3"]
	p.Relations = []string{"3", "4"}
	grants["3"] = p
	policy, _ := json.Marshal(map[string]any{"members": grants})
	retailExec(t, assets, "UPDATE asset_scope_roles SET record_policy_json=:1", string(policy))
	call("relations/2/follow", link(customer, "2", "forward"), 403)
	readAllowed = false
	call("members/3/rows/detail", recQuery{Ref: parent.Ref}, 403)
}
