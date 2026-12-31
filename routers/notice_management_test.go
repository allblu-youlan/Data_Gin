package routers

import (
	"context"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"testing"

	"gin-biz-web-api/constant"
	"gin-biz-web-api/internal/controller/data_ctrl"
	"gin-biz-web-api/internal/middleware"
	"gin-biz-web-api/model"

	"gin-biz-web-api/pkg/config"

	"github.com/gin-gonic/gin"
)

func TestNoticeManagementRequiresConsoleSession(t *testing.T) {
	if config.Instance() == nil {
		dir := t.TempDir()
		if err := os.WriteFile(filepath.Join(dir, "config.yaml"), []byte("cfg: {}\n"), 0600); err != nil {
			t.Fatal(err)
		}
		config.NewConfig("", dir+string(os.PathSeparator))
	}
	engine := gin.New()
	registerNoticeController(engine.Group("/api"), &data_ctrl.NoticeManagementController{}, middleware.AuthJWT(), nil)
	for _, tt := range []struct{ method, path string }{
		{"GET", "/options"},
		{"GET", "/devices"}, {"POST", "/devices"}, {"PUT", "/devices/1"},
		{"GET", "/rules"}, {"POST", "/rules"}, {"PUT", "/rules/1"}, {"POST", "/rules/preview"},
		{"GET", "/events"}, {"GET", "/events/1"},
	} {
		t.Run(tt.method+" "+tt.path, func(t *testing.T) {
			res := httptest.NewRecorder()
			req := httptest.NewRequest(tt.method, "/api/v1/notice"+tt.path, nil)
			req.Header.Set("token", "synthetic_marker")
			engine.ServeHTTP(res, req)
			if res.Code != http.StatusUnauthorized {
				t.Fatalf("expected 401, got %d", res.Code)
			}
		})
	}
}

type noticeGrants map[string]bool

func (grants noticeGrants) HasPermission(_ context.Context, _ model.User, code string) (bool, error) {
	return grants[code], nil
}

func TestNoticeManagementRequiresManageAndPushForRouting(t *testing.T) {
	for _, tt := range []struct {
		name                   string
		grants                 noticeGrants
		wantPreview, wantWrite int
	}{
		{"none", noticeGrants{}, 403, 403},
		{"viewer", noticeGrants{model.PermissionNoticeRead: true}, 400, 403},
		{"no push", noticeGrants{model.PermissionNoticeRead: true, model.PermissionNoticeManage: true}, 400, 403},
		{"no manage", noticeGrants{model.PermissionNoticeRead: true, model.PermissionOfficeMessagePush: true}, 400, 403},
		{"allowed", noticeGrants{model.PermissionNoticeRead: true, model.PermissionNoticeManage: true, model.PermissionOfficeMessagePush: true}, 400, 400},
	} {
		t.Run(tt.name, func(t *testing.T) {
			engine := gin.New()
			registerNoticeController(engine.Group("/api"), &data_ctrl.NoticeManagementController{}, func(c *gin.Context) {
				c.Set(constant.CurrentUserInfo, model.User{AccountType: model.AccountTypeConsole})
				c.Next()
			}, tt.grants)
			// An empty body reaches request validation only after each required grant passes.
			for path, want := range map[string]int{"/rules/preview": tt.wantPreview, "/devices": tt.wantWrite, "/rules": tt.wantWrite,
				"/devices/1/update": tt.wantWrite, "/rules/1/update": tt.wantWrite,
			} {
				res := httptest.NewRecorder()
				engine.ServeHTTP(res, httptest.NewRequest(http.MethodPost, "/api/v1/notice"+path, nil))
				if res.Code != want {
					t.Fatalf("%s: got %d, want %d", path, res.Code, want)
				}
			}
		})
	}
}
