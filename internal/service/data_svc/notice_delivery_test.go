package data_svc

import (
	"gin-biz-web-api/connector/feishu"
	"gin-biz-web-api/pkg/providerhttp"
	"testing"
)

func TestNoticeDeliveryUncertain(t *testing.T) {
	for _, tt := range []struct {
		class   providerhttp.ErrorClass
		http    int
		unknown bool
	}{
		{providerhttp.ErrorClassTimeout, 0, true},
		{providerhttp.ErrorClassResponse, 200, true},
		{providerhttp.ErrorClassTransport, 0, true},
		{providerhttp.ErrorClassRateLimited, 429, false},
		{providerhttp.ErrorClassAuth, 401, false},
		{providerhttp.ErrorClassProvider, 503, false},
	} {
		if noticeDeliveryUncertain(&feishu.BotError{Class: tt.class, HTTPCode: tt.http}) != tt.unknown {
			t.Errorf("incorrect classification for %s", tt.class)
		}
	}
}
