package openapiadapter

import (
	"context"
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"gin-biz-web-api/internal/apidoc"
	"gin-biz-web-api/internal/openapi"
)

func TestInvokePreservesNativeAuthorizationAndMapsActualPayload(t *testing.T) {
	source := apidoc.Operation{ID: "stores", Method: "POST", Path: "/api/open/stores/query", RequestFields: []apidoc.Field{{Name: "storeCode", Type: "string", Required: true, Location: "body"}}, ResponseFields: []apidoc.Field{{Name: "code", Type: "integer"}, {Name: "msg", Type: "string"}, {Name: "data", Type: "object", Children: []apidoc.Field{{Name: "code", Type: "string"}, {Name: "secret", Type: "string"}}}}}
	cfg := openapi.DefaultConfig(source)
	cfg.RequestFields[0].Name = "shopCode"
	cfg.ResponseFields[0].Name = "shopCode"
	cfg.ResponseFields[1].Enabled = false
	contract, err := openapi.Compile(cfg, source, nil)
	if err != nil {
		t.Fatal(err)
	}
	native := http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != source.Path || r.Header.Get("Authorization") != "" {
			t.Fatal("unreviewed route or console credential forwarded")
		}
		if r.Header.Get("token") != "allowed" {
			w.WriteHeader(403)
			w.Write([]byte(`{"code":100403,"msg":"禁止访问","data":null}`))
			return
		}
		var body map[string]any
		if err := json.NewDecoder(r.Body).Decode(&body); err != nil {
			t.Fatal(err)
		}
		if body["storeCode"] != "S001" || body["shopCode"] != nil {
			t.Fatalf("native request = %#v", body)
		}
		w.Header().Set("X-RateLimit-Remaining", "29")
		w.Write([]byte(`{"code":0,"msg":"请求成功","data":{"code":"S001","secret":"hidden"}}`))
	})
	adapter := New(native, map[string]apidoc.Operation{"stores": source})
	r := httptest.NewRequest("POST", "/api/open/custom/v1/shops", strings.NewReader(`{"shopCode":"S001"}`))
	r.Header.Set("token", "allowed")
	r.Header.Set("Authorization", "Bearer console-credential")
	result, err := adapter.Invoke(context.Background(), r, contract)
	if err != nil {
		t.Fatal(err)
	}
	if result.Status != 200 || strings.Contains(string(result.Body), "secret") || !strings.Contains(string(result.Body), `"shopCode":"S001"`) {
		t.Fatalf("result = %d %s", result.Status, result.Body)
	}
	r.Header.Set("token", "denied")
	r.Body = http.NoBody
	r.Body = ioBody(`{"shopCode":"S001"}`)
	result, err = adapter.Invoke(context.Background(), r, contract)
	if err != nil || result.Status != 403 || !strings.Contains(string(result.Body), "禁止访问") {
		t.Fatalf("native permission bypassed: %+v %v", result, err)
	}
}

func ioBody(s string) io.ReadCloser { return io.NopCloser(strings.NewReader(s)) }

func TestInvokeRejectsUnknownSourceAndMalformedInput(t *testing.T) {
	called := false
	a := New(http.HandlerFunc(func(http.ResponseWriter, *http.Request) { called = true }), nil)
	_, err := a.Invoke(context.Background(), httptest.NewRequest("POST", "/", strings.NewReader(`{}`)), openapi.Contract{Config: openapi.Config{SourceID: "admin"}})
	if err == nil || called {
		t.Fatal("unregistered backend source was invoked")
	}
}

func TestInvokeKeepsTrustedClientIPWithoutForwardingUntrustedProxyHeaders(t *testing.T) {
	source := apidoc.Operation{ID: "ip", Method: "POST", Path: "/api/open/ip/query", ResponseFields: []apidoc.Field{{Name: "code", Type: "integer"}, {Name: "data", Type: "object", Children: []apidoc.Field{{Name: "value", Type: "string"}}}}}
	contract, err := openapi.Compile(openapi.DefaultConfig(source), source, nil)
	if err != nil {
		t.Fatal(err)
	}
	a := New(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.RemoteAddr != "198.51.100.42:0" || r.Header.Get("X-Forwarded-For") != "" {
			t.Fatalf("trusted client IP lost: %s %s", r.RemoteAddr, r.Header.Get("X-Forwarded-For"))
		}
		w.Write([]byte(`{"code":0,"data":{"value":"ok"}}`))
	}), map[string]apidoc.Operation{"ip": source})
	r := httptest.NewRequest("POST", "/", strings.NewReader(`{}`))
	r.RemoteAddr = "127.0.0.1:55001"
	r.Header.Set("X-Forwarded-For", "untrusted-header")
	if _, err := a.Invoke(context.Background(), r, contract, "198.51.100.42"); err != nil {
		t.Fatal(err)
	}
}
