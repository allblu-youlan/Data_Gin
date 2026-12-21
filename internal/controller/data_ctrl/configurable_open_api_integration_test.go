//go:build integration

package data_ctrl

import (
	"archive/zip"
	"bytes"
	"encoding/json"
	"fmt"
	"io"
	"net/http/httptest"
	"os"
	"strings"
	"testing"

	"gin-biz-web-api/constant"
	"gin-biz-web-api/internal/apidoc"
	"gin-biz-web-api/internal/openapi"
	management "gin-biz-web-api/internal/openapimanagement"
	"gin-biz-web-api/model"
	"github.com/gin-gonic/gin"
	mysqlDriver "github.com/go-sql-driver/mysql"
	"gorm.io/driver/mysql"
	"gorm.io/gorm"
	"gorm.io/gorm/logger"
)

func TestConfiguredHTTPPublishRenameDocumentAndNativePermissions(t *testing.T) {
	dsn := os.Getenv("OPEN_API_MYSQL_TEST_DSN")
	if dsn == "" {
		t.Skip("OPEN_API_MYSQL_TEST_DSN is required")
	}
	cfg, err := mysqlDriver.ParseDSN(dsn)
	if err != nil {
		t.Fatal(err)
	}
	admin, err := gorm.Open(mysql.Open(dsn), &gorm.Config{Logger: logger.Default.LogMode(logger.Silent)})
	if err != nil {
		t.Fatal(err)
	}
	if err := admin.Exec("CREATE DATABASE IF NOT EXISTS open_api_http_codex_test CHARACTER SET utf8mb4 COLLATE utf8mb4_bin").Error; err != nil {
		t.Fatal(err)
	}
	adminSQL, _ := admin.DB()
	defer adminSQL.Close()
	cfg.DBName = "open_api_http_codex_test"
	db, err := gorm.Open(mysql.Open(cfg.FormatDSN()), &gorm.Config{Logger: logger.Default.LogMode(logger.Silent)})
	if err != nil {
		t.Fatal(err)
	}
	sqlDB, _ := db.DB()
	defer sqlDB.Close()
	for _, m := range management.Models() {
		if err := db.Migrator().DropTable(m); err != nil {
			t.Fatal(err)
		}
	}
	if err := db.AutoMigrate(append(management.Models(), &model.User{})...); err != nil {
		t.Fatal(err)
	}
	if err := db.Exec("DELETE FROM users WHERE id = 90001").Error; err != nil {
		t.Fatal(err)
	}
	if err := db.Table("users").Create(map[string]any{"id": 90001, "account": "http-open-api-test", "account_type": "OPEN_API", "status": "ACTIVE"}).Error; err != nil {
		t.Fatal(err)
	}
	source := apidoc.Operation{ID: "fixture", Method: "POST", Path: "/api/open/fixture/query", Title: "基础接口", RequestFields: []apidoc.Field{{Name: "code", Type: "string", Required: true, Location: "body"}}, ResponseFields: []apidoc.Field{{Name: "code", Type: "integer"}, {Name: "msg", Type: "string"}, {Name: "data", Type: "object", Children: []apidoc.Field{{Name: "code", Type: "string"}, {Name: "secret", Type: "string"}}}}}
	sources := map[string]apidoc.Operation{"fixture": source}
	service := management.NewService(db, sources)
	router := gin.New()
	router.Use(NewConfigurableLegacyMiddleware(map[string]string{"POST " + source.Path: source.ID}, sources, service.Legacy))
	router.POST(source.Path, func(c *gin.Context) {
		if c.GetHeader("token") != "native-authorized" {
			c.JSON(403, gin.H{"code": 100403, "msg": "原生数据权限拒绝", "data": nil})
			return
		}
		var body map[string]any
		if c.ShouldBindJSON(&body) != nil || body["code"] != "S001" {
			c.JSON(400, gin.H{"code": 100400, "msg": "参数错误"})
			return
		}
		c.JSON(200, gin.H{"code": 0, "msg": "请求成功", "data": gin.H{"code": "S001", "secret": "private"}})
	})
	controller := NewConfigurableOpenAPIController(func() *management.Service { return service }, func() map[string]apidoc.Operation { return sources }, router)
	controller.limiter = func(module, limit string) gin.HandlerFunc {
		if module != "custom-http-stores" {
			t.Fatalf("shared quota module: %s", module)
		}
		return func(*gin.Context) {}
	}
	group := router.Group("/manage", func(c *gin.Context) { c.Set(constant.CurrentUserID, "1"); c.Next() })
	group.POST("/import-existing", controller.ImportExisting)
	group.POST("/definitions", controller.Create)
	group.PUT("/definitions/:id", controller.Save)
	group.POST("/definitions/:id/publish", controller.Publish)
	group.PUT("/definitions/:id/grants", controller.SaveGrants)
	router.POST("/api/open/custom/v1/:code", func(c *gin.Context) { c.Set(constant.CurrentUserID, "90001"); c.Next() }, controller.Invoke)
	router.GET("/api/v1/open-api-documents/:code/:file", controller.Document)
	request := func(method, path string, body any, token string) *httptest.ResponseRecorder {
		raw, _ := json.Marshal(body)
		r := httptest.NewRequest(method, path, bytes.NewReader(raw))
		r.Header.Set("Content-Type", "application/json")
		r.Header.Set("token", token)
		w := httptest.NewRecorder()
		router.ServeHTTP(w, r)
		return w
	}
	definitionFrom := func(w *httptest.ResponseRecorder) management.Definition {
		t.Helper()
		if w.Code != 200 {
			t.Fatalf("HTTP %d: %s", w.Code, w.Body)
		}
		var envelope struct {
			Data management.Definition `json:"data"`
		}
		if err := json.Unmarshal(w.Body.Bytes(), &envelope); err != nil {
			t.Fatal(err)
		}
		return envelope.Data
	}
	config := openapi.DefaultConfig(source)
	config.Title = "门店查询"
	config.RequestFields[0].Name = "shopCode"
	config.ResponseFields[0].Name = "shopCode"
	config.ResponseFields[1].Enabled = false
	d := definitionFrom(request("POST", "/manage/definitions", gin.H{"code": "http-stores", "config": config}, ""))
	d = definitionFrom(request("POST", fmt.Sprintf("/manage/definitions/%d/publish", d.ID), gin.H{"lockVersion": d.LockVersion}, ""))
	denied := request("POST", d.InvokeURL, gin.H{"shopCode": "S001"}, "native-authorized")
	if denied.Code != 403 {
		t.Fatalf("ungranted request: %d %s", denied.Code, denied.Body)
	}
	granted := request("PUT", fmt.Sprintf("/manage/definitions/%d/grants", d.ID), gin.H{"accountIds": []uint{90001}}, "")
	if granted.Code != 200 {
		t.Fatalf("grant: %d %s", granted.Code, granted.Body)
	}
	ok := request("POST", d.InvokeURL, gin.H{"shopCode": "S001"}, "native-authorized")
	if ok.Code != 200 || !strings.Contains(ok.Body.String(), `"shopCode":"S001"`) || strings.Contains(ok.Body.String(), "secret") {
		t.Fatalf("mapped response: %d %s", ok.Code, ok.Body)
	}
	denied = request("POST", d.InvokeURL, gin.H{"shopCode": "S001"}, "native-denied")
	if denied.Code != 403 {
		t.Fatalf("native authorization bypassed: %d", denied.Code)
	}
	oldDoc := request("GET", d.WordURL, nil, "")
	if oldDoc.Code != 200 {
		t.Fatalf("old doc: %d %s", oldDoc.Code, oldDoc.Body)
	}
	d, err = service.Get(t.Context(), d.ID)
	if err != nil {
		t.Fatal(err)
	}
	config.Title = "门店实时库存查询"
	config.ResponseFields[0].Name = "storeCode"
	d = definitionFrom(request("PUT", fmt.Sprintf("/manage/definitions/%d", d.ID), gin.H{"lockVersion": d.LockVersion, "config": config}, ""))
	d = definitionFrom(request("POST", fmt.Sprintf("/manage/definitions/%d/publish", d.ID), gin.H{"lockVersion": d.LockVersion}, ""))
	newDoc := request("GET", d.WordURL, nil, "")
	if newDoc.Code != 200 || bytes.Equal(oldDoc.Body.Bytes(), newDoc.Body.Bytes()) {
		t.Fatal("fixed document URL did not update")
	}
	z, err := zip.NewReader(bytes.NewReader(newDoc.Body.Bytes()), int64(newDoc.Body.Len()))
	if err != nil {
		t.Fatal(err)
	}
	var xml string
	for _, f := range z.File {
		if f.Name == "word/document.xml" {
			r, _ := f.Open()
			raw, _ := io.ReadAll(r)
			r.Close()
			xml = string(raw)
		}
	}
	if !strings.Contains(xml, "门店实时库存查询") || !strings.Contains(xml, "storeCode") {
		t.Fatal("Word title/fields disagree with published API")
	}
	api := request("GET", d.OpenAPIURL, nil, "")
	if api.Code != 200 || !strings.Contains(api.Body.String(), "门店实时库存查询") || !strings.Contains(api.Body.String(), "storeCode") {
		t.Fatalf("OpenAPI stale: %d %s", api.Code, api.Body)
	}
	ok = request("POST", d.InvokeURL, gin.H{"shopCode": "S001"}, "native-authorized")
	if ok.Code != 200 || !strings.Contains(ok.Body.String(), `"storeCode":"S001"`) {
		t.Fatalf("published alias stale: %d %s", ok.Code, ok.Body)
	}

	imported := request("POST", "/manage/import-existing", gin.H{}, "")
	if imported.Code != 200 || !strings.Contains(imported.Body.String(), `"imported":1`) {
		t.Fatalf("import native endpoint: %d %s", imported.Code, imported.Body)
	}
	items, err := service.List(t.Context())
	if err != nil {
		t.Fatal(err)
	}
	var native management.Definition
	for _, item := range items {
		if item.Origin == "NATIVE" {
			native = item
		}
	}
	if native.ID == 0 || native.InvokeURL != source.Path {
		t.Fatalf("native configuration was not loaded: %+v", native)
	}
	ok = request("POST", source.Path, gin.H{"code": "S001"}, "native-authorized")
	if ok.Code != 200 || !strings.Contains(ok.Body.String(), `"secret":"private"`) {
		t.Fatalf("import altered native response: %d %s", ok.Code, ok.Body)
	}
	nativeConfig := native.Draft
	nativeConfig.Title = "现有门店查询新名称"
	nativeConfig.RequestFields[0].Name = "store"
	nativeConfig.ResponseFields[0].Name = "nativeCode"
	nativeConfig.ResponseFields[1].Enabled = false
	native = definitionFrom(request("PUT", fmt.Sprintf("/manage/definitions/%d", native.ID), gin.H{"lockVersion": native.LockVersion, "config": nativeConfig}, ""))
	native = definitionFrom(request("POST", fmt.Sprintf("/manage/definitions/%d/publish", native.ID), gin.H{"lockVersion": native.LockVersion}, ""))
	ok = request("POST", source.Path, gin.H{"store": "S001"}, "native-authorized")
	if ok.Code != 200 || !strings.Contains(ok.Body.String(), `"nativeCode":"S001"`) || strings.Contains(ok.Body.String(), "secret") {
		t.Fatalf("original path did not apply published fields: %d %s", ok.Code, ok.Body)
	}
	denied = request("POST", source.Path, gin.H{"store": "S001"}, "native-denied")
	if denied.Code != 403 || !strings.Contains(denied.Body.String(), "原生数据权限拒绝") {
		t.Fatalf("native configuration bypassed existing permissions: %d %s", denied.Code, denied.Body)
	}
	ok = request("POST", d.InvokeURL, gin.H{"shopCode": "S001"}, "native-authorized")
	if ok.Code != 200 || !strings.Contains(ok.Body.String(), `"storeCode":"S001"`) || strings.Contains(ok.Body.String(), "nativeCode") {
		t.Fatalf("native transformation applied twice to custom endpoint: %d %s", ok.Code, ok.Body)
	}
	api = request("GET", native.OpenAPIURL, nil, "")
	if api.Code != 200 || !strings.Contains(api.Body.String(), source.Path) || !strings.Contains(api.Body.String(), nativeConfig.Title) || !strings.Contains(api.Body.String(), "nativeCode") {
		t.Fatalf("native documents disagree with original endpoint: %d %s", api.Code, api.Body)
	}
}
