package Trigger

import (
	"context"
	"fmt"
	"time"

	send "gin-biz-web-api/Trigger/Send_Data"
	"gin-biz-web-api/model"
	"gin-biz-web-api/pkg/config"
	"gin-biz-web-api/pkg/orderpush"
)

type XianOrderTrigger struct {
	qimaiPushWorker
}

func NewXianOrderTrigger() *XianOrderTrigger {
	return &XianOrderTrigger{newQimaiPushWorker()}
}

func (t *XianOrderTrigger) Trigger(ctx context.Context) error {
	return t.TriggerWithParams(ctx, "", "")
}

func (t *XianOrderTrigger) TriggerWithParams(ctx context.Context, shopCode, _ string) error {
	return t.run(ctx, qimaiPushRequest{method: orderpush.MethodXian, shop: shopCode}, sendQimaiXian)
}

func sendQimaiXian(ctx context.Context, target orderpush.QimaiMallTarget, order model.QIMAI_ORDER_DATA, entry *model.DeliveryLog) error {
	money := fmt.Sprintf("%.2f", float64(order.ActualAmount)/100.0)
	completed := time.Now()
	if order.CompletedAt != nil {
		completed = *order.CompletedAt
	}
	saleTime := completed.Format("2006-01-02 15:04:05")
	result, err := send.SendQimaiMallOrder(ctx, target, send.QimaiMallOrder{
		OrderNo: order.OrderNo, AmountFen: int64(order.ActualAmount), CompletedAt: &completed,
	})
	if result != nil {
		entry.RequestBody = result.RequestBody
		entry.ResponseBody = result.ResponseBody
		entry.HTTPStatus = result.HTTPStatus
		entry.Success = err == nil && result.Success
	}
	message := fmt.Sprintf("%s数据推送成功，金额为：%s，订单号为：%s，时间为：%s", target.Name, money, order.OrderNo, saleTime)
	if err != nil {
		message = fmt.Sprintf("%s数据推送失败\n订单号: %s\n金额: %s\n错误: %v", target.Name, order.OrderNo, money, err)
	} else if !entry.Success {
		entry.ErrorMessage = "西岸销售接口拒绝订单"
		message = fmt.Sprintf("%s数据推送失败，金额为：%s，订单号为：%s，时间为：%s", target.Name, money, order.OrderNo, saleTime)
	}
	_, _ = send.SendDingTalkMessageContext(ctx, config.GetString("cfg.dingtalk.xian.token"), config.GetString("cfg.dingtalk.xian.secret"), message)
	return err
}
