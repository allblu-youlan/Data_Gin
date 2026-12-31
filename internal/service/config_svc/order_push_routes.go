package config_svc

import (
	"context"
	"encoding/json"
	"fmt"
	"os"
	"strings"

	"gin-biz-web-api/pkg/config"
	"gin-biz-web-api/pkg/orderpush"
)

const orderPushRoutesKey = "order_push_routes"

// DefaultOrderPushRoutes mirrors the original installation until the first
// explicit save. An empty saved list intentionally disables all routes.
func DefaultOrderPushRoutes() orderpush.RouteConfig {
	get := func(path, fallback string) string {
		if config.Instance() == nil {
			return fallback
		}
		return strings.TrimSpace(config.GetString(path, fallback))
	}
	qimaiStore := get("cfg.henglong.sync.shop_code", "")
	mallStore := get("cfg.henglong.sync.store_code", "")
	item := get("cfg.henglong.sync.mall_item_code", "")
	xianStore := get("cfg.xian.sync.shop_code", "")
	shopID := get("cfg.xian.shop_id", "")
	cfg := orderpush.RouteConfig{Routes: []orderpush.Route{
		{Code: orderpush.TargetQimaiHangzhouHenglong, Name: "杭州恒隆", Source: orderpush.SourceQimai,
			Store: qimaiStore, Status: get("cfg.henglong.sync.status", "70"), Method: orderpush.MethodHenglong,
			Enabled: qimaiStore != "" && mallStore != "" && item != "",
			Params:  map[string]string{"mall_store_code": mallStore, "mall_item_code": item}},
		{Code: orderpush.TargetQimaiXian, Name: "西岸野选", Source: orderpush.SourceQimai,
			Store: xianStore, Status: get("cfg.xian.sync.status", "70"), Method: orderpush.MethodXian,
			Enabled: xianStore != "" && shopID != "", Params: map[string]string{"shop_id": shopID, "shop_name": get("cfg.xian.shop_name", "")}},
	}}
	for _, entry := range []struct{ method, name, store string }{
		{"jialicheng", "嘉里城", "ABCN001A004"}, {"panlong", "蟠龙", "ABCN001A005"},
		{"qiantan", "前滩", "ABCN001P012"}, {"shangsheng", "上生新所", "ABCN001A001"},
		{"xintiandi", "新天地", "ABCN001A003"},
	} {
		cfg.Routes = append(cfg.Routes, orderpush.Route{Code: entry.method, Name: entry.name, Source: orderpush.SourceBojun,
			Store: entry.store, Method: entry.method, Enabled: true, Params: map[string]string{}})
	}
	cfg.Routes = append(cfg.Routes, orderpush.Route{Code: orderpush.TargetBojunHangzhouHenglong, Name: "杭州恒隆",
		Source: orderpush.SourceBojun, Store: "ABCN002A001", Method: orderpush.MethodHenglong, Enabled: true,
		Params: map[string]string{"mall_store_code": "416201", "mall_item_code": "E6600000099"}})
	xinjia := strings.ToUpper(strings.TrimSpace(os.Getenv("SHANGHAI_XINJIA_CENTER_BOJUN_STORE_CODE")))
	_, occupied := cfg.ForStore(orderpush.SourceBojun, xinjia)
	cfg.Routes = append(cfg.Routes, orderpush.Route{Code: "xinjia_center", Name: "新嘉中心", Source: orderpush.SourceBojun,
		Store: xinjia, Method: "xinjia_center", Enabled: xinjia != "" && !occupied, Params: map[string]string{}})
	return cfg
}

func (s *OrderPushSkipConfigService) GetRoutes(ctx context.Context) (orderpush.RouteConfig, error) {
	if s.configDAO == nil {
		return DefaultOrderPushRoutes(), nil
	}
	raw, exists, err := s.configDAO.GetValue(ctx, orderPushRoutesKey)
	if err != nil {
		return orderpush.RouteConfig{}, err
	}
	if !exists {
		return DefaultOrderPushRoutes(), nil
	}
	var cfg orderpush.RouteConfig
	if err := json.Unmarshal([]byte(raw), &cfg); err != nil {
		return orderpush.RouteConfig{}, fmt.Errorf("读取店铺路由: %w", err)
	}
	return cfg.Normalized()
}

func (s *OrderPushSkipConfigService) SaveRoutes(ctx context.Context, cfg orderpush.RouteConfig) (orderpush.RouteConfig, error) {
	normalized, err := cfg.Normalized()
	if err != nil {
		return orderpush.RouteConfig{}, err
	}
	data, err := json.Marshal(normalized)
	if err != nil {
		return orderpush.RouteConfig{}, err
	}
	if err := s.configDAO.SetValue(ctx, orderPushRoutesKey, string(data)); err != nil {
		return orderpush.RouteConfig{}, err
	}
	return normalized, nil
}
