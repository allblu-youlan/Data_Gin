package config_svc

import (
	"context"
	"encoding/json"
	"fmt"
	"strings"

	"gin-biz-web-api/internal/dao/data_dao"
	"gin-biz-web-api/model"
	"gin-biz-web-api/pkg/orderpush"
)

const orderPushSkipConfigKey = "order_push_skip_policy"

type RuntimeConfigStore interface {
	GetValue(ctx context.Context, key string) (string, bool, error)
	SetValue(ctx context.Context, key string, value string) error
}

type pushDestinationLister interface {
	FindAll(ctx context.Context) ([]model.DestinationDefinition, error)
}

type OrderPushSkipConfigService struct {
	configDAO      RuntimeConfigStore
	destinationDAO pushDestinationLister
}

func NewOrderPushSkipConfigService() *OrderPushSkipConfigService {
	return NewOrderPushConfigWithStore(data_dao.NewRuntimeConfigDAO(), data_dao.NewDestinationDefinitionDAO())
}

func NewOrderPushConfigWithStore(store RuntimeConfigStore, destinations pushDestinationLister) *OrderPushSkipConfigService {
	return &OrderPushSkipConfigService{configDAO: store, destinationDAO: destinations}
}

func (s *OrderPushSkipConfigService) Get(ctx context.Context) (orderpush.SkipConfig, error) {
	value, exists, err := s.configDAO.GetValue(ctx, orderPushSkipConfigKey)
	if err != nil {
		return orderpush.SkipConfig{}, err
	}
	if !exists {
		return orderpush.SkipConfig{Targets: []orderpush.TargetSkipPolicy{}}, nil
	}
	return orderpush.ParseSkipConfigJSON(value)
}

func (s *OrderPushSkipConfigService) Save(ctx context.Context, config orderpush.SkipConfig) (orderpush.SkipConfig, error) {
	normalized, err := config.Normalized()
	if err != nil {
		return orderpush.SkipConfig{}, err
	}
	data, err := json.Marshal(normalized)
	if err != nil {
		return orderpush.SkipConfig{}, fmt.Errorf("marshal order push skip config: %w", err)
	}
	if err := s.configDAO.SetValue(ctx, orderPushSkipConfigKey, string(data)); err != nil {
		return orderpush.SkipConfig{}, err
	}
	return normalized, nil
}

func (s *OrderPushSkipConfigService) ListTargets(ctx context.Context) ([]orderpush.TargetOption, error) {
	routes, err := s.GetRoutes(ctx)
	if err != nil {
		return nil, err
	}
	targets := []orderpush.TargetOption{}
	for _, r := range routes.Routes {
		if r.Source == orderpush.SourceYouzan {
			continue
		}
		prefix := "伯俊-"
		if r.Source == orderpush.SourceQimai {
			prefix = "企迈-"
		}
		targets = appendOrderPushTarget(targets, r.Code, prefix+r.Name)
	}
	if s.destinationDAO == nil {
		return targets, nil
	}
	destinations, err := s.destinationDAO.FindAll(ctx)
	if err != nil {
		return nil, err
	}
	for _, destination := range destinations {
		targets = appendOrderPushTarget(targets, destination.Code, destination.Name)
	}
	return targets, nil
}

func appendOrderPushTarget(targets []orderpush.TargetOption, code, name string) []orderpush.TargetOption {
	code = strings.TrimSpace(code)
	name = strings.TrimSpace(name)
	if code == "" {
		return targets
	}
	for _, target := range targets {
		if strings.EqualFold(target.Code, code) {
			return targets
		}
	}
	if name == "" {
		name = code
	}
	return append(targets, orderpush.TargetOption{Code: code, Name: name})
}
