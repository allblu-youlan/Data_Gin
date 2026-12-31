package data_svc

import (
	"errors"
	"net"
	"time"

	"gin-biz-web-api/connector/feishu"
	"gin-biz-web-api/model"
	"gin-biz-web-api/pkg/providerhttp"
)

// A lost response is not evidence that sending failed. Explicit provider
// rejections and pre-connect failures still use the office retry policy.
func noticeDeliveryUncertain(err error) bool {
	var bot *feishu.BotError
	if !errors.As(err, &bot) {
		return false
	}
	var network *net.OpError
	if errors.As(err, &network) && network.Op == "dial" {
		return false
	}
	switch bot.Class {
	case providerhttp.ErrorClassResponse:
		return bot.HTTPCode >= 200 && bot.HTTPCode < 300
	case providerhttp.ErrorClassCanceled, providerhttp.ErrorClassTimeout, providerhttp.ErrorClassTransport:
		return bot.HTTPCode == 0
	}
	return false
}

func unknownNoticeDelivery(now time.Time) map[string]any {
	return map[string]any{"status": model.OfficePushRunStatusUnknown, "error_code": "DELIVERY_UNKNOWN", "error_message_safe": "飞书投递结果待核实",
		"finished_at": now, "lease_token": "", "lease_expires_at": nil, "heartbeat_at": nil, "updated_at": now}
}
