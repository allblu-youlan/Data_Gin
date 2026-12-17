package send

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"strings"
	"testing"

	"gin-biz-web-api/pkg/config"
)

func TestNotifyQimaiMallRoutesAndEscapesText(t *testing.T) {
	setupSalesDataTestConfig(t)
	cfg := config.Instance()
	cfg.Set("cfg.dingtalk.default.token", "default-token")
	cfg.Set("cfg.dingtalk.xian.token", "xian+/token")
	cfg.Set("cfg.dingtalk.xian.secret", "local-secret")
	const message = "退款\n交易号 \"123\"\\户"
	for _, tc := range []struct {
		protocol, token string
		signed          bool
	}{{"xian", "xian+/token", true}, {"henglong", "default-token", false}, {"kerry", "default-token", false}} {
		t.Run(tc.protocol, func(t *testing.T) {
			interceptQimaiMall(t, 200, `{"errcode":0,"errmsg":"ok"}`, func(r *http.Request) {
				q := r.URL.Query()
				if q.Get("access_token") != tc.token || (q.Get("sign") != "") != tc.signed || (q.Get("timestamp") != "") != tc.signed {
					t.Error("unexpected DingTalk route or signature")
				}
				var body struct {
					MsgType string `json:"msgtype"`
					Text    struct {
						Content string `json:"content"`
					} `json:"text"`
				}
				if err := json.NewDecoder(r.Body).Decode(&body); err != nil || body.MsgType != "text" || body.Text.Content != message {
					t.Fatalf("invalid message, err %v", err)
				}
			})
			if err := NotifyQimaiMall(context.Background(), QimaiMallTarget{Protocol: tc.protocol}, message); err != nil {
				t.Fatal(err)
			}
		})
	}
}

func TestNotifyQimaiMallOptionalAndRedactedErrors(t *testing.T) {
	setupSalesDataTestConfig(t)
	target := QimaiMallTarget{Protocol: "henglong"}
	interceptQimaiMall(t, 200, "", func(*http.Request) { t.Fatal("unconfigured webhook was contacted") })
	if err := NotifyQimaiMall(context.Background(), target, "message"); err != nil {
		t.Fatal(err)
	}
	config.Instance().Set("cfg.dingtalk.default.token", "private-token")
	t.Run("transport failure", func(t *testing.T) {
		old := http.DefaultTransport
		t.Cleanup(func() { http.DefaultTransport = old })
		http.DefaultTransport = salesDataTestTransport(func(r *http.Request) (*http.Response, error) { return nil, errors.New("transport " + r.URL.String()) })
		err := NotifyQimaiMall(context.Background(), target, "message")
		if err == nil || strings.Contains(err.Error(), "private-token") {
			t.Fatal("error missing or exposes token")
		}
	})
	for _, tc := range []struct {
		name, body string
		status     int
	}{
		{"rejected", `{"errcode":999,"errmsg":"token private-token invalid"}`, 200},
		{"invalid", "not-json private-token", 200},
		{"missing", `{}`, 200},
		{"http failure", "private-token", 502},
	} {
		t.Run(tc.name, func(t *testing.T) {
			interceptQimaiMall(t, tc.status, tc.body, nil)
			err := NotifyQimaiMall(context.Background(), target, "message")
			if err == nil || strings.Contains(err.Error(), "private-token") {
				t.Fatal("error missing or exposes token")
			}
		})
	}
}
