package send

import (
	"fmt"
	"io"
	"net/http"
	"strings"
	"testing"
	"time"
)

func TestPostSaleBoundsRequestLifetime(t *testing.T) {
	original := http.DefaultTransport
	t.Cleanup(func() { http.DefaultTransport = original })
	http.DefaultTransport = salesDataTestTransport(func(request *http.Request) (*http.Response, error) {
		deadline, ok := request.Context().Deadline()
		if !ok || time.Until(deadline) <= 0 || time.Until(deadline) > 10*time.Second {
			return nil, fmt.Errorf("expected a deadline within 10 seconds, got %v", deadline)
		}
		return &http.Response{
			StatusCode: http.StatusOK,
			Body:       io.NopCloser(strings.NewReader(`{"errorCode":"0"}`)),
			Request:    request,
		}, nil
	})

	ok, err := PostSale("https://sales.test", "01", "test", "测试店", "2026-01-01 01:02:03", "Q1", "1", "0", "1", nil)
	if err != nil || !ok {
		t.Fatalf("PostSale() = %t, %v", ok, err)
	}
}
