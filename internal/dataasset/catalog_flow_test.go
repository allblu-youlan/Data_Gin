package dataasset

import (
	"encoding/json"
	"fmt"
	"github.com/gin-gonic/gin"
	"net/http/httptest"
	"strings"
	"testing"
)

// Use published tables and the real HTTP handlers, including scope predicates,
// optimistic versions, search across the full catalog and field page positioning.
func TestCatalogWideTableAndIndependentProfile(t *testing.T) {
	catalog := retailDB(t, pullFixtureSchema(t)+`
 CREATE TABLE dual(id);INSERT INTO dual VALUES(1);
 INSERT INTO asset_scopes(id,owner,read_ds_id,target_fingerprint) VALUES(1,'SHOP',5,'A'),(2,'OTHER',5,'A');
 INSERT INTO asset_scope_roles(scope_id,role_id) VALUES(1,9);
 INSERT INTO asset_tables(id,scope_id,table_name,object_id) VALUES(7,1,'Wide',33),(8,2,'Wide',34),(9,1,'Untagged',35);
 WITH RECURSIVE seq(n) AS (VALUES(1) UNION ALL SELECT n+1 FROM seq WHERE n<70)
 INSERT INTO asset_columns(id,table_id,column_name,column_id,internal_column_id,data_type,data_precision,data_scale,user_generated,hidden_column)
 SELECT n,7,printf('F%03d',n),n,n,'NUMBER',8,-2,1,0 FROM seq;
 INSERT INTO asset_tags(id,parent_id,name) VALUES(1,0,'零售'),(2,1,'门店'),(3,2,'订单'),(4,0,'测试叶节点'),(5,0,'原路径测试');
 `)
	session := &Session{DB: catalog, Roles: []string{"9"}, Actor: "42", Close: func() {}}
	engine := gin.New()
	Register(engine.Group("/assets"), Access{Require: func(string) gin.HandlerFunc { return func(c *gin.Context) { c.Next() } }, Open: func(*gin.Context) (*Session, error) { return session, nil }})
	request := func(method, path, body string, want int) gin.H {
		t.Helper()
		w := httptest.NewRecorder()
		r := httptest.NewRequest(method, "/assets"+path, strings.NewReader(body))
		r.Header.Set("Content-Type", "application/json")
		engine.ServeHTTP(w, r)
		if w.Code != want {
			t.Fatalf("%s %s expected %d got %d %s", method, path, want, w.Code, w.Body.String())
		}
		var v struct{ Data gin.H }
		if e := json.Unmarshal(w.Body.Bytes(), &v); e != nil {
			t.Fatal(e)
		}
		return v.Data
	}
	request("POST", "/tags/4/patch", `{"name":"待删除","version":1}`, 200)
	request("POST", "/tags/4/delete?version=1", "", 409)
	request("POST", "/tags/4/delete?version=2", "", 200)
	request("DELETE", "/tags/5", `{"version":1}`, 200)
	if v := request("GET", "/tags", "", 200); v["total"] != 3.0 {
		t.Fatal("删除后仍保留叶节点", v)
	}
	page := request("GET", "/tables?q=F070", "", 200)
	if page["total"] != 1.0 || page["items"].([]any)[0].(map[string]any)["matchedColumnId"] != "70" {
		t.Fatal(page)
	}
	page = request("GET", "/tables/7/columns?focusId=70&limit=25", "", 200)
	if page["cursor"] != "50" || page["total"] != 70.0 || len(page["items"].([]any)) != 20 {
		t.Fatal(page)
	}
	request("GET", "/tables/8", "", 404)
	request("PATCH", "/table-tags", `{"tableIds":["7"],"versions":{"7":1},"addTagIds":["1","3"]}`, 200)
	page = request("GET", "/tables?tagId=1", "", 200)
	if page["total"] != 1.0 {
		t.Fatal(page)
	}
	page = request("GET", "/tables?untagged=true", "", 200)
	if page["total"] != 1.0 || page["items"].([]any)[0].(map[string]any)["id"] != "9" {
		t.Fatal(page)
	}
	request("PATCH", "/tables/7/columns/70/profile", `{"profileVersion":0,"changes":{"unit":"元","nullMeaning":"尚未结算","enumValues":[{"code":"01","label":"待支付"},{"code":"1","label":"完成"}]}}`, 200)
	request("PATCH", "/tables/7/meanings", `{"items":[{"type":"COLUMN","id":"1","action":"SET","text":"起始字段","version":1},{"type":"COLUMN","id":"70","action":"SET","text":"销售区域名称","version":1}]}`, 200)
	request("PATCH", "/tables/7/meanings", `{"items":[{"type":"COLUMN","id":"70","action":"FOLLOW","version":2}]}`, 200)
	col := request("GET", "/tables/7/columns/70", "", 200)
	profile := col["profile"].(map[string]any)
	if col["effectiveText"] != nil || col["typeSpec"] != "NUMBER(8,-2)" || profile["unit"] != "元" || len(profile["enumValues"].([]any)) != 2 {
		t.Fatal(col)
	}
	request("GET", "/tables/7/columns?cursor=25&generation=99", "", 409)
	title := strings.Repeat("长文本", 12000)
	payload, _ := json.Marshal(gin.H{"items": []gin.H{{"type": "COLUMN", "id": "70", "action": "SET", "text": title, "version": 3}}})
	request("PATCH", "/tables/7/meanings", string(payload), 200)
	col = request("GET", "/tables/7/columns/70", "", 200)
	if fmt.Sprint(col["effectiveText"]) != title {
		t.Fatal("长释义保存不完整")
	}
}
