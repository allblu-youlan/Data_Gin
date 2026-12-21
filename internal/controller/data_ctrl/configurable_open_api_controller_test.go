package data_ctrl

import (
	"net/http/httptest"
	"strings"
	"testing"

	"gin-biz-web-api/internal/apidoc"
	"gin-biz-web-api/internal/openapimanagement"
	"github.com/gin-gonic/gin"
)

func TestConfigurableAPIRejectsMalformedManagementCommands(t *testing.T) {
	controller := NewConfigurableOpenAPIController(func() *openapimanagement.Service { return openapimanagement.NewService(nil, nil) }, func() map[string]apidoc.Operation { return nil }, nil)
	router := gin.New()
	router.POST("/definitions", controller.Create)
	for _, body := range []string{`{"code":"ok","extra":true}`, `{} {}`, `null`} {
		recorder := httptest.NewRecorder()
		request := httptest.NewRequest("POST", "/definitions", strings.NewReader(body))
		request.Header.Set("Content-Type", "application/json")
		router.ServeHTTP(recorder, request)
		if recorder.Code != 400 {
			t.Fatalf("body %s -> %d %s", body, recorder.Code, recorder.Body)
		}
	}
}

func TestConfigurableSourcesOnlyExposeReviewedDefinitions(t *testing.T) {
	sources := map[string]apidoc.Operation{"stores": {ID: "stores", Title: "原生门店查询"}}
	controller := NewConfigurableOpenAPIController(nil, func() map[string]apidoc.Operation { return sources }, nil)
	router := gin.New()
	router.GET("/sources", controller.Sources)
	recorder := httptest.NewRecorder()
	router.ServeHTTP(recorder, httptest.NewRequest("GET", "/sources", nil))
	if recorder.Code != 200 || !strings.Contains(recorder.Body.String(), "原生门店查询") || !strings.Contains(recorder.Body.String(), "requestFields") {
		t.Fatalf("sources: %d %s", recorder.Code, recorder.Body)
	}
}
