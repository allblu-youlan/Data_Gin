package send

import (
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"strings"
	"testing"
	"time"
)

func TestDingTalkMessageEscapesStoreNameAndHasDeadline(t *testing.T) {
	original := http.DefaultTransport
	t.Cleanup(func() { http.DefaultTransport = original })
	const message = "门店 \"东区\"\n订单号 Q1"
	http.DefaultTransport = salesDataTestTransport(func(request *http.Request) (*http.Response, error) {
		var payload struct {
			MsgType string `json:"msgtype"`
			Text    struct {
				Content string `json:"content"`
			} `json:"text"`
		}
		if err := json.NewDecoder(request.Body).Decode(&payload); err != nil {
			return nil, err
		}
		if payload.MsgType != "text" || payload.Text.Content != message {
			return nil, fmt.Errorf("unexpected notification: %+v", payload)
		}
		deadline, ok := request.Context().Deadline()
		if !ok || time.Until(deadline) <= 0 || time.Until(deadline) > 10*time.Second {
			return nil, fmt.Errorf("expected a deadline within 10 seconds, got %v", deadline)
		}
		return &http.Response{StatusCode: http.StatusOK, Body: io.NopCloser(strings.NewReader("ok"))}, nil
	})
	if _, err := SendDingTalkMessage("test", "", message); err != nil {
		t.Fatal(err)
	}
}
