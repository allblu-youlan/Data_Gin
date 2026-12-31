package routers

import (
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"testing"

	"gin-biz-web-api/internal/controller/data_ctrl"
	"gin-biz-web-api/pkg/config"

	"github.com/gin-gonic/gin"
)

func TestOrderPushRoutesRequireAuthentication(t *testing.T) {
	if config.Instance() == nil {
		dir := t.TempDir()
		if err := os.WriteFile(filepath.Join(dir, "config.yaml"), []byte("cfg:\n  jwt:\n    key: test-key\n"), 0600); err != nil {
			t.Fatal(err)
		}
		config.NewConfig("", dir+string(os.PathSeparator))
	}
	r := gin.New()
	registerOrderPushRoutes(r.Group("/api"), &data_ctrl.OrderPushConfigController{})
	for _, endpoint := range []struct{ method, suffix string }{{http.MethodGet, ""}, {http.MethodPut, ""}, {http.MethodPost, "/update"}} {
		method := endpoint.method
		w := httptest.NewRecorder()
		r.ServeHTTP(w, httptest.NewRequest(method, "/api/v1/order-push-routes"+endpoint.suffix, nil))
		if w.Code != http.StatusUnauthorized {
			t.Errorf("%s returned %d", method, w.Code)
		}
	}
}
