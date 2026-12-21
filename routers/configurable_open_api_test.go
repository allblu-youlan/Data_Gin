package routers

import (
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/gin-gonic/gin"
)

func TestConfigurableManagementAlwaysRequiresConsoleCredentials(t *testing.T) {
	gin.SetMode(gin.TestMode)
	router := gin.New()
	api := router.Group("/api")
	service, sources := configurableProviders(router)
	registerConfigurableOpenAPIRoutes(router, api, service, sources)
	for _, route := range []struct{ method, path string }{{"GET", "sources"}, {"POST", "import-existing"}, {"GET", "definitions"}, {"POST", "definitions"}, {"PUT", "definitions/1"}, {"POST", "definitions/1/publish"}, {"POST", "definitions/1/rollback"}, {"PUT", "definitions/1/status"}, {"GET", "definitions/1/grants"}, {"PUT", "definitions/1/grants"}, {"GET", "semantics"}, {"PUT", "semantics/store.code"}, {"POST", "semantics/store.code/publish"}} {
		request := httptest.NewRequest(route.method, "/api/v1/open-api/"+route.path, strings.NewReader(`{}`))
		request.Header.Set("Content-Type", "application/json")
		request.Header.Set("token", "open-token-cannot-manage")
		response := httptest.NewRecorder()
		router.ServeHTTP(response, request)
		if response.Code != 401 {
			t.Fatalf("%s %s: %d %s", route.method, route.path, response.Code, response.Body)
		}
	}
}

func TestConfigurableSourceRegistryOnlyIncludesAvailableStaticReadAPIs(t *testing.T) {
	router := gin.New()
	router.POST("/api/open/bojun/stores/query", func(*gin.Context) {})
	router.POST("/api/open/custom/v1/:code", func(*gin.Context) {})
	router.POST("/api/internal/admin", func(*gin.Context) {})
	sources := registeredConfigurableSources(router)
	if len(sources) != 1 || sources["bojun-stores"].Path != "/api/open/bojun/stores/query" {
		t.Fatalf("unexpected callable sources: %#v", sources)
	}
}
