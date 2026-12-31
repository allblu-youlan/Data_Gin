package Trigger

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"log"
	"strings"
	"time"

	"gin-biz-web-api/internal/dao/data_dao"
	"gin-biz-web-api/internal/service/config_svc"
	"gin-biz-web-api/model"
	"gin-biz-web-api/pkg/orderpush"

	"github.com/google/uuid"
)

type qimaiSalesSyncDAO interface {
	FindByShopCodeAndStatus(ctx context.Context, shopCode, status string) ([]model.QIMAI_ORDER_DATA, error)
	MarkAsSynced(ctx context.Context, id uint) error
}

type qimaiDeliveryLogCreator interface {
	Create(ctx context.Context, log *model.DeliveryLog) (uint, error)
}

type qimaiPipelineRunRecorder interface {
	Create(ctx context.Context, run *model.PipelineRun) (uint, error)
	Finish(ctx context.Context, id uint, status string, successCount, failedCount int, errorMessage string) error
}

type qimaiPushConfig interface {
	Get(ctx context.Context) (orderpush.SkipConfig, error)
	GetRoutes(ctx context.Context) (orderpush.RouteConfig, error)
}

type qimaiPushWorker struct {
	qimaiDataDAO   qimaiSalesSyncDAO
	logDAO         qimaiDeliveryLogCreator
	pipelineRunDAO qimaiPipelineRunRecorder
	skipPolicy     qimaiPushConfig
}

func newQimaiPushWorker() qimaiPushWorker {
	return qimaiPushWorker{
		qimaiDataDAO: data_dao.NewQimaiDataDAO(),
		logDAO:       data_dao.NewDeliveryLogDAO(),
		skipPolicy:   config_svc.NewOrderPushSkipConfigService(),
	}
}

type qimaiPushRequest struct{ method, shop string }

// Even queued legacy payloads can only narrow the configured store list.
func (req qimaiPushRequest) selectRoutes(cfg orderpush.RouteConfig) ([]orderpush.Route, error) {
	shop := strings.TrimSpace(req.shop)
	var routes []orderpush.Route
	if cfg.Configured {
		for _, route := range cfg.Routes {
			if route.Enabled && route.Source == orderpush.SourceQimai && route.Method == req.method &&
				(shop == "" || strings.EqualFold(shop, route.Store)) {
				routes = append(routes, route)
			}
		}
	}
	if shop != "" && len(routes) == 0 {
		return nil, fmt.Errorf("企迈店铺 %s 没有启用的 %s 推送配置", shop, req.method)
	}
	return routes, nil
}

type qimaiSendOrder func(context.Context, orderpush.QimaiMallTarget, model.QIMAI_ORDER_DATA, *model.DeliveryLog) error

func (w *qimaiPushWorker) run(ctx context.Context, req qimaiPushRequest, sendOrder qimaiSendOrder) error {
	cfg, err := w.skipPolicy.GetRoutes(ctx)
	if err != nil {
		return fmt.Errorf("查询企迈推送店铺失败: %w", err)
	}
	routes, err := req.selectRoutes(cfg)
	if err != nil || len(routes) == 0 {
		return err
	}
	policies, err := w.skipPolicy.Get(ctx)
	if err != nil {
		return fmt.Errorf("查询企迈少推送配置失败: %w", err)
	}
	var failures []error
	for _, route := range routes {
		if ctx.Err() != nil {
			return errors.Join(ctx.Err(), errors.Join(failures...))
		}
		batch := qimaiPushBatch{route: route, policy: policies.PolicyForTarget(route.Code)}
		if err := w.pushStore(ctx, batch, sendOrder); err != nil {
			failures = append(failures, fmt.Errorf("企迈店铺 %s (%s): %w", route.Name, route.Store, err))
		}
	}
	return errors.Join(failures...)
}

type qimaiPushBatch struct {
	route   orderpush.Route
	policy  orderpush.SkipPolicy
	traceID string
	runID   uint
}

func (w *qimaiPushWorker) pushStore(ctx context.Context, batch qimaiPushBatch, sendOrder qimaiSendOrder) error {
	route := batch.route
	target, err := route.QimaiTarget()
	if err != nil {
		return err
	}
	orders, err := w.qimaiDataDAO.FindByShopCodeAndStatus(ctx, route.Store, route.Status)
	if err != nil {
		return fmt.Errorf("查询订单数据失败: %w", err)
	}
	batch.traceID = uuid.NewString()
	if w.pipelineRunDAO != nil {
		batch.runID, err = w.pipelineRunDAO.Create(ctx, &model.PipelineRun{
			TraceID: batch.traceID, RunType: "delivery", TriggerType: "schedule", Status: "running",
			TotalCount: len(orders), StartedAt: &model.TimeNormal{Time: time.Now()},
			ErrorMessage: fmt.Sprintf("qimai_order -> %s shopCode=%s status=%s", route.Name, route.Store, route.Status),
		})
		if err != nil {
			return fmt.Errorf("创建企迈推送运行日志失败: %w", err)
		}
	}

	failed := 0
	for i, order := range orders {
		if err := ctx.Err(); err != nil {
			return err
		}
		entry := batch.deliveryLog(order, i+1)
		if !entry.Success {
			if sendErr := sendOrder(ctx, target, order, entry); sendErr != nil {
				entry.ErrorMessage = sendErr.Error()
			}
		}
		_, _ = w.logDAO.Create(ctx, entry)
		if !entry.Success {
			failed++
			log.Printf("企迈店铺 %s 订单 %s 推送失败: %s", route.Name, order.OrderNo, entry.ErrorMessage)
			continue
		}
		if err := w.qimaiDataDAO.MarkAsSynced(ctx, order.ID); err != nil {
			failed++
			log.Printf("企迈店铺 %s 订单 %s 标记同步失败: %v", route.Name, order.OrderNo, err)
		}
	}
	var pushErr error
	if failed > 0 {
		pushErr = fmt.Errorf("%d 笔订单推送或状态保存失败", failed)
	}
	if w.pipelineRunDAO == nil {
		return pushErr
	}
	status := "success"
	if failed > 0 {
		status = "partial_success"
		if failed == len(orders) {
			status = "failed"
		}
	}
	return errors.Join(pushErr, w.pipelineRunDAO.Finish(ctx, batch.runID, status, len(orders)-failed, failed, ""))
}

func (b qimaiPushBatch) deliveryLog(order model.QIMAI_ORDER_DATA, position int) *model.DeliveryLog {
	entry := &model.DeliveryLog{
		TraceID: b.traceID, RunID: b.runID, CleanRecordID: order.ID,
		SourceCode: "qimai_order", DestinationCode: b.route.Code, DestinationName: "企迈-" + b.route.Name,
		BusinessKey: order.OrderNo, SentAt: &model.TimeNormal{Time: time.Now()},
	}
	if b.policy.ShouldSkip(position) {
		body, _ := json.Marshal(map[string]interface{}{"push_skip_policy": b.policy, "position": position, "reason": b.policy.Reason(position)})
		entry.RequestBody = string(body)
		entry.ResponseBody = "skipped_by_order_push_policy"
		entry.Success = true
		entry.ErrorMessage = b.policy.Reason(position)
	}
	return entry
}
