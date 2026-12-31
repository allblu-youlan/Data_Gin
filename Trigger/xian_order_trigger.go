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

func (t *XianOrderTrigger) TriggerWithParams(ctx context.Context, shopCode, status string) error {
	return t.run(ctx, qimaiPushRequest{method: orderpush.MethodXian, shop: shopCode, status: status}, sendQimaiXian)
}

func sendQimaiXian(ctx context.Context, route orderpush.Route, order model.QIMAI_ORDER_DATA, entry *model.DeliveryLog) error {
	shopName := route.Params["shop_name"]
	if shopName == "" {
		shopName = route.Name
	}
	money := fmt.Sprintf("%.2f", float64(order.ActualAmount)/100.0)
	completed := time.Now()
	if order.CompletedAt != nil {
		completed = *order.CompletedAt
	}
	saleTime := completed.Format("2006-01-02 15:04:05")
	success, err := send.PostSaleContext(
		ctx, config.GetString("cfg.xian.url"), route.Params["shop_id"], config.GetString("cfg.xian.app_secret"),
		shopName, saleTime, order.OrderNo, money, "0", money, []string{},
	)
	entry.Success = err == nil && success
	message := fmt.Sprintf("%s数据推送成功，金额为：%s，订单号为：%s，时间为：%s", route.Name, money, order.OrderNo, saleTime)
	if err != nil {
		message = fmt.Sprintf("%s数据推送失败\n订单号: %s\n金额: %s\n错误: %v", route.Name, order.OrderNo, money, err)
	} else if !success {
		entry.ErrorMessage = "西岸销售接口拒绝订单"
		message = fmt.Sprintf("%s数据推送失败，金额为：%s，订单号为：%s，时间为：%s", route.Name, money, order.OrderNo, saleTime)
	}
	_, _ = send.SendDingTalkMessageContext(ctx, config.GetString("cfg.dingtalk.xian.token"), config.GetString("cfg.dingtalk.xian.secret"), message)
	return err
}
