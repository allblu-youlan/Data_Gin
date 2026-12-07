package routers

import (
	"gin-biz-web-api/pkg/config"
	"github.com/gin-gonic/gin"
	"net/http/httptest"
	"os"
	"path/filepath"
	"testing"
)

func TestAssetEndpointsRequireLogin(t *testing.T) {
	if config.Instance() == nil {
		dir := t.TempDir()
		if err := os.WriteFile(filepath.Join(dir, "config.yaml"), []byte("cfg:\n  jwt:\n    key: assets-test\n"), 0600); err != nil {
			t.Fatal(err)
		}
		config.NewConfig("", dir+string(os.PathSeparator))
	}
	engine := gin.New()
	registerDataAssets(engine.Group("/api"))
	for _, p := range [][2]string{{"GET", "/tables"}, {"POST", "/pull-runs"}, {"POST", "/writebacks"}, {"PATCH", "/tables/7/meanings"}, {"POST", "/systems/2/relations/3/follow"}} {
		w := httptest.NewRecorder()
		engine.ServeHTTP(w, httptest.NewRequest(p[0], "/api/v1/data-assets"+p[1], nil))
		if w.Code != 401 {
			t.Fatalf("%s expected 401 got %d %s", p[1], w.Code, w.Body.String())
		}
	}
}
