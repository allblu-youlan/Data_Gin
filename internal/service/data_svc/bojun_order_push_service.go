package data_svc

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"maps"
	"strings"
	"time"

	send "gin-biz-web-api/Trigger/Send_Data"
	"gin-biz-web-api/internal/dao/data_dao"
	"gin-biz-web-api/internal/service/config_svc"
	"gin-biz-web-api/model"
	"gin-biz-web-api/pkg/app"
	"gin-biz-web-api/pkg/orderpush"
	"gin-biz-web-api/pkg/providerhttp"
	"gin-biz-web-api/pkg/shanghaimall"

	"github.com/google/uuid"
)

const (
	bojunOrderPushSource  = "bojun_order"
	bojunOrderDatasetKind = "retail_order"
)

type bojunRetailOrderSyncUpdater interface {
	UpdateSyncStatus(ctx context.Context, id uint, synced int) error
}

type deliveryLogCreator interface {
	Create(ctx context.Context, log *model.DeliveryLog) (uint, error)
}

type BojunOrderPushService struct {
	routes              bojunRouteGetter
	retailOrderDAO      bojunRetailOrderSyncUpdater
	logDAO              deliveryLogCreator
	pipelineRunDAO      pipelineRunRecorder
	loginCircuits       map[string]providerhttp.ProviderCircuitBreaker
	loginCircuitErr     error
	loginCircuitFactory func(string) (providerhttp.ProviderCircuitBreaker, error)
}

var errBojunRoutesMissing = errors.New("请先配置店铺推送路由")

type bojunOrderPushTarget = orderpush.Route

type bojunRouteGetter interface {
	GetRoutes(context.Context) (orderpush.RouteConfig, error)
}

type bojunPushConfigGetter interface {
	bojunRouteGetter
	orderPushSkipConfigGetter
}

// The same plan is used for all pages, including the policy lookup and the
// outgoing request. A failed load must stop the sync before advancing a watermark.
type bojunPushPlan struct {
	routes   orderpush.RouteConfig
	policies OrderPushSkipConfig
}

func loadBojunPushPlan(ctx context.Context, source bojunPushConfigGetter, write bool) (bojunPushPlan, error) {
	if !write {
		return bojunPushPlan{}, nil
	}
	if source == nil {
		return bojunPushPlan{}, errBojunRoutesMissing
	}
	routes, err := source.GetRoutes(ctx)
	if err != nil {
		return bojunPushPlan{}, fmt.Errorf("load bojun push routes: %w", err)
	}
	if !routes.Configured {
		return bojunPushPlan{}, errBojunRoutesMissing
	}
	policies, err := source.Get(ctx)
	if err != nil {
		return bojunPushPlan{}, err
	}
	return bojunPushPlan{routes: routes, policies: policies}, nil
}

func (p bojunPushPlan) push(ctx context.Context, sender bojunOrderPusher, order *model.BojunRetailOrder, position int) bojunOrderPushResult {
	target, _ := p.routes.ForStore(orderpush.SourceBojun, order.StoreCode)
	return sender.pushRoutedOrder(ctx, order, target, position, p.policies.PolicyForTarget(target.Code))
}

type bojunOrderPushResult struct {
	Target          bojunOrderPushTarget
	Success         bool
	Skipped         bool
	SyncStatusSaved bool // The local status corresponding to Success was persisted.
	Error           error
}

func NewBojunOrderPushService() *BojunOrderPushService {
	return &BojunOrderPushService{
		routes:         config_svc.NewOrderPushSkipConfigService(),
		retailOrderDAO: data_dao.NewBojunRetailOrderDAO(),
		logDAO:         data_dao.NewDeliveryLogDAO(),
		pipelineRunDAO: data_dao.NewPipelineRunDAO(),
	}
}

func (s *BojunOrderPushService) PushNewOrder(ctx context.Context, order *model.BojunRetailOrder) bojunOrderPushResult {
	return s.PushNewOrderWithPolicy(ctx, order, 0, OrderPushSkipPolicy{})
}

func (s *BojunOrderPushService) PushNewOrderWithPolicy(ctx context.Context, order *model.BojunRetailOrder, position int, policy OrderPushSkipPolicy) bojunOrderPushResult {
	target, err := s.resolveTarget(ctx, order.StoreCode, "")
	if err != nil {
		return bojunOrderPushResult{Error: err}
	}
	return s.pushRoutedOrder(ctx, order, target, position, policy)
}

func (s *BojunOrderPushService) resolveTarget(ctx context.Context, store, expectedCode string) (bojunOrderPushTarget, error) {
	if s.routes == nil {
		return bojunOrderPushTarget{}, errBojunRoutesMissing
	}
	routes, err := s.routes.GetRoutes(ctx)
	if err != nil {
		return bojunOrderPushTarget{}, err
	}
	if !routes.Configured {
		return bojunOrderPushTarget{}, errBojunRoutesMissing
	}
	target, _ := routes.ForStore(orderpush.SourceBojun, store)
	if expectedCode != "" && !strings.EqualFold(target.Code, expectedCode) {
		return bojunOrderPushTarget{}, fmt.Errorf("店铺 %s 的推送目标已变更或停用，无法重推至原目标 %s", store, expectedCode)
	}
	return target, nil
}

func (s *BojunOrderPushService) pushRoutedOrder(
	ctx context.Context, order *model.BojunRetailOrder, target bojunOrderPushTarget, position int, policy OrderPushSkipPolicy,
) bojunOrderPushResult {
	if target.Code == "" {
		err := fmt.Errorf("bojun store %q has no configured push target", order.StoreCode)
		return bojunOrderPushResult{Skipped: true, Error: err}
	}
	if policy.ShouldSkip(position) {
		s.writePolicySkippedLog(ctx, order, target, policy, position)
		statusErr := s.retailOrderDAO.UpdateSyncStatus(ctx, order.ID, 1)
		return bojunOrderPushResult{
			Target:          target,
			Success:         true,
			Skipped:         true,
			SyncStatusSaved: statusErr == nil,
			Error:           statusErr,
		}
	}
	if err := s.allowLogin(ctx, target); err != nil {
		return bojunOrderPushResult{Target: target, Error: err}
	}

	traceID := uuid.NewString()
	startedAt := time.Now()
	runID, err := s.pipelineRunDAO.Create(ctx, &model.PipelineRun{
		TraceID:      traceID,
		RunType:      "delivery",
		TriggerType:  "event",
		Status:       "running",
		TotalCount:   1,
		StartedAt:    &model.TimeNormal{Time: startedAt},
		ErrorMessage: fmt.Sprintf("%s -> %s docno=%s", bojunOrderPushSource, target.Name, order.DocNo),
	})
	if err != nil {
		return bojunOrderPushResult{Target: target, Error: err}
	}

	success, pushErr := s.pushToTarget(ctx, traceID, runID, order, target)
	if err := s.reportLogin(ctx, target, pushErr); err != nil {
		pushErr = errors.Join(pushErr, err)
	}
	status := "success"
	successCount := 1
	failedCount := 0
	errorMessage := ""
	synced := 1
	if !success {
		status = "failed"
		successCount = 0
		failedCount = 1
		synced = 2
		if pushErr != nil {
			errorMessage = pushErr.Error()
		}
	}

	if err := s.pipelineRunDAO.Finish(ctx, runID, status, successCount, failedCount, errorMessage); err != nil && pushErr == nil {
		pushErr = err
	}
	statusErr := s.retailOrderDAO.UpdateSyncStatus(ctx, order.ID, synced)
	if statusErr != nil && pushErr == nil {
		pushErr = statusErr
	}

	return bojunOrderPushResult{
		Target:          target,
		Success:         success,
		SyncStatusSaved: statusErr == nil,
		Error:           pushErr,
	}
}

func (s *BojunOrderPushService) pushToTarget(
	ctx context.Context,
	traceID string,
	runID uint,
	order *model.BojunRetailOrder,
	target bojunOrderPushTarget,
) (bool, error) {
	if target.Method == orderpush.MethodHenglong {
		return s.pushHenglong(ctx, traceID, runID, order, target)
	}

	retailOrder := retailOrderForTarget(order, target.Params["use_completed_at"] == "true")
	result, err := shanghaimall.PushWithParams(ctx, shanghaimall.Target(target.Method), retailOrder, target.Params)
	requestBody := marshalLogJSON(resultRequestBody(result))
	responseBody := ""
	httpStatus := 0
	success := false
	if result != nil {
		responseBody = result.ResponseBody
		httpStatus = result.HTTPStatus
		success = result.Success
	}
	s.writeDeliveryLog(ctx, deliveryLogPayload{
		TraceID:       traceID,
		RunID:         runID,
		Target:        target,
		Order:         order,
		RequestBody:   requestBody,
		ResponseBody:  responseBody,
		HTTPStatus:    httpStatus,
		Success:       success,
		DeliveryError: err,
	})
	return success, err
}

func (s *BojunOrderPushService) pushHenglong(
	ctx context.Context,
	traceID string,
	runID uint,
	order *model.BojunRetailOrder,
	target bojunOrderPushTarget,
) (bool, error) {
	result, err := sendHenglongRetailOrder(ctx, target, shanghaimall.RetailOrderFromBojun(*order))
	requestBody := ""
	responseBody := ""
	httpStatus := 0
	success := false
	if result != nil {
		requestBody = result.RequestBody
		responseBody = result.ResponseBody
		httpStatus = result.HTTPStatus
		success = result.Success
	}

	s.writeDeliveryLog(ctx, deliveryLogPayload{
		TraceID:       traceID,
		RunID:         runID,
		Target:        target,
		Order:         order,
		RequestBody:   requestBody,
		ResponseBody:  responseBody,
		HTTPStatus:    httpStatus,
		Success:       success,
		DeliveryError: err,
	})
	return success, err
}

func sendHenglongRetailOrder(ctx context.Context, target orderpush.Route, retailOrder shanghaimall.RetailOrder) (*send.SalesDataResult, error) {
	if strings.TrimSpace(retailOrder.DocNo) == "" {
		return nil, fmt.Errorf("retail order docno is required")
	}
	salesType := "SA"
	storeCode := target.Params["mall_store_code"]
	mallItemCode := target.Params["mall_item_code"]
	if retailOrder.IsRefund() {
		salesType = "SR"
	}
	issuedAt := app.TimeNowInTimezone()

	result, err := send.SendSalesDataWithResultContext(
		ctx,
		retailOrder.Amount,
		retailOrder.DocNo,
		&issuedAt,
		storeCode,
		mallItemCode,
		salesType,
	)
	if err == nil && (result == nil || !result.Success) {
		response := ""
		if result != nil {
			response = result.ResponseBody
		}
		err = fmt.Errorf("%s henglong push failed: %s", target.Name, response)
	}
	return result, err
}

type deliveryLogPayload struct {
	TraceID       string
	RunID         uint
	Target        bojunOrderPushTarget
	Order         *model.BojunRetailOrder
	RequestBody   string
	ResponseBody  string
	HTTPStatus    int
	Success       bool
	DeliveryError error
}

func (s *BojunOrderPushService) writeDeliveryLog(ctx context.Context, payload deliveryLogPayload) {
	log := newBojunOrderDeliveryLog(payload, app.TimeNowInTimezone())
	_, _ = s.logDAO.Create(ctx, log)
}

func newBojunOrderDeliveryLog(payload deliveryLogPayload, sentAt time.Time) *model.DeliveryLog {
	log := &model.DeliveryLog{
		TraceID:         payload.TraceID,
		RunID:           payload.RunID,
		CleanRecordID:   payload.Order.ID,
		DestinationID:   0,
		DestinationCode: payload.Target.Code,
		DestinationName: payload.Target.Name,
		BusinessKey:     payload.Order.DocNo,
		DatasetKind:     bojunOrderDatasetKind,
		RequestBody:     payload.RequestBody,
		ResponseBody:    payload.ResponseBody,
		HTTPStatus:      payload.HTTPStatus,
		Success:         payload.Success,
		SentAt:          &model.TimeNormal{Time: sentAt},
	}
	if payload.DeliveryError != nil {
		log.ErrorMessage = payload.DeliveryError.Error()
	}
	return log
}

func (s *BojunOrderPushService) writePolicySkippedLog(ctx context.Context, order *model.BojunRetailOrder, target bojunOrderPushTarget, policy OrderPushSkipPolicy, position int) {
	requestBody := marshalLogJSON(map[string]interface{}{
		"push_skip_policy": policy,
		"position":         position,
		"reason":           policy.Reason(position),
	})
	_, _ = s.logDAO.Create(ctx, &model.DeliveryLog{
		TraceID:         uuid.NewString(),
		CleanRecordID:   order.ID,
		DestinationID:   0,
		DestinationCode: target.Code,
		DestinationName: target.Name,
		BusinessKey:     order.DocNo,
		DatasetKind:     bojunOrderDatasetKind,
		RequestBody:     requestBody,
		ResponseBody:    "skipped_by_order_push_policy",
		Success:         true,
		ErrorMessage:    policy.Reason(position),
		SentAt:          &model.TimeNormal{Time: time.Now()},
	})
}

func retailOrderForTarget(order *model.BojunRetailOrder, useCompletedAt bool) shanghaimall.RetailOrder {
	retailOrder := shanghaimall.RetailOrderFromBojun(*order)
	if useCompletedAt {
		if completedAt := formatOpenBojunCompletedAt(order.CompletedAt); completedAt != nil {
			retailOrder.SaleTime = *completedAt
		}
	}
	return retailOrder
}

func resultRequestBody(result *shanghaimall.PushResult) map[string]interface{} {
	if result == nil {
		return nil
	}
	return result.RequestBody
}

func marshalLogJSON(value interface{}) string {
	if value == nil {
		return ""
	}
	data, err := json.Marshal(redactLogValue(value))
	if err != nil {
		return fmt.Sprintf("%v", value)
	}
	return string(data)
}

func redactLogValue(value interface{}) interface{} {
	switch typed := value.(type) {
	case map[string]interface{}:
		redacted := make(map[string]interface{}, len(typed))
		maps.Copy(redacted, typed)
		for key, item := range redacted {
			if isSensitiveLogKey(key) {
				redacted[key] = "***"
				continue
			}
			redacted[key] = redactLogValue(item)
		}
		return redacted
	case []interface{}:
		redacted := make([]interface{}, 0, len(typed))
		for _, item := range typed {
			redacted = append(redacted, redactLogValue(item))
		}
		return redacted
	case []map[string]interface{}:
		redacted := make([]map[string]interface{}, 0, len(typed))
		for _, item := range typed {
			if mapped, ok := redactLogValue(item).(map[string]interface{}); ok {
				redacted = append(redacted, mapped)
			}
		}
		return redacted
	default:
		return value
	}
}

func isSensitiveLogKey(key string) bool {
	normalized := strings.ToLower(strings.ReplaceAll(strings.TrimSpace(key), "_", ""))
	for _, marker := range []string{"password", "secret", "token", "apikey", "licensekey"} {
		if strings.Contains(normalized, marker) {
			return true
		}
	}
	return false
}

func bojunBillDateTime(billDate int) *time.Time {
	text := fmt.Sprintf("%08d", billDate)
	parsed, err := time.Parse("20060102", text)
	if err != nil {
		now := time.Now()
		return &now
	}
	return &parsed
}
