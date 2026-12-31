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
		"order_push_routes": `{"routes":[{"source":"bojun","store_code":"new-01","name":"滨江店","code":"new_branch","method":"panlong","enabled":true}]}`,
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
	if err != nil || original.Configured || len(original.Routes) != 9 {
		t.Fatalf("defaults=%+v err=%v", original, err)
	}
	if _, err := service.SaveRoutes(t.Context(), orderpush.RouteConfig{Routes: []orderpush.Route{}}); err != nil {
		t.Fatal(err)
	}
	cfg, err := service.GetRoutes(t.Context())
	if err != nil || !cfg.Configured || len(cfg.Routes) != 0 || cfg.Routes == nil {
		t.Fatalf("saved config=%+v err=%v", cfg, err)
	}
	original.Routes[0].Code = original.Routes[1].Code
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
	cfg := orderpush.RouteConfig{Routes: []orderpush.Route{{Code: "branch", Name: "二店", Source: "bojun", Method: "panlong", Store: "S1", Enabled: true}}}
	if _, err := service.SaveRoutes(t.Context(), cfg); err == nil || len(store) != 0 {
		t.Fatal("a new route must not inherit a delivery task's skip policy")
	}
}
