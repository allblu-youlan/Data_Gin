package data_ctrl_test

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"net/http/httptest"
	"strconv"
	"strings"
	"testing"

	"gin-biz-web-api/internal/apidoc"
	"gin-biz-web-api/internal/controller/data_ctrl"
	"gin-biz-web-api/internal/openapi"
	"gin-biz-web-api/internal/openapiadapter"
	management "gin-biz-web-api/internal/openapimanagement"
	"github.com/gin-gonic/gin"
)

func legacySource() apidoc.Operation {
	return apidoc.Operation{
		ID: "legacy-query", Method: "POST", Path: "/api/open/legacy/query", Title: "原生查询",
		RequestFields: []apidoc.Field{{Name: "store", Type: "integer", Required: true, Location: "body"}},
		ResponseFields: []apidoc.Field{
			{Name: "code", Type: "integer", Required: true}, {Name: "msg", Type: "string", Required: true},
			{Name: "data", Type: "object", Required: true, Children: []apidoc.Field{
				{Name: "items", Type: "object[]", Required: true, Children: []apidoc.Field{
					{Name: "id", Type: "integer", Required: true}, {Name: "name", Type: "string", Required: true},
				}},
			}},
		},
	}
}

func legacyContract(t *testing.T, change func(*openapi.Config)) openapi.Contract {
	t.Helper()
	source := legacySource()
	config := openapi.DefaultConfig(source)
	if change != nil {
		change(&config)
	}
	contract, err := openapi.Compile(config, source, nil)
	if err != nil {
		t.Fatal(err)
	}
	contract.Operation.ID, contract.Operation.Path = source.ID, source.Path
	return contract
}

func legacyRouter(lookup func(context.Context, string) (management.Version, error), handlers ...gin.HandlerFunc) *gin.Engine {
	router := gin.New()
	source := legacySource()
	router.Use(data_ctrl.NewConfigurableLegacyMiddleware(
		map[string]string{"POST " + source.Path: source.ID}, map[string]apidoc.Operation{source.ID: source}, lookup,
	))
	router.POST(source.Path, handlers...)
	return router
}

func TestLegacyOptionalFieldsRequirePublishedSelectionAndKeepExactValues(t *testing.T) {
	for _, enabled := range []bool{false, true} {
		t.Run(strconv.FormatBool(enabled), func(t *testing.T) {
			source := legacySource()
			source.ResponseFields[2].Children[0].Children = append(source.ResponseFields[2].Children[0].Children,
				apidoc.Field{Name: "internalId", Type: "number", Required: true, DefaultHidden: true})
			config := openapi.DefaultConfig(source)
			config.ResponseFields[0].Children[2].Enabled = enabled
			config.ResponseFields[0].Children[2].Name = "rowId"
			contract, err := openapi.Compile(config, source, nil)
			if err != nil {
				t.Fatal(err)
			}
			router := gin.New()
			router.Use(data_ctrl.NewConfigurableLegacyMiddleware(map[string]string{"POST " + source.Path: source.ID}, map[string]apidoc.Operation{source.ID: source}, func(context.Context, string) (management.Version, error) {
				return management.Version{Contract: contract}, nil
			}))
			router.POST(source.Path, func(c *gin.Context) {
				if !openapiadapter.IsSourceResponse(c.Request.Context()) {
					t.Fatal("published mapper did not request the source fields")
				}
				c.Data(200, "application/json", []byte(`{"code":0,"msg":"ok","data":{"items":[{"id":7,"name":"n","internalId":90071992547409931234}]}}`))
			})
			response := httptest.NewRecorder()
			router.ServeHTTP(response, httptest.NewRequest("POST", source.Path, strings.NewReader(`{"store":7}`)))
			if response.Code != 200 || strings.Contains(response.Body.String(), "internalId") {
				t.Fatalf("projection failed: %d %s", response.Code, response.Body)
			}
			if enabled != strings.Contains(response.Body.String(), `"rowId":90071992547409931234`) {
				t.Fatalf("optional source field disclosure: %s", response.Body)
			}
		})
	}
}

func TestLegacyTitleOnlyChangesPreserveNativeBytesAndUndocumentedFields(t *testing.T) {
	contract := legacyContract(t, func(c *openapi.Config) { c.Title = "修改说明后的原生查询" })
	requestBody := " {\n\"store\":7, \"nativeOnly\":true} "
	responseBody := `{"code":0, "msg":"ok", "data":{"items":[{"id":7,"name":"n","nativeOnly":"kept"}],"future":true}}`
	authCalls := 0
	router := legacyRouter(func(context.Context, string) (management.Version, error) {
		return management.Version{Contract: contract}, nil
	},
		func(c *gin.Context) { authCalls++; c.Next() },
		func(c *gin.Context) {
			body, _ := io.ReadAll(c.Request.Body)
			if string(body) != requestBody {
				t.Errorf("native body = %q", body)
			}
			c.Header("X-Native", "kept")
			c.Header("Content-Length", strconv.Itoa(len(responseBody)))
			c.Data(http.StatusOK, "application/json", []byte(responseBody))
		})
	response := httptest.NewRecorder()
	router.ServeHTTP(response, httptest.NewRequest("POST", legacySource().Path, strings.NewReader(requestBody)))
	if response.Code != 200 || response.Body.String() != responseBody || response.Header().Get("X-Native") != "kept" || authCalls != 1 {
		t.Fatalf("native response changed: %d %q, auth=%d", response.Code, response.Body.String(), authCalls)
	}
}

func TestLegacyMappingRenamesRequestAndProjectsResponse(t *testing.T) {
	contract := legacyContract(t, func(c *openapi.Config) {
		c.RequestFields[0].Name = "storeId"
		c.ResponseFields[0].Name = "records"
		c.ResponseFields[0].Children[0].Name = "itemId"
		c.ResponseFields[0].Children[1].Enabled = false
	})
	nativeCalls := 0
	router := legacyRouter(func(context.Context, string) (management.Version, error) {
		return management.Version{Contract: contract}, nil
	},
		func(c *gin.Context) {
			nativeCalls++
			body, _ := io.ReadAll(c.Request.Body)
			if string(body) != `{"store":900000000000000001}` {
				t.Errorf("native request = %s", body)
			}
			payload := `{"code":0,"msg":"ok","data":{"items":[{"id":900000000000000001,"name":"hidden","future":"hidden"}],"secret":"hidden"}}`
			c.Header("Content-Length", strconv.Itoa(len(payload)))
			c.Header("X-Native", "kept")
			c.Data(200, "application/json", []byte(payload))
		})
	response := httptest.NewRecorder()
	router.ServeHTTP(response, httptest.NewRequest("POST", legacySource().Path, strings.NewReader(`{"storeId":900000000000000001}`)))
	want := `{"code":0,"data":{"records":[{"itemId":900000000000000001}]},"msg":"ok"}`
	if response.Code != 200 || response.Body.String() != want || nativeCalls != 1 {
		t.Fatalf("response = %d %s", response.Code, response.Body.String())
	}
	if response.Header().Get("Content-Length") != strconv.Itoa(len(want)) || response.Header().Get("X-Native") != "kept" {
		t.Fatalf("headers = %#v", response.Header())
	}
}

func TestLegacyOmittedConfigurationFieldIsNotIdentity(t *testing.T) {
	contract := legacyContract(t, func(c *openapi.Config) { c.ResponseFields[0].Children = c.ResponseFields[0].Children[:1] })
	router := legacyRouter(func(context.Context, string) (management.Version, error) {
		return management.Version{Contract: contract}, nil
	},
		func(c *gin.Context) {
			c.Data(200, "application/json", []byte(`{"code":0,"msg":"ok","data":{"items":[{"id":7,"name":"hidden"}]}}`))
		})
	response := httptest.NewRecorder()
	router.ServeHTTP(response, httptest.NewRequest("POST", legacySource().Path, strings.NewReader(`{"store":7}`)))
	if response.Code != 200 || bytes.Contains(response.Body.Bytes(), []byte("hidden")) {
		t.Fatalf("omitted field leaked: %s", response.Body.String())
	}
}

func TestLegacyErrorsAndNativeAuthorizationRemainUnchanged(t *testing.T) {
	contract := legacyContract(t, func(c *openapi.Config) { c.ResponseFields[0].Name = "records" })
	for _, tt := range []struct {
		name   string
		status int
		body   string
	}{
		{name: "unauthorized", status: 401, body: `{"code":100401,"msg":"native denied","data":{}}`},
		{name: "business error", status: 200, body: `{"code":100422,"msg":"native error","data":{}}`},
	} {
		t.Run(tt.name, func(t *testing.T) {
			nativeHandlerCalls := 0
			router := legacyRouter(func(context.Context, string) (management.Version, error) {
				return management.Version{Contract: contract}, nil
			},
				func(c *gin.Context) {
					c.Header("Retry-After", "3")
					c.AbortWithStatusJSON(tt.status, json.RawMessage(tt.body))
				},
				func(c *gin.Context) { nativeHandlerCalls++; c.JSON(200, gin.H{"secret": "unreachable"}) })
			response := httptest.NewRecorder()
			router.ServeHTTP(response, httptest.NewRequest("POST", legacySource().Path, strings.NewReader(`{"store":7}`)))
			if response.Code != tt.status || response.Body.String() != tt.body || response.Header().Get("Retry-After") != "3" || nativeHandlerCalls != 0 {
				t.Fatalf("native error changed: %d %s", response.Code, response.Body.String())
			}
		})
	}
}

func TestLegacyLookupStatesAndHeaderCannotBypassDisabledState(t *testing.T) {
	for _, tt := range []struct {
		name        string
		err         error
		status      int
		nativeCalls int
	}{
		{name: "not managed", err: management.ErrNotFound, status: 204, nativeCalls: 1},
		{name: "disabled", err: management.ErrForbidden, status: 403},
		{name: "unavailable", err: errors.New("database unavailable"), status: 503},
	} {
		t.Run(tt.name, func(t *testing.T) {
			calls := 0
			router := legacyRouter(func(context.Context, string) (management.Version, error) { return management.Version{}, tt.err }, func(c *gin.Context) { calls++; c.Status(204) })
			response := httptest.NewRecorder()
			request := httptest.NewRequest("POST", legacySource().Path, strings.NewReader(`{"store":7}`))
			request.Header.Set("X-OpenAPI-Internal", "true")
			router.ServeHTTP(response, request)
			if response.Code != tt.status || calls != tt.nativeCalls {
				t.Fatalf("status=%d calls=%d", response.Code, calls)
			}
		})
	}
}

func TestAdapterInternalInvocationSkipsLegacyMapping(t *testing.T) {
	source := legacySource()
	legacyCalls, nativeCalls := 0, 0
	router := legacyRouter(func(context.Context, string) (management.Version, error) {
		legacyCalls++
		return management.Version{}, management.ErrForbidden
	},
		func(c *gin.Context) {
			nativeCalls++
			c.JSON(200, gin.H{"code": 0, "msg": "ok", "data": gin.H{"items": []any{gin.H{"id": 7, "name": "n"}}}})
		})
	adapter := openapiadapter.New(router, map[string]apidoc.Operation{source.ID: source})
	contract := legacyContract(t, func(c *openapi.Config) { c.RequestFields[0].Name = "storeId" })
	result, err := adapter.Invoke(context.Background(), httptest.NewRequest("POST", "/api/open/custom/v1/managed", strings.NewReader(`{"storeId":7}`)), contract)
	if err != nil || result.Status != 200 || legacyCalls != 0 || nativeCalls != 1 {
		t.Fatalf("internal invoke: %+v %v, legacy=%d native=%d", result, err, legacyCalls, nativeCalls)
	}
}

func TestLegacyRequestOnlyMappingPreservesNativeResponseBytes(t *testing.T) {
	contract := legacyContract(t, func(c *openapi.Config) { c.RequestFields[0].Name = "storeId" })
	want := `{"code":0, "msg":"ok", "data":{"items":[],"nativeOnly":"kept"}}`
	router := legacyRouter(func(context.Context, string) (management.Version, error) {
		return management.Version{Contract: contract}, nil
	},
		func(c *gin.Context) { c.Data(200, "application/json", []byte(want)) })
	response := httptest.NewRecorder()
	router.ServeHTTP(response, httptest.NewRequest("POST", legacySource().Path, strings.NewReader(`{"storeId":7}`)))
	if response.Code != 200 || response.Body.String() != want {
		t.Fatalf("response = %d %s", response.Code, response.Body.String())
	}
}

func TestLegacyMappingFailureReplacesNativeContentLength(t *testing.T) {
	contract := legacyContract(t, func(c *openapi.Config) { c.ResponseFields[0].Name = "records" })
	router := legacyRouter(func(context.Context, string) (management.Version, error) {
		return management.Version{Contract: contract}, nil
	},
		func(c *gin.Context) {
			c.Header("Content-Length", "10")
			c.Data(200, "application/json", []byte(`{"code":0,"msg":"ok","data":[]}`))
		})
	response := httptest.NewRecorder()
	router.ServeHTTP(response, httptest.NewRequest("POST", legacySource().Path, strings.NewReader(`{"store":7}`)))
	if response.Code != 503 {
		t.Fatalf("response = %d %s", response.Code, response.Body.String())
	}
	if response.Header().Get("Content-Length") == "10" {
		t.Fatal("mapping failure retained stale native content length")
	}
}
