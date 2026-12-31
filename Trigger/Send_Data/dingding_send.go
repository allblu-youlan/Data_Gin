package send

import (
	"bytes"
	"context"
	"crypto/hmac"
	"crypto/sha256"
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"strconv"
	"time"

	"gin-biz-web-api/pkg/config"
)

func newDingTalkTextRequest(ctx context.Context, token, secret, message string) (*http.Request, error) {
	query := url.Values{"access_token": {token}}
	if secret != "" {
		timestamp := strconv.FormatInt(time.Now().UnixMilli(), 10)
		h := hmac.New(sha256.New, []byte(secret))
		fmt.Fprintf(h, "%s\n%s", timestamp, secret)
		query.Set("timestamp", timestamp)
		query.Set("sign", base64.StdEncoding.EncodeToString(h.Sum(nil)))
	}
	payload, err := json.Marshal(map[string]any{
		"msgtype": "text", "text": map[string]string{"content": message},
	})
	if err != nil {
		return nil, err
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, "https://oapi.dingtalk.com/robot/send?"+query.Encode(), bytes.NewReader(payload))
	if err != nil {
		return nil, err
	}
	req.Header.Set("Content-Type", "application/json")
	return req, nil
}

func SendDingTalkMessage(token, secret, message string) (string, error) {
	return SendDingTalkMessageContext(context.Background(), token, secret, message)
}

func SendDingTalkMessageContext(ctx context.Context, token, secret, message string) (string, error) {
	ctx, cancel := context.WithTimeout(ctx, salesRequestTimeout)
	defer cancel()
	req, err := newDingTalkTextRequest(ctx, token, secret, message)
	if err != nil {
		return "", err
	}
	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		return "", err
	}
	defer resp.Body.Close()
	body, err := io.ReadAll(resp.Body)
	return string(body), err
}

// NotifyQimaiMall reports an order outcome to the DingTalk robot configured for the target protocol.
func NotifyQimaiMall(ctx context.Context, target QimaiMallTarget, message string) error {
	if config.Instance() == nil {
		return nil
	}
	var prefix string
	switch target.Protocol {
	case "henglong", "kerry":
		prefix = "cfg.dingtalk.default"
	case "xian":
		prefix = "cfg.dingtalk.xian"
	default:
		return fmt.Errorf("unknown Qimai notification protocol %q", target.Protocol)
	}
	token := config.GetString(prefix + ".token")
	if token == "" {
		return nil
	}
	ctx, cancel := context.WithTimeout(ctx, 5*time.Second)
	defer cancel()
	req, err := newDingTalkTextRequest(ctx, token, config.GetString(prefix+".secret"), message)
	if err != nil {
		return errors.New("cannot prepare DingTalk notification")
	}
	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		if ctx.Err() != nil {
			return ctx.Err()
		}
		// http.Client errors include the request URL, which contains the robot token.
		return errors.New("DingTalk notification request failed")
	}
	defer resp.Body.Close()
	if resp.StatusCode < 200 || resp.StatusCode >= 300 {
		return fmt.Errorf("DingTalk notification returned HTTP %d", resp.StatusCode)
	}
	var reply struct {
		Code *int `json:"errcode"`
	}
	if err := json.NewDecoder(io.LimitReader(resp.Body, 1<<16)).Decode(&reply); err != nil || reply.Code == nil {
		return errors.New("invalid DingTalk notification response")
	}
	if *reply.Code != 0 {
		return fmt.Errorf("DingTalk notification rejected with code %d", *reply.Code)
	}
	return nil
}
