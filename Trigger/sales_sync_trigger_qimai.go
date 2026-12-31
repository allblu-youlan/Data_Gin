package Trigger

import (
	"context"
	"fmt"

	send "gin-biz-web-api/Trigger/Send_Data"
	"gin-biz-web-api/internal/dao/data_dao"
	"gin-biz-web-api/model"
	"gin-biz-web-api/pkg/config"
	"gin-biz-web-api/pkg/orderpush"
)

type SalesSyncTrigger struct {
	qimaiPushWorker
}

func NewSalesSyncTrigger() *SalesSyncTrigger {
	worker := newQimaiPushWorker()
	worker.pipelineRunDAO = data_dao.NewPipelineRunDAO()
	return &SalesSyncTrigger{worker}
}

func (t *SalesSyncTrigger) Trigger(ctx context.Context) error {
	return t.TriggerWithParams(ctx, "", "", "", "")
}

func (t *SalesSyncTrigger) TriggerWithParams(ctx context.Context, shopCode, status, storecode, mallitemcode string) error {
	return t.run(ctx, qimaiPushRequest{
		method: orderpush.MethodHenglong, shop: shopCode, status: status, mallStore: storecode, mallItem: mallitemcode,
	}, sendQimaiHenglong)
}

func sendQimaiHenglong(ctx context.Context, route orderpush.Route, order model.QIMAI_ORDER_DATA, entry *model.DeliveryLog) error {
	amount := float64(order.ActualAmount) / 100.0
	result, err := send.SendSalesDataWithResultContext(
		ctx, amount, order.OrderNo, order.CompletedAt, route.Params["mall_store_code"], route.Params["mall_item_code"], "SA",
	)
	if result != nil {
		entry.RequestBody = result.RequestBody
		entry.ResponseBody = result.ResponseBody
		entry.HTTPStatus = result.HTTPStatus
		entry.Success = err == nil && result.Success
	}
	if err != nil {
		return err
	}
	message := fmt.Sprintf("企迈%s销售数据上传成功\n日期: %s\n交易ID: %s\n金额: %.2f",
		route.Name, send.GetYesterdayDate(), order.OrderNo, amount)
	if !entry.Success {
		entry.ErrorMessage = "恒隆销售接口拒绝订单"
		message = fmt.Sprintf("企迈%s销售数据上传失败\n日期: %s\n交易ID: %s\n响应: %s",
			route.Name, send.GetYesterdayDate(), order.OrderNo, entry.ResponseBody)
	}
	_, _ = send.SendDingTalkMessageContext(ctx, config.GetString("cfg.dingtalk.default.token"), config.GetString("cfg.dingtalk.default.secret"), message)
	return nil
}
