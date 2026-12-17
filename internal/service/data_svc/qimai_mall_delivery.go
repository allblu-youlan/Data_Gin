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
	SuccessfulQimaiAttempts(context.Context, string, string, []uint) (map[uint]model.DeliveryLog, error)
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
		if totals.success+totals.skipped > 0 {
			status = "partial_success"
		}
	}
	summary := fmt.Sprintf("企迈 %s：送达 %d，少推 %d，失败或待核对 %d", target.Code, totals.success, totals.skipped, totals.failed)
	if scanErr != nil {
		summary += "；" + scanErr.Error()
	}
	finishCtx, cancel := context.WithTimeout(context.WithoutCancel(ctx), 5*time.Second)
	defer cancel()
	return errors.Join(scanErr, runs.Finish(finishCtx, runID, status, totals.success+totals.skipped, totals.failed, summary))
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
		confirmed, err := s.logs.SuccessfulQimaiAttempts(ctx, s.target.Code, string(kind), bound)
		if err != nil {
			return err
		}
		for _, row := range rows {
			cursor = row.ID
			if row.PushLogID != 0 {
				// A durable success can repair a lost Oracle acknowledgement. Every
				// other bound attempt (including an unknown reply) is held for review.
				if l, ok := confirmed[row.PushLogID]; ok && l.CleanRecordID == uint(row.ID) && l.BusinessKey == row.BusinessNo {
					if _, err := s.store.CompletePush(ctx, row, row.PushLogID); err != nil {
						return err
					}
				}
				continue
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
		return err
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
	order := send.QimaiMallOrder{OrderNo: row.OrderNo, OriginalOrderNo: row.OriginalOrderNo, CompletedAt: &row.CompletedAt, AmountFen: row.AmountFen}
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
	message := fmt.Sprintf("企迈 %s %s %s，单号 %s，金额 %d 分，日志 %d", s.target.Name, row.Kind, attempt.Status, row.BusinessNo, row.AmountFen, id)
	if err := s.notify(resultCtx, s.target, message); err != nil {
		log.Printf("企迈钉钉通知失败，推送日志 %d", id)
	}
	return nil
}
