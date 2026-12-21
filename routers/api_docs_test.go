package routers

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"gin-biz-web-api/internal/apidoc"
	"gin-biz-web-api/internal/controller/data_ctrl"
	"gin-biz-web-api/internal/middleware"
	"gin-biz-web-api/model"

	"github.com/gin-gonic/gin"
)

func TestAPIDocsTracksConfiguredNameFieldsAndDocumentRevision(t *testing.T) {
	router := gin.New()
	title := "门店库存"
	registerAPIDocsRoutesWithProvider(router, router.Group("/api"), func(context.Context) ([]apidoc.Operation, error) {
		return []apidoc.Operation{{ID: "custom-stock", Title: title, Method: "POST", Path: "/api/open/custom/v1/stock", ResponseFields: []apidoc.Field{{Name: "storeCode", Type: "string"}}}}, nil
	})
	first := httptest.NewRecorder()
	router.ServeHTTP(first, httptest.NewRequest("GET", "/api/v1/api-docs", nil))
	if first.Code != 200 || !strings.Contains(first.Body.String(), "门店库存") {
		t.Fatalf("first docs: %d %s", first.Code, first.Body)
	}
	title = "门店实时库存查询"
	request := httptest.NewRequest("GET", "/api/v1/api-docs", nil)
	request.Header.Set("If-None-Match", first.Header().Get("ETag"))
	updated := httptest.NewRecorder()
	router.ServeHTTP(updated, request)
	if updated.Code != 200 || !strings.Contains(updated.Body.String(), title) || updated.Header().Get("ETag") == first.Header().Get("ETag") {
		t.Fatalf("stale configured docs: %d %s", updated.Code, updated.Body)
	}
}

func TestAPIDocsManagedNativeReplacesOriginalAndKeepsStableLinks(t *testing.T) {
	router := gin.New()
	router.POST("/api/open/bojun/stores/query", func(*gin.Context) {})
	op := registeredConfigurableSources(router)["bojun-stores"]
	op.Title = "门店资料"
	op.WordURL = "/api/v1/open-api-documents/existing-bojun-stores/current.docx"
	enabled := true
	registerAPIDocsRoutesWithProvider(router, router.Group("/api"), func(context.Context) ([]apidoc.Operation, error) {
		if enabled {
			return []apidoc.Operation{op}, nil
		}
		return nil, nil
	})
	read := func() apidoc.Document {
		t.Helper()
		w := httptest.NewRecorder()
		router.ServeHTTP(w, httptest.NewRequest("GET", "/api/v1/api-docs", nil))
		var p struct {
			Data struct {
				Document apidoc.Document `json:"document"`
			} `json:"data"`
		}
		if err := json.Unmarshal(w.Body.Bytes(), &p); err != nil {
			t.Fatal(err)
		}
		return p.Data.Document
	}
	doc := read()
	var ops []apidoc.Operation
	for _, g := range doc.Groups {
		for _, c := range g.Children {
			ops = append(ops, c.Operations...)
		}
	}
	if len(ops) != 1 || ops[0].ID != "bojun-stores" || ops[0].Title != "门店资料" || ops[0].WordURL != op.WordURL {
		t.Fatalf("native contract duplicated or links changed: %+v", ops)
	}
	enabled = false
	doc = read()
	if doc.Groups[0].Children[0].Operations[0].Title == "门店资料" {
		t.Fatal("published document mutated the static source cache")
	}
}

func TestAPIDocsPublicWithoutDatabaseAndCacheable(t *testing.T) {
	gin.SetMode(gin.TestMode)
	router := gin.New()
	api := router.Group("/api")
	registerAPIDocsRoutes(router, api)
	api.Use(middleware.RequireDatabaseAvailability())
	registerOpenTmallRoutes(api, data_ctrl.NewOpenTmallController())
	registerOpenMonitoringRoutes(api, data_ctrl.NewOpenMonitoringController())
	registerOpenFeishuAttendanceRoutes(api, data_ctrl.NewOpenFeishuAttendanceController())
	registerOpenYouzanRoutes(api, data_ctrl.NewOpenYouzanController())

	response := httptest.NewRecorder()
	router.ServeHTTP(response, httptest.NewRequest(http.MethodGet, "/api/v1/api-docs", nil))
	if response.Code != http.StatusOK {
		t.Fatalf("public docs: %d %s", response.Code, response.Body)
	}
	var payload struct {
		Code int `json:"code"`
		Data struct {
			Document apidoc.Document `json:"document"`
		} `json:"data"`
	}
	if err := json.Unmarshal(response.Body.Bytes(), &payload); err != nil {
		t.Fatal(err)
	}
	document := payload.Data.Document
	if payload.Code != 0 || document.Title != "allblu开放接口文档" || len(document.Groups) != 4 {
		t.Fatalf("unexpected docs: code=%d title=%q groups=%d", payload.Code, document.Title, len(document.Groups))
	}
	count := 0
	monitoringCount := 0
	feishuAttendanceCount := 0
	youzanCount := 0
	for _, group := range document.Groups {
		for _, child := range group.Children {
			count += len(child.Operations)
			if group.Code == model.PermissionMonitoringAPIRead {
				for _, operation := range child.Operations {
					monitoringCount++
					if operation.ParentPermission != model.PermissionMonitoringAPIRead || len(operation.RequestFields) == 0 || len(operation.ResponseFields) == 0 {
						t.Fatalf("incomplete monitoring contract: %+v", operation)
					}
				}
			}
			if group.Code == model.PermissionYouzanRead {
				for _, operation := range child.Operations {
					youzanCount++
					if operation.ParentPermission != model.PermissionYouzanRead || len(operation.RequestFields) == 0 || len(operation.ResponseFields) == 0 {
						t.Fatalf("incomplete youzan contract: %+v", operation)
					}
				}
			}
			if group.Code == model.PermissionFeishuAttendanceRead {
				for _, operation := range child.Operations {
					feishuAttendanceCount++
					if operation.ParentPermission != model.PermissionFeishuAttendanceRead || len(operation.RequestFields) == 0 || len(operation.ResponseFields) == 0 {
						t.Fatalf("incomplete Feishu attendance contract: %+v", operation)
					}
				}
			}
		}
	}
	if count != 17 || monitoringCount != 3 || feishuAttendanceCount != 3 || youzanCount != 2 {
		t.Fatalf("expected nine Tmall, three monitoring, three Feishu attendance and two Youzan APIs, got %d total, %d monitoring, %d Feishu attendance and %d youzan", count, monitoringCount, feishuAttendanceCount, youzanCount)
	}
	etag := response.Header().Get("ETag")
	if etag == "" || response.Header().Get("Cache-Control") == "" {
		t.Fatal("missing public cache headers")
	}
	request := httptest.NewRequest(http.MethodGet, "/api/v1/api-docs", nil)
	request.Header.Set("If-None-Match", etag)
	cached := httptest.NewRecorder()
	router.ServeHTTP(cached, request)
	if cached.Code != http.StatusNotModified || cached.Body.Len() != 0 {
		t.Fatalf("cached docs: %d", cached.Code)
	}
}
