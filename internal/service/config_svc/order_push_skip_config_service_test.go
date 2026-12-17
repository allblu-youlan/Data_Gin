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

func TestListTargetsMergesBuiltinAndConfiguredDestinations(t *testing.T) {
	service := &OrderPushSkipConfigService{
		destinationDAO: fakePushDestinationLister{destinations: []model.DestinationDefinition{
			{Name: "自定义目标", Code: "custom_target"},
			{Name: "重复前滩", Code: "qiantan"},
		}},
	}

	targets, err := service.ListTargets(context.Background())
	if err != nil {
		t.Fatalf("ListTargets returned error: %v", err)
	}

	if !hasTarget(targets, orderpush.TargetQimaiHangzhouHenglong) {
		t.Fatal("targets missing qimai hangzhou")
	}
	if !hasTarget(targets, orderpush.TargetQimaiXian) {
		t.Fatal("targets missing qimai xian")
	}
	if !hasTarget(targets, orderpush.TargetBojunHangzhouHenglong) {
		t.Fatal("targets missing bojun hangzhou")
	}
	if !hasTarget(targets, "xinjia_center") {
		t.Fatal("targets missing xinjia center")
	}
	if !hasTarget(targets, "custom_target") {
		t.Fatal("targets missing custom destination")
	}

	countQiantan := 0
	for _, target := range targets {
		if target.Code == "qiantan" {
			countQiantan++
		}
	}
	if countQiantan != 1 {
		t.Fatalf("qiantan count = %d, want 1", countQiantan)
	}
}

func TestListTargetsKeepsBojunKerryStoresIndependent(t *testing.T) {
	t.Setenv("QIMAI_DELIVERY_ENABLED", "false")
	service := &OrderPushSkipConfigService{}
	targets, err := service.ListTargets(t.Context())
	if err != nil {
		t.Fatal(err)
	}
	names := make(map[string]string)
	for _, target := range targets {
		names[target.Code] = target.Name
	}
	if names["jialicheng"] != "伯俊-上海嘉里城" || names["hangzhou_kerry_allblu"] != "伯俊-杭州嘉里城allblu正式店" {
		t.Fatalf("Kerry skip targets do not preserve separate stores: %+v", targets)
	}
}

func hasTarget(targets []orderpush.TargetOption, code string) bool {
	for _, target := range targets {
		if target.Code == code {
			return true
		}
	}
	return false
}

func TestListTargetsAppendsEnabledQimaiStores(t *testing.T) {
	t.Setenv("QIMAI_DELIVERY_TARGETS_JSON", `[{"code":"new_shop","name":"新增门店","protocol":"xian","shop_code":"s991"}]`)
	service := &OrderPushSkipConfigService{}
	for _, tc := range []struct {
		flag string
		want bool
	}{{"false", false}, {"true", true}} {
		t.Run(tc.flag, func(t *testing.T) {
			t.Setenv("QIMAI_DELIVERY_ENABLED", tc.flag)
			got, err := service.ListTargets(context.Background())
			if err != nil {
				t.Fatal(err)
			}
			if hasTarget(got, "new_shop") != tc.want || !hasTarget(got, orderpush.TargetQimaiXian) {
				t.Fatalf("targets %+v", got)
			}
		})
	}
}
