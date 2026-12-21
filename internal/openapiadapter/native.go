// Package openapiadapter executes reviewed native routes with their original
// authentication, service permissions and row scopes intact.
package openapiadapter

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net"
	"net/http"
	"strings"

	"gin-biz-web-api/internal/apidoc"
	"gin-biz-web-api/internal/openapi"
)

var (
	ErrInvalid = errors.New("开放接口请求参数无效")
	ErrSource  = errors.New("开放接口来源不可用")
)

const maxRequestBytes = 2 << 20
const maxResponseBytes = 32 << 20

type Adapter struct {
	handler http.Handler
	sources map[string]apidoc.Operation
}

type Result struct {
	Status int
	Header http.Header
	Body   []byte
}

func New(handler http.Handler, sources map[string]apidoc.Operation) *Adapter {
	return &Adapter{handler: handler, sources: sources}
}

func (a *Adapter) Invoke(ctx context.Context, original *http.Request, contract openapi.Contract, clientIP ...string) (Result, error) {
	source, exists := a.sources[contract.Config.SourceID]
	if !exists || a.handler == nil || source.Method != http.MethodPost || !strings.HasPrefix(source.Path, "/api/open/") || strings.ContainsAny(source.Path, ":*?") || strings.HasPrefix(source.Path, "/api/open/custom/") {
		return Result{}, ErrSource
	}
	decoder := json.NewDecoder(io.LimitReader(original.Body, maxRequestBytes+1))
	decoder.UseNumber()
	var input map[string]any
	if err := decoder.Decode(&input); err != nil || input == nil {
		return Result{}, ErrInvalid
	}
	var extra any
	if decoder.Decode(&extra) != io.EOF || decoder.InputOffset() > maxRequestBytes {
		return Result{}, ErrInvalid
	}
	body, err := contract.MapRequest(input)
	if err != nil {
		return Result{}, fmt.Errorf("%w: %s", ErrInvalid, err)
	}
	raw, err := json.Marshal(body)
	if err != nil {
		return Result{}, ErrInvalid
	}
	request := original.Clone(WithNativeInvocation(ctx))
	// The outer Gin handler resolves trusted proxy headers once. Use that
	// validated IP as the internal peer, rather than forwarding caller headers.
	if len(clientIP) > 0 {
		if net.ParseIP(clientIP[0]) == nil {
			return Result{}, ErrInvalid
		}
		request.RemoteAddr = net.JoinHostPort(clientIP[0], "0")
	}
	request.Method = source.Method
	request.URL.Path, request.URL.RawPath, request.URL.RawQuery = source.Path, "", ""
	request.URL.ForceQuery = false
	request.RequestURI = source.Path
	request.Body = io.NopCloser(bytes.NewReader(raw))
	request.ContentLength = int64(len(raw))
	request.Header = make(http.Header)
	request.Header.Set("Content-Type", "application/json")
	request.Header.Set("Accept", "application/json")
	request.Header.Set("token", original.Header.Get("token"))
	recorder := &responseBuffer{header: make(http.Header)}
	a.handler.ServeHTTP(recorder, request)
	if recorder.overflow {
		return Result{}, ErrSource
	}
	result := Result{Status: recorder.status, Header: make(http.Header), Body: recorder.body.Bytes()}
	if result.Status == 0 {
		result.Status = http.StatusOK
	}
	for _, name := range []string{"Retry-After", "X-RateLimit-Limit", "X-RateLimit-Remaining", "X-RateLimit-Reset"} {
		if value := recorder.header.Get(name); value != "" {
			result.Header.Set(name, value)
		}
	}
	if result.Status >= 400 {
		return result, nil
	}
	var payload map[string]any
	d := json.NewDecoder(bytes.NewReader(result.Body))
	d.UseNumber()
	if err := d.Decode(&payload); err != nil {
		return Result{}, ErrSource
	}
	code, ok := payload["code"].(json.Number)
	if !ok {
		return Result{}, ErrSource
	}
	if code.String() != "0" {
		return result, nil
	}
	mapped, err := contract.MapResponse(payload)
	if err != nil {
		return Result{}, fmt.Errorf("%w: 响应结构与发布契约不一致", ErrSource)
	}
	result.Body, err = json.Marshal(mapped)
	if err != nil {
		return Result{}, ErrSource
	}
	return result, nil
}

type responseBuffer struct {
	header   http.Header
	status   int
	body     bytes.Buffer
	overflow bool
}

func (b *responseBuffer) Header() http.Header { return b.header }
func (b *responseBuffer) WriteHeader(status int) {
	if b.status == 0 {
		b.status = status
	}
}
func (b *responseBuffer) Write(data []byte) (int, error) {
	if b.status == 0 {
		b.status = http.StatusOK
	}
	if b.body.Len()+len(data) > maxResponseBytes {
		b.overflow = true
		return 0, io.ErrShortBuffer
	}
	return b.body.Write(data)
}
