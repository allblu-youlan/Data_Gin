package openapimanagement_test

import (
	"context"
	"errors"
	"testing"

	"gin-biz-web-api/internal/apidoc"
	"gin-biz-web-api/internal/openapi"
	"gin-biz-web-api/internal/openapimanagement"
)

func testSource() apidoc.Operation {
	return apidoc.Operation{
		ID: "orders", Title: "订单查询", Method: "POST", Path: "/api/open/source/orders",
		RequestFields: []apidoc.Field{{Name: "shopId", Type: "integer", Required: true, Location: "body"}},
		ResponseFields: []apidoc.Field{
			{Name: "code", Type: "integer", Required: true}, {Name: "msg", Type: "string", Required: true},
			{Name: "data", Type: "object", Required: true, Children: []apidoc.Field{
				{Name: "orderNo", Type: "string", Required: true}, {Name: "amount", Type: "number", Required: true},
			}},
		},
	}
}

func testConfig() openapi.Config { return openapi.DefaultConfig(testSource()) }

func TestCreateValidatesCodeTitleAndSourceBeforeDatabase(t *testing.T) {
	t.Parallel()
	service := openapimanagement.NewService(nil, map[string]apidoc.Operation{"orders": testSource()})
	tests := []struct {
		name, code string
		change     func(*openapi.Config)
	}{
		{name: "invalid code", code: "../../x", change: func(*openapi.Config) {}},
		{name: "empty title", code: "orders", change: func(c *openapi.Config) { c.Title = " " }},
		{name: "unknown source", code: "orders", change: func(c *openapi.Config) { c.SourceID = "private" }},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			config := testConfig()
			tt.change(&config)
			if _, err := service.Create(context.Background(), 1, tt.code, config); !errors.Is(err, openapimanagement.ErrInvalid) {
				t.Fatalf("error = %v, want ErrInvalid", err)
			}
		})
	}
}

func TestMissingDatabaseReturnsErrorsForReadMethods(t *testing.T) {
	t.Parallel()
	service := openapimanagement.NewService(nil, nil)
	ctx := context.Background()
	tests := []struct {
		name   string
		invoke func() error
	}{
		{name: "list", invoke: func() error { _, err := service.List(ctx); return err }},
		{name: "get", invoke: func() error { _, err := service.Get(ctx, 1); return err }},
		{name: "semantics", invoke: func() error { _, err := service.Semantics(ctx); return err }},
		{name: "grants", invoke: func() error { _, err := service.Grants(ctx, 1); return err }},
		{name: "versions", invoke: func() error { _, err := service.Versions(ctx, 1); return err }},
		{name: "resolve", invoke: func() error { _, err := service.Resolve(ctx, "orders", 1); return err }},
		{name: "operations", invoke: func() error { _, err := service.CurrentOperations(ctx); return err }},
		{name: "document", invoke: func() error { _, _, err := service.Document(ctx, "orders", 0, "docx"); return err }},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			if err := tt.invoke(); err == nil {
				t.Fatal("missing database accepted")
			}
		})
	}
}

func TestSemanticCodeAcceptsBusinessDomain(t *testing.T) {
	t.Parallel()
	service := openapimanagement.NewService(nil, nil)
	_, err := service.SaveSemantic(context.Background(), 1, "retail.store.code", "storeCode", "统一店仓编码", 0)
	if errors.Is(err, openapimanagement.ErrInvalid) {
		t.Fatalf("business domain code rejected: %v", err)
	}
	if err == nil {
		t.Fatal("missing database should return an error")
	}
}
