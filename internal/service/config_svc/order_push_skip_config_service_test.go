package config_svc

import (
	"context"
	"testing"

	"gin-biz-web-api/model"
	"gin-biz-web-api/pkg/orderpush"
)

type fakePushDestinationLister struct {
	destinations []model.DestinationDefinition
}

func (f fakePushDestinationLister) FindAll(ctx context.Context) ([]model.DestinationDefinition, error) {
	_ = ctx
	return f.destinations, nil
}

func TestListTargetsMergesOnlyAPIRoutesAndDestinations(t *testing.T) {
	service := NewOrderPushConfigWithStore(routeConfigStore{}, fakePushDestinationLister{destinations: []model.DestinationDefinition{{Name: "其他任务", Code: "task"}}})
	targets, err := service.ListTargets(t.Context())
	if err != nil || len(targets) != 1 || targets[0].Code != "task" {
		t.Fatalf("uninitialized targets=%v err=%v", targets, err)
	}
	_, err = service.SaveRoutes(t.Context(), orderpush.RouteConfig{Routes: []orderpush.Route{
		{Name: "新门店一", Code: "one", Source: "qimai", Method: "kerry"},
		{Name: "新门店二", Code: "two", Source: "bojun", Method: "kerry"},
		{Name: "有赞手工推送", Code: "manual", Source: "youzan", Method: "henglong"},
	}})
	if err != nil {
		t.Fatal(err)
	}
	targets, err = service.ListTargets(t.Context())
	if err != nil || len(targets) != 3 || targets[0].Name != "企迈-新门店一" || targets[1].Name != "伯俊-新门店二" || targets[2].Code != "task" {
		t.Fatalf("targets=%v err=%v", targets, err)
	}
}
