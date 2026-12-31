package config_svc

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"strconv"
	"strings"

	"gin-biz-web-api/pkg/orderpush"
)

var ErrInvalidOrderPushRoutes = errors.New("店铺推送配置无效")

const orderPushRoutesKey = "order_push_routes"

func (s *OrderPushSkipConfigService) GetRoutes(ctx context.Context) (orderpush.RouteConfig, error) {
	if s.configDAO == nil {
		return orderpush.RouteConfig{}, errors.New("店铺推送配置存储未初始化")
	}
	raw, exists, err := s.configDAO.GetValue(ctx, orderPushRoutesKey)
	if err != nil {
		return orderpush.RouteConfig{}, err
	}
	if !exists {
		return orderpush.RouteConfig{Routes: []orderpush.Route{}}, nil
	}
	var cfg orderpush.RouteConfig
	if err := json.Unmarshal([]byte(raw), &cfg); err != nil {
		return orderpush.RouteConfig{}, fmt.Errorf("读取店铺路由: %w", err)
	}
	return cfg.NormalizedSnapshot()
}

func (s *OrderPushSkipConfigService) SaveRoutes(ctx context.Context, cfg orderpush.RouteConfig) (orderpush.RouteConfig, error) {
	normalized, err := cfg.Normalized()
	if err != nil {
		return orderpush.RouteConfig{}, fmt.Errorf("%w，%v", ErrInvalidOrderPushRoutes, err)
	}
	if s.destinationDAO != nil {
		if err := s.checkDestinationCodes(ctx, normalized); err != nil {
			return orderpush.RouteConfig{}, err
		}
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

// Both kinds of delivery consume the same policy namespace. Preserve legacy
// overlaps but do not let a new store inherit an unrelated task's skip policy.
func (s *OrderPushSkipConfigService) checkDestinationCodes(ctx context.Context, next orderpush.RouteConfig) error {
	destinations, err := s.destinationDAO.FindAll(ctx)
	if err != nil {
		return err
	}
	if len(destinations) == 0 {
		return nil
	}
	current, err := s.GetRoutes(ctx)
	if err != nil {
		return err
	}
	reserved := map[string]bool{}
	for _, d := range destinations {
		reserved[strings.ToLower(strings.TrimSpace(d.Code))] = true
	}
	for _, r := range current.Routes {
		delete(reserved, strings.ToLower(r.Code))
	}
	for _, r := range next.Routes {
		if reserved[strings.ToLower(r.Code)] {
			return fmt.Errorf("%w，目标编码 %s 已用于其他推送任务", ErrInvalidOrderPushRoutes, r.Code)
		}
	}
	return nil
}

// YouzanPushRoute matches the source node of an existing manual job.
func (s *OrderPushSkipConfigService) YouzanPushRoute(ctx context.Context, nodeKdtID int64) (orderpush.Route, error) {
	cfg, err := s.GetRoutes(ctx)
	if err != nil {
		return orderpush.Route{}, err
	}
	route, ok := cfg.ForStore(orderpush.SourceYouzan, strconv.FormatInt(nodeKdtID, 10))
	if !ok {
		return orderpush.Route{}, fmt.Errorf("有赞门店 %d 未配置启用的推送目标", nodeKdtID)
	}
	return route, nil
}
