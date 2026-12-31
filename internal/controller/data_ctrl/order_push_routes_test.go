package data_ctrl

import (
	"context"
	"encoding/json"
	"net/http/httptest"
	"strings"
	"testing"

	"gin-biz-web-api/internal/service/config_svc"
	"gin-biz-web-api/pkg/orderpush"
	"github.com/gin-gonic/gin"
)

type orderPushTestStore map[string]string

func (s orderPushTestStore) GetValue(_ context.Context, key string) (string, bool, error) {
	v, ok := s[key]
	return v, ok, nil
}
func (s orderPushTestStore) SetValue(_ context.Context, key, value string) error {
	s[key] = value
	return nil
}

func TestOrderPushRouteHTTPRoundTrip(t *testing.T) {
	t.Setenv("SHANGHAI_XINJIA_CENTER_AUTHORIZATION", "server-secret")
	store := orderPushTestStore{}
	ctrl := &OrderPushConfigController{service: config_svc.NewOrderPushConfigWithStore(store, nil)}
	router := gin.New()
	router.GET("/", ctrl.GetRoutes)
	router.PUT("/", ctrl.SaveRoutes)
	call := func(method, body string, status int) []orderpush.Route {
		t.Helper()
		w := httptest.NewRecorder()
		router.ServeHTTP(w, httptest.NewRequest(method, "/", strings.NewReader(body)))
		if w.Code != status || strings.Contains(w.Body.String(), "server-secret") {
			t.Fatalf("status=%d body=%s", w.Code, w.Body.String())
		}
		if status != 200 {
			return nil
		}
		var response struct {
			Code int
			Data struct {
				Routes  []orderpush.Route
				Methods []orderpush.Method
			}
		}
		if err := json.Unmarshal(w.Body.Bytes(), &response); err != nil || response.Code != 200 || len(response.Data.Methods) == 0 || response.Data.Routes == nil {
			t.Fatalf("invalid response %s", w.Body.String())
		}
		return response.Data.Routes
	}
	if defaults := call("GET", "", 200); len(defaults) != 0 {
		t.Fatalf("defaults=%+v", defaults)
	}
	call("PUT", `{"routes":[{"code":"store01","name":" 新店 ","source":"bojun","store_code":"s01","method":"xinjia_center","enabled":true,"params":{"env_prefix":"SHANGHAI_DEMO","mall_store_code":"01"}}]}`, 200)
	call("PUT", `{"routes":[{"code":"store01","name":"新店","source":"bojun","store_code":"s01","method":"xinjia_center","enabled":true,"params":{"env_prefix":"SHANGHAI_DEMO","authorization":"server-secret"}}]}`, 400)
	call("PUT", `{}`, 400)
	if routes := call("GET", "", 200); len(routes) != 1 || routes[0].Store != "S01" || routes[0].Name != "新店" || routes[0].Params["mall_store_code"] != "01" {
		t.Fatalf("unexpected routes=%v", routes)
	}
	call("PUT", `{"routes":[]}`, 200)
	if routes := call("GET", "", 200); len(routes) != 0 {
		t.Fatal("cleared routes reappeared")
	}
}
