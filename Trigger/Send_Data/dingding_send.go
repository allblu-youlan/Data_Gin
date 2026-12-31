package send

import (
	"bytes"
	"context"
	"crypto/hmac"
	"crypto/sha256"
	"encoding/base64"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"time"
)

func SendDingTalkMessage(token, secret, message string) (string, error) {
	return SendDingTalkMessageContext(context.Background(), token, secret, message)
}

func SendDingTalkMessageContext(ctx context.Context, token, secret, message string) (string, error) {
	ctx, cancel := context.WithTimeout(ctx, salesRequestTimeout)
	defer cancel()
	webhookURL := fmt.Sprintf("https://oapi.dingtalk.com/robot/send?access_token=%s", token)

	if secret != "" {
		timestamp := fmt.Sprintf("%d", time.Now().UnixNano()/1e6)
		stringToSign := fmt.Sprintf("%s\n%s", timestamp, secret)

		h := hmac.New(sha256.New, []byte(secret))
		h.Write([]byte(stringToSign))
		signData := h.Sum(nil)
		sign := url.QueryEscape(base64.StdEncoding.EncodeToString(signData))

		webhookURL = fmt.Sprintf("%s&timestamp=%s&sign=%s", webhookURL, timestamp, sign)
	}

	jsonData, err := json.Marshal(map[string]interface{}{
		"msgtype": "text",
		"text":    map[string]string{"content": message},
	})
	if err != nil {
		return "", err
	}

	req, err := http.NewRequestWithContext(ctx, http.MethodPost, webhookURL, bytes.NewReader(jsonData))
	if err != nil {
		return "", err
	}

	req.Header.Set("Content-Type", "application/json")

	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		return "", err
	}
	defer resp.Body.Close()

	body, err := io.ReadAll(resp.Body)
	if err != nil {
		return "", err
	}

	return string(body), nil
}
