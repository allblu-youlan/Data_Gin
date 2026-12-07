package middleware

import (
	"bytes"
	"errors"
	"io"
	"net/http"
	"net/http/httptest"
	"net/url"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/gin-gonic/gin"
	"go.uber.org/zap"
	"go.uber.org/zap/zaptest/observer"

	"gin-biz-web-api/pkg/config"
	"gin-biz-web-api/pkg/logger"
)

func TestAccessLogDoesNotReadRequestBodyWhenInfoIsDisabled(t *testing.T) {
	gin.SetMode(gin.TestMode)
	if config.Instance() == nil {
		directory := t.TempDir()
		if err := os.WriteFile(filepath.Join(directory, "config.yaml"), []byte("app: {}\n"), 0600); err != nil {
			t.Fatal(err)
		}
		config.NewConfig("", directory+string(os.PathSeparator))
	}
	settings := config.Instance()
	previousPath := settings.Get("cfg.upload.static_fs_relative_path")
	settings.Set("cfg.upload.static_fs_relative_path", "/uploads/")
	core, logs := observer.New(zap.WarnLevel)
	previousLogger := logger.Logger
	logger.Logger = zap.New(core)
	t.Cleanup(func() {
		logger.Logger = previousLogger
		settings.Set("cfg.upload.static_fs_relative_path", previousPath)
	})
	body := &accessLogCountingReader{reader: strings.NewReader(`{"value":"original"}`)}
	request := httptest.NewRequest(http.MethodPost, "/test", body)
	request.Header.Set("Content-Type", "application/json")
	router := gin.New()
	router.Use(AccessLog())
	router.POST("/test", func(c *gin.Context) {
		if body.reads != 0 {
			t.Error("disabled access log consumed the request before its handler")
		}
		payload, err := io.ReadAll(c.Request.Body)
		if err != nil || string(payload) != `{"value":"original"}` {
			t.Fatalf("handler body=%q err=%v", payload, err)
		}
		c.JSON(http.StatusOK, gin.H{"code": 0})
	})
	recorder := httptest.NewRecorder()
	router.ServeHTTP(recorder, request)
	if recorder.Code != http.StatusOK || logs.Len() != 0 {
		t.Fatalf("status=%d logs=%d", recorder.Code, logs.Len())
	}
}

type accessLogCountingReader struct {
	reader io.Reader
	reads  int
}

func (reader *accessLogCountingReader) Read(data []byte) (int, error) {
	reader.reads++
	return reader.reader.Read(data)
}

func TestAccessLogRedactsFeishuOAuthWithoutChangingRequest(t *testing.T) {
	req := httptest.NewRequest("GET", "/api/v1/feishu-mention-view/callback?code=oauth-secret&state=state-secret", nil)
	u, uri, q := sanitizedAccessLogURL(req)
	if strings.Contains(u+uri+q, "oauth-secret") || strings.Contains(u+uri+q, "state-secret") {
		t.Fatal("OAuth credentials leaked")
	}
	if req.URL.Query().Get("code") != "oauth-secret" {
		t.Fatal("logger changed authorization code")
	}
	var output bytes.Buffer
	previous := gin.DefaultWriter
	gin.DefaultWriter = &output
	t.Cleanup(func() { gin.DefaultWriter = previous })
	router := gin.New()
	router.Use(ConsoleAccessLog())
	router.GET("/api/v1/feishu-mention-view/callback", func(c *gin.Context) { c.Status(204) })
	router.ServeHTTP(httptest.NewRecorder(), req)
	if strings.Contains(output.String(), "oauth-secret") || strings.Contains(output.String(), "state-secret") {
		t.Fatal("console leaked OAuth credentials")
	}
}

func TestAccessLogSanitizesPrivateErrors(t *testing.T) {
	gin.SetMode(gin.TestMode)
	context, _ := gin.CreateTestContext(httptest.NewRecorder())
	privateError := errors.New("storage password=database-secret https://example.test/file?token=query-secret")
	_ = context.Error(privateError).SetType(gin.ErrorTypePrivate)

	got := sanitizedAccessLogPrivateErrors(context)
	for _, forbidden := range []string{"database-secret", "query-secret"} {
		if strings.Contains(got, forbidden) {
			t.Fatalf("sanitized private errors leaked %q: %s", forbidden, got)
		}
	}
	if !strings.Contains(got, "storage password=***") || !strings.Contains(got, "token=***") {
		t.Fatalf("sanitized private errors lost diagnostic context: %s", got)
	}
}

func TestAccessLogWriterDoesNotBufferExcelResponses(t *testing.T) {
	gin.SetMode(gin.TestMode)
	recorder := httptest.NewRecorder()
	context, _ := gin.CreateTestContext(recorder)
	context.Writer.Header().Set(
		"Content-Type",
		"application/vnd.openxmlformats-officedocument.spreadsheetml.sheet",
	)
	writer := &AccessLogWriter{
		ResponseWriter: context.Writer,
		body:           bytes.NewBuffer(nil),
	}

	payload := []byte("PK\x03\x04xlsx")
	if _, err := writer.Write(payload); err != nil {
		t.Fatalf("Write() error=%v", err)
	}
	if writer.body.Len() != 0 {
		t.Fatalf("access log buffered %d Excel bytes", writer.body.Len())
	}
	if got := recorder.Body.Bytes(); !bytes.Equal(got, payload) {
		t.Fatalf("response=%q, want %q", got, payload)
	}
}

func TestAccessLogWriterBoundsTextualResponsePreview(t *testing.T) {
	gin.SetMode(gin.TestMode)
	recorder := httptest.NewRecorder()
	context, _ := gin.CreateTestContext(recorder)
	context.Writer.Header().Set("Content-Type", "application/json; charset=utf-8")
	writer := &AccessLogWriter{
		ResponseWriter: context.Writer,
		body:           bytes.NewBuffer(nil),
	}

	payload := bytes.Repeat([]byte("x"), maxAccessLogResponseBodyBytes+1)
	if _, err := writer.Write(payload); err != nil {
		t.Fatalf("Write() error=%v", err)
	}
	if writer.body.Len() != maxAccessLogResponseBodyBytes || !writer.truncated {
		t.Fatalf("preview bytes=%d truncated=%t", writer.body.Len(), writer.truncated)
	}
	if got := recorder.Body.Len(); got != len(payload) {
		t.Fatalf("response bytes=%d, want %d", got, len(payload))
	}
}

func TestAccessLogRequestBodyKeepsHandlerPayloadBounded(t *testing.T) {
	tests := []struct {
		name          string
		contentLength int64
		body          []byte
		wantCaptured  bool
	}{
		{name: "small body", contentLength: 4, body: []byte("test"), wantCaptured: true},
		{name: "large known body", contentLength: maxAccessLogRequestBodyBytes + 1, body: bytes.Repeat([]byte("x"), maxAccessLogRequestBodyBytes+1)},
		{name: "large chunked body", contentLength: -1, body: bytes.Repeat([]byte("x"), maxAccessLogRequestBodyBytes+1)},
	}
	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			request := httptest.NewRequest(http.MethodPost, "/resource", bytes.NewReader(test.body))
			request.ContentLength = test.contentLength

			captured := accessLogRequestBody(request)
			remaining, err := io.ReadAll(request.Body)
			if err != nil || !bytes.Equal(remaining, test.body) {
				t.Fatalf("remaining=%d err=%v, want original=%d", len(remaining), err, len(test.body))
			}
			if (len(captured) > 0) != test.wantCaptured {
				t.Fatalf("captured=%d, want captured=%t", len(captured), test.wantCaptured)
			}
		})
	}
}

func TestAccessLogSanitizesCredentialsWithoutMutatingRequest(t *testing.T) {
	request := httptest.NewRequest(
		http.MethodPost,
		"/api/v1/weather-exports/job/content?page=2&token=query-secret",
		strings.NewReader("token=form-secret&reason=manual"),
	)
	request.Host = "example.test"
	request.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	request.Header.Set("Token", "header-secret")
	request.Header.Set("Idempotency-Key", "weather-export-key")

	requestURL, requestURI, requestQuery := sanitizedAccessLogURL(request)
	headers := sanitizedAccessLogHeaders(request.Header)
	body := sanitizedAccessLogRequestBody(
		"application/x-www-form-urlencoded",
		[]byte("token=form-secret&reason=manual"),
		nil,
	)

	for name, value := range map[string]string{
		"request URL":   requestURL,
		"request URI":   requestURI,
		"request query": requestQuery,
		"header":        headers.Get("Token"),
		"body":          body,
	} {
		if strings.Contains(value, "secret") {
			t.Fatalf("%s leaked a credential: %q", name, value)
		}
	}
	if requestQuery != "page=2&token=%5BREDACTED%5D" ||
		headers.Get("Token") != accessLogRedactedValue ||
		headers.Get("Idempotency-Key") != "weather-export-key" ||
		body != "reason=manual&token=%5BREDACTED%5D" {
		t.Fatalf(
			"requestURL=%q requestURI=%q requestQuery=%q headers=%v body=%q",
			requestURL,
			requestURI,
			requestQuery,
			headers,
			body,
		)
	}
	if request.Header.Get("Token") != "header-secret" || request.URL.RawQuery != "page=2&token=query-secret" {
		t.Fatal("sanitization mutated the original request")
	}
}

func TestAccessLogSanitizesNestedJSONAndMultipartFields(t *testing.T) {
	jsonBody := []byte(`{"reason":"manual","credentials":{"accessToken":"token-value","password":"password-value"},"items":[{"x-cy-signature":"signature-value","name":"weather"}]}`)
	sanitizedJSON := sanitizedAccessLogRequestBody("application/json", jsonBody, nil)
	for _, secret := range []string{"token-value", "password-value", "signature-value"} {
		if strings.Contains(sanitizedJSON, secret) {
			t.Fatalf("sanitized JSON leaked %q: %s", secret, sanitizedJSON)
		}
	}
	for _, retained := range []string{`"reason":"manual"`, `"name":"weather"`} {
		if !strings.Contains(sanitizedJSON, retained) {
			t.Fatalf("sanitized JSON dropped non-sensitive field %q: %s", retained, sanitizedJSON)
		}
	}

	multipart := url.Values{
		"token":  {"multipart-secret"},
		"reason": {"manual"},
	}
	sanitizedMultipart := sanitizedAccessLogRequestBody("multipart/form-data", nil, multipart)
	if strings.Contains(sanitizedMultipart, "multipart-secret") ||
		sanitizedMultipart != "reason=manual&token=%5BREDACTED%5D" {
		t.Fatalf("sanitized multipart body=%q", sanitizedMultipart)
	}
}

func TestAccessLogOmitsUnparseableOrUnstructuredBodies(t *testing.T) {
	tests := []struct {
		name        string
		contentType string
		body        []byte
		want        string
	}{
		{name: "invalid JSON", contentType: "application/json", body: []byte(`{"token":`), want: "[unparseable JSON body omitted]"},
		{name: "invalid form", contentType: "application/x-www-form-urlencoded", body: []byte("token=%zz"), want: "[unparseable form body omitted]"},
		{name: "plain text", contentType: "text/plain", body: []byte("possibly sensitive"), want: "[unstructured request body omitted]"},
	}
	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			if got := sanitizedAccessLogRequestBody(test.contentType, test.body, nil); got != test.want {
				t.Fatalf("sanitizedAccessLogRequestBody()=%q, want %q", got, test.want)
			}
		})
	}
}

func TestAccessLogSanitizesStructuredResponseBodies(t *testing.T) {
	body := []byte(`{"token":"response-secret","data":{"name":"weather"}}`)
	got := sanitizedAccessLogBody("application/json; charset=utf-8", body, nil)
	if strings.Contains(got, "response-secret") {
		t.Fatalf("sanitized response leaked a credential: %s", got)
	}
	if !strings.Contains(got, `"name":"weather"`) ||
		!strings.Contains(got, `"token":"[REDACTED]"`) {
		t.Fatalf("sanitized response=%q", got)
	}
}

func TestAssetAccessLogKeepsRecordValuesOutOfLogs(t *testing.T) {
	if config.Instance() == nil {
		dir := t.TempDir()
		if err := os.WriteFile(filepath.Join(dir, "config.yaml"), []byte("app: {}\n"), 0600); err != nil {
			t.Fatal(err)
		}
		config.NewConfig("", dir+string(os.PathSeparator))
	}
	cfg := config.Instance()
	origPath := cfg.Get("cfg.upload.static_fs_relative_path")
	cfg.Set("cfg.upload.static_fs_relative_path", "/uploads/")
	core, logs := observer.New(zap.InfoLevel)
	origLogger := logger.Logger
	logger.Logger = zap.New(core)
	t.Cleanup(func() { logger.Logger = origLogger; cfg.Set("cfg.upload.static_fs_relative_path", origPath) })
	route := "/api/v1/data-assets/systems/:id/members/:memberId/rows/search"
	path := "/api/v1/data-assets/systems/1/members/2/rows/search"
	engine := gin.New()
	engine.Use(AccessLog())
	engine.POST(route, func(c *gin.Context) { c.JSON(200, gin.H{"customer": "private-name"}) })
	w := httptest.NewRecorder()
	r := httptest.NewRequest("POST", path, strings.NewReader(`{"filters":[{"value":"private-key"}]}`))
	r.Header.Set("Content-Type", "application/json")
	engine.ServeHTTP(w, r)
	if w.Code != 200 || !strings.Contains(w.Body.String(), "private-name") || logs.Len() != 1 {
		t.Fatal(w.Code, logs.Len())
	}
	fields := logs.All()[0].ContextMap()
	for _, key := range []string{"request_body", "response_body"} {
		if _, ok := fields[key]; ok {
			t.Fatalf("资产请求含正文日志字段 %s", key)
		}
	}
}
