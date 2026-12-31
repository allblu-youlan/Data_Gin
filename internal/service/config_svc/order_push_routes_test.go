package config_svc

import (
	"context"
	"errors"
	"testing"

	"gin-biz-web-api/model"
	"gin-biz-web-api/pkg/orderpush"
)

type routeConfigStore map[string]string

func (s routeConfigStore) GetValue(_ context.Context, key string) (string, bool, error) {
	value, ok := s[key]
	return value, ok, nil
}

func (s routeConfigStore) SetValue(_ context.Context, key, value string) error {
	s[key] = value
	return nil
}

func TestOrderPushTargetsFollowStoreRoutes(t *testing.T) {
	service := OrderPushSkipConfigService{configDAO: routeConfigStore{
		"order_push_routes": `{"routes":[{"source":"bojun","store_code":"new-01","name":"滨江店","code":"new_branch","method":"syandata","params":{"env_prefix":"SHANGHAI_DEMO"},"enabled":true}]}`,
	}}
	targets, err := service.ListTargets(t.Context())
	if err != nil || len(targets) != 1 || targets[0].Code != "new_branch" || targets[0].Name != "伯俊-滨江店" {
		t.Fatalf("targets=%+v err=%v", targets, err)
	}
}

func TestOrderPushRoutesRejectInvalidSnapshot(t *testing.T) {
	for _, raw := range []string{`null`, `{}`, `{"routes":null}`, `{"routes":[{"method":"unknown"}]}`} {
		service := OrderPushSkipConfigService{configDAO: routeConfigStore{"order_push_routes": raw}}
		if _, err := service.ListTargets(t.Context()); err == nil {
			t.Errorf("bad config %s was ignored", raw)
		}
	}
}

type unavailableRouteStore struct{ routeConfigStore }

func (unavailableRouteStore) GetValue(context.Context, string) (string, bool, error) {
	return "", false, errors.New("offline")
}

func TestOrderPushTargetsPropagateReadErrors(t *testing.T) {
	service := OrderPushSkipConfigService{configDAO: unavailableRouteStore{}}
	if _, err := service.ListTargets(t.Context()); err == nil {
		t.Fatal("expected read error")
	}
}

func TestMissingSkipConfigSerializesAsArray(t *testing.T) {
	service := OrderPushSkipConfigService{configDAO: routeConfigStore{}}
	config, err := service.Get(t.Context())
	if err != nil || config.Targets == nil {
		t.Fatalf("empty policy should be an array: %+v %v", config, err)
	}
}

func TestStoreRouteSnapshotCanDisableAllWithoutRestoringDefaults(t *testing.T) {
	store := routeConfigStore{}
	service := OrderPushSkipConfigService{configDAO: store}
	original, err := service.GetRoutes(t.Context())
	if err != nil || original.Configured || len(original.Routes) != 0 || original.Routes == nil {
		t.Fatalf("defaults=%+v err=%v", original, err)
	}
	if _, err := service.SaveRoutes(t.Context(), orderpush.RouteConfig{Routes: []orderpush.Route{}}); err != nil {
		t.Fatal(err)
	}
	cfg, err := service.GetRoutes(t.Context())
	if err != nil || !cfg.Configured || len(cfg.Routes) != 0 || cfg.Routes == nil {
		t.Fatalf("saved config=%+v err=%v", cfg, err)
	}
	original.Routes = []orderpush.Route{{Code: "dup", Name: "一店", Source: "bojun", Method: "syandata"}, {Code: "dup", Name: "二店", Source: "bojun", Method: "syandata"}}
	if _, err := service.SaveRoutes(t.Context(), original); err == nil {
		t.Fatal("saved conflicting routes")
	}
	cfg, err = service.GetRoutes(t.Context())
	if err != nil || len(cfg.Routes) != 0 {
		t.Fatalf("failed save changed active config: %+v err=%v", cfg, err)
	}
}

func TestStoreRouteCannotReuseDeliveryTaskPolicyCode(t *testing.T) {
	store := routeConfigStore{}
	service := OrderPushSkipConfigService{configDAO: store, destinationDAO: fakePushDestinationLister{destinations: []model.DestinationDefinition{{Code: "BRANCH"}}}}
	cfg := orderpush.RouteConfig{Routes: []orderpush.Route{{Code: "branch", Name: "二店", Source: "bojun", Method: "syandata", Params: map[string]string{"env_prefix": "SHANGHAI_DEMO"}, Store: "S1", Enabled: true}}}
	if _, err := service.SaveRoutes(t.Context(), cfg); err == nil || len(store) != 0 {
		t.Fatal("a new route must not inherit a delivery task's skip policy")
	}
}

func TestYouzanTargetsUseOnlyMatchingEnabledNode(t *testing.T) {
	s := NewOrderPushConfigWithStore(routeConfigStore{}, nil)
	if _, err := s.YouzanPushRoute(t.Context(), 11); err == nil {
		t.Fatal("unconfigured route accepted")
	}
	_, err := s.SaveRoutes(t.Context(), orderpush.RouteConfig{Routes: []orderpush.Route{
		{Name: "甲", Code: "one", Store: "11", Source: "youzan", Method: "henglong", Enabled: true, Params: map[string]string{"mall_store_code": "01", "mall_item_code": "sku"}},
		{Name: "乙", Code: "two", Store: "12", Source: "youzan", Method: "henglong"},
	}})
	if err != nil {
		t.Fatal(err)
	}
	if got, err := s.YouzanPushRoute(t.Context(), 11); err != nil || got.Name != "甲" || got.Params["mall_store_code"] != "01" {
		t.Fatalf("route=%+v err=%v", got, err)
	}
	if _, err := s.YouzanPushRoute(t.Context(), 12); err == nil {
		t.Fatal("disabled route accepted")
	}
}

func TestSwitchingToTableDeliveryDoesNotHideSavedRoutes(t *testing.T) {
	t.Setenv("QIMAI_DELIVERY_ENABLED", "false")
	s := NewOrderPushConfigWithStore(routeConfigStore{}, nil)
	_, err := s.SaveRoutes(t.Context(), orderpush.RouteConfig{Routes: []orderpush.Route{
		{Name: "企迈门店", Code: "q", Source: "qimai", Store: "Q1", Method: "xian", Enabled: true, Status: "70", Params: map[string]string{"shop_id": "id"}},
		{Name: "伯俊门店", Code: "b", Source: "bojun", Store: "B1", Method: "syandata", Enabled: true, Params: map[string]string{"env_prefix": "SHANGHAI_TEST"}},
	}})
	if err != nil {
		t.Fatal(err)
	}
	t.Setenv("QIMAI_DELIVERY_ENABLED", "true")
	cfg, err := s.GetRoutes(t.Context())
	if err != nil || len(cfg.Routes) != 2 {
		t.Fatalf("saved routes inaccessible: %v", err)
	}
	if _, err := cfg.QimaiTableTarget("q"); err == nil {
		t.Fatal("incomplete table route eligible for delivery")
	}
	if _, err := s.SaveRoutes(t.Context(), cfg); err == nil {
		t.Fatal("missing refund status accepted on write")
	}
}
