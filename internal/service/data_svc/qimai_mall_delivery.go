package data_svc

import (
	"context"
	"errors"
	"fmt"
	"log"
	"time"

	send "gin-biz-web-api/Trigger/Send_Data"
	"gin-biz-web-api/config"
	"gin-biz-web-api/internal/dao/data_dao"
	"gin-biz-web-api/internal/qimaisync"
	"gin-biz-web-api/internal/service/config_svc"
	"gin-biz-web-api/model"
	"gin-biz-web-api/pkg/orderpush"

	"github.com/google/uuid"
)

type qimaiOrderStore interface {
	ListPending(context.Context, qimaisync.DeliveryKind, string, string, int64, int) ([]qimaisync.DeliveryRow, error)
	BindPushLog(context.Context, qimaisync.DeliveryRow, uint) (bool, error)
	CompletePush(context.Context, qimaisync.DeliveryRow, uint) (bool, error)
}

type qimaiAttemptLogs interface {
	Create(context.Context, *model.DeliveryLog) (uint, error)
	QimaiBoundAttempts(context.Context, []uint) (map[uint]model.DeliveryLog, error)
	FinishQimaiAttempt(context.Context, *model.DeliveryLog) error
}

type qimaiMallDelivery struct {
	store  qimaiOrderStore
	logs   qimaiAttemptLogs
	send   func(context.Context, config.QimaiMallTarget, send.QimaiMallOrder) (*send.SalesDataResult, error)
	notify func(context.Context, config.QimaiMallTarget, string) error
	target config.QimaiMallTarget
	trace  string
	runID  uint
}

type qimaiCounts struct{ success, failed, skipped int }

func RunQimaiMallDelivery(ctx context.Context, cfg config.QimaiSyncConfig, target config.QimaiMallTarget) (err error) {
	store, err := qimaisync.OpenOracleStore(ctx, cfg.Oracle)
	if err != nil {
		return err
	}
	defer func() { err = errors.Join(err, store.Close()) }()
	policies, err := config_svc.NewOrderPushSkipConfigService().Get(ctx)
	if err != nil {
		return err
	}
	runs := data_dao.NewPipelineRunDAO()
	trace := uuid.NewString()
	runID, err := runs.Create(ctx, &model.PipelineRun{TraceID: trace, RunType: "delivery", TriggerType: "schedule", Status: "running", StartedAt: &model.TimeNormal{Time: time.Now()}})
	if err != nil {
		return err
	}
	service := qimaiMallDelivery{store: store, logs: data_dao.NewDeliveryLogDAO(), send: send.SendQimaiMallOrder, notify: send.NotifyQimaiMall, target: target, trace: trace, runID: runID}
	var totals qimaiCounts
	saleErr := service.scan(ctx, qimaisync.SaleDelivery, target.SaleStatus, cfg.BatchSize, policies.PolicyForTarget(target.Code), &totals)
	refundErr := service.scan(ctx, qimaisync.RefundDelivery, target.RefundStatus, cfg.BatchSize, orderpush.SkipPolicy{}, &totals)
	scanErr := errors.Join(saleErr, refundErr)
	status := "success"
	if scanErr != nil || totals.failed > 0 {
		status = "failed"
		if totals.success > 0 {
			status = "partial_success"
		}
	}
	summary := fmt.Sprintf("企迈 %s：送达 %d，少推 %d，失败或待核对 %d", target.Code, totals.success, totals.skipped, totals.failed)
	if scanErr != nil {
		summary += "；" + scanErr.Error()
	}
	finishCtx, cancel := context.WithTimeout(context.WithoutCancel(ctx), 5*time.Second)
	defer cancel()
	return errors.Join(scanErr, runs.FinishWithTotal(finishCtx, runID, status, totals.success+totals.skipped+totals.failed, totals.success, totals.failed, summary))
}

func (s *qimaiMallDelivery) scan(ctx context.Context, kind qimaisync.DeliveryKind, status string, pageSize int, policy orderpush.SkipPolicy, totals *qimaiCounts) error {
	var cursor int64
	position := 0
	for {
		rows, err := s.store.ListPending(ctx, kind, s.target.ShopCode, status, cursor, pageSize)
		if err != nil {
			return err
		}
		if len(rows) == 0 {
			return nil
		}
		var bound []uint
		for _, row := range rows {
			if row.PushLogID != 0 {
				bound = append(bound, row.PushLogID)
			}
		}
		attempts, err := s.logs.QimaiBoundAttempts(ctx, bound)
		if err != nil {
			return err
		}
		for _, row := range rows {
			cursor = row.ID
			if row.PushLogID != 0 {
				if l, exists := attempts[row.PushLogID]; exists {
					// Keep all existing attempts held; only a matching durable success
					// can repair its Oracle acknowledgement without sending again.
					if l.Success && l.Status == "success" && l.SourceCode == "qimai_order" &&
						l.DestinationCode == s.target.Code && l.DatasetKind == string(kind) &&
						l.CleanRecordID == uint(row.ID) && l.BusinessKey == row.BusinessNo {
						if _, err := s.store.CompletePush(ctx, row, row.PushLogID); err != nil {
							return err
						}
					}
					continue
				}
				// A deleted log resumes the normal eligibility/skip-policy path.
				// BindPushLog replaces its original binding through the existing CAS.
			}
			position++
			if err := s.deliver(ctx, row, policy.ShouldSkip(position), totals); err != nil {
				return err
			}
		}
		if len(rows) < pageSize {
			return nil
		}
	}
}

func (s *qimaiMallDelivery) deliver(ctx context.Context, row qimaisync.DeliveryRow, skip bool, totals *qimaiCounts) error {
	attempt := &model.DeliveryLog{
		TraceID: s.trace, RunID: s.runID, CleanRecordID: uint(row.ID), BusinessKey: row.BusinessNo, DatasetKind: string(row.Kind),
		SourceCode: "qimai_order", DestinationCode: s.target.Code, DestinationName: s.target.Name,
		Status: "sending", StartedAt: &model.TimeNormal{Time: time.Now()},
	}
	id, err := s.logs.Create(ctx, attempt)
	if err != nil {
		return err
	}
	attempt.ID = id
	won, err := s.store.BindPushLog(ctx, row, id)
	if err != nil {
		// Even if Oracle lost the commit response, the mall was never called.
		// Keep an attached reservation eligible for an explicit retry.
		attempt.Status = "not_sent"
		attempt.ErrorMessage = "领取企迈订单失败，未发送至商场"
		finishCtx, cancel := context.WithTimeout(context.WithoutCancel(ctx), 5*time.Second)
		defer cancel()
		return errors.Join(err, s.logs.FinishQimaiAttempt(finishCtx, attempt))
	}
	if !won {
		attempt.Status = "superseded"
		return s.logs.FinishQimaiAttempt(ctx, attempt)
	}
	if skip {
		attempt.Status = "skipped"
		attempt.ResponseBody = "skipped_by_order_push_policy"
		totals.skipped++
		return s.logs.FinishQimaiAttempt(ctx, attempt)
	}
	order := send.QimaiMallOrder{OrderNo: row.OrderNo, OriginalOrderNo: row.OriginalOrderNo, CompletedAt: &row.CompletedAt, AmountFen: row.AmountFen, TransactionSerial: uint64(id)}
	if row.Kind == qimaisync.RefundDelivery {
		order.Refund = true
		order.RefundNo = row.BusinessNo
	}
	result, sendErr := s.send(ctx, s.target, order)
	if result != nil {
		attempt.HTTPStatus = result.HTTPStatus
		attempt.RequestBody = result.RequestBody
		attempt.ResponseBody = result.ResponseBody
	}
	switch {
	case sendErr != nil && result != nil:
		attempt.Status = "unknown"
		attempt.ErrorMessage = "商场请求结果待核对"
	case sendErr != nil:
		attempt.Status = "not_sent"
		attempt.ErrorMessage = "商场请求发送前校验失败"
	case result == nil || !result.Success:
		attempt.Status = "rejected"
		attempt.ErrorMessage = "商场拒绝交易"
	default:
		attempt.Status = "success"
		attempt.Success = true
	}
	var safeFailure interface{ SafeFailureReason() string }
	if attempt.ErrorMessage != "" && errors.As(sendErr, &safeFailure) && safeFailure.SafeFailureReason() != "" {
		attempt.ErrorMessage += "；" + safeFailure.SafeFailureReason()
	}
	resultCtx, cancel := context.WithTimeout(context.WithoutCancel(ctx), 10*time.Second)
	defer cancel()
	if err := s.logs.FinishQimaiAttempt(resultCtx, attempt); err != nil {
		return err
	}
	if attempt.Success {
		if _, err := s.store.CompletePush(resultCtx, row, id); err != nil {
			return err
		}
		totals.success++
	} else {
		totals.failed++
	}
	message := fmt.Sprintf("%s %s %s，单号 %s，金额 %d 分，日志 %d", s.target.Name, row.Kind, attempt.Status, row.BusinessNo, row.AmountFen, id)
	if err := s.notify(resultCtx, s.target, message); err != nil {
		log.Printf("企迈钉钉通知失败，推送日志 %d", id)
	}
	return nil
}

// retryQimaiDeliveryLog is called only by the authenticated single-log retry action.
// Ambiguous network outcomes and in-flight attempts must be reconciled at the mall.
func retryQimaiDeliveryLog(ctx context.Context, previous *model.DeliveryLog) (*DeliveryLogRetryResult, error) {
	if previous.Status != "rejected" && previous.Status != "not_sent" {
		return nil, fmt.Errorf("企迈日志 %d 状态 %s 不支持直接重发", previous.ID, previous.Status)
	}
	cfg, err := config.LoadQimaiSyncConfig()
	if err != nil {
		return nil, err
	}
	if !cfg.DeliveryEnabled {
		return nil, errors.New("企迈表推送未启用")
	}
	routes, err := config_svc.NewOrderPushSkipConfigService().GetRoutes(ctx)
	if err != nil {
		return nil, err
	}
	target, err := routes.QimaiTableTarget(previous.DestinationCode)
	if err != nil {
		return nil, err
	}
	store, err := qimaisync.OpenOracleStore(ctx, cfg.Oracle)
	if err != nil {
		return nil, err
	}
	defer store.Close()
	service := qimaiMallDelivery{store: store, logs: data_dao.NewDeliveryLogDAO(), send: send.SendQimaiMallOrder, notify: send.NotifyQimaiMall, target: target, trace: uuid.NewString()}
	return service.retry(ctx, previous)
}

func (s *qimaiMallDelivery) retry(ctx context.Context, previous *model.DeliveryLog) (*DeliveryLogRetryResult, error) {
	if previous.CleanRecordID == 0 || previous.ID == 0 {
		return nil, errors.New("企迈推送日志缺少关联记录")
	}
	kind := qimaisync.DeliveryKind(previous.DatasetKind)
	status := s.target.SaleStatus
	if kind == qimaisync.RefundDelivery {
		status = s.target.RefundStatus
	}
	rows, err := s.store.ListPending(ctx, kind, s.target.ShopCode, status, int64(previous.CleanRecordID)-1, 1)
	if err != nil {
		return nil, err
	}
	if len(rows) != 1 || rows[0].ID != int64(previous.CleanRecordID) || rows[0].BusinessNo != previous.BusinessKey || rows[0].PushLogID != previous.ID {
		return nil, errors.New("订单状态或推送日志已变更，请刷新后查看")
	}
	var counts qimaiCounts
	if err := s.deliver(ctx, rows[0], false, &counts); err != nil {
		return nil, err
	}
	if counts.success+counts.failed == 0 {
		return nil, errors.New("该企迈记录已由其他任务领取")
	}
	result := &DeliveryLogRetryResult{LogID: previous.ID, SourceCode: previous.SourceCode, BusinessKey: previous.BusinessKey, TargetCode: s.target.Code, TargetName: s.target.Name, Success: counts.success == 1}
	if !result.Success {
		result.ErrorMessage = "重试未确认成功，请查看新推送日志"
	}
	return result, nil
}
