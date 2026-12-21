package openapi_test

import (
	"encoding/json"
	"reflect"
	"strings"
	"testing"

	"gin-biz-web-api/internal/apidoc"
	"gin-biz-web-api/internal/openapi"
)

func sourceOperation() apidoc.Operation {
	return apidoc.Operation{
		ID: "orders", Method: "POST", Path: "/api/open/orders/query", Title: "订单查询", Description: "源说明",
		RequestFields: []apidoc.Field{
			{Name: "token", Type: "string", Location: "header", Required: true, Example: "real-secret-token"},
			{Name: "shopId", Type: "integer", Location: "body", Required: true, Description: "商店ID"},
			{Name: "filters", Type: "object[]", Location: "body", Children: []apidoc.Field{
				{Name: "sku", Type: "string", Required: true}, {Name: "unused", Type: "string"},
			}},
			{Name: "page", Type: "integer", Location: "query"},
		},
		ResponseFields: []apidoc.Field{
			{Name: "code", Type: "integer", Required: true}, {Name: "msg", Type: "string", Required: true},
			{Name: "data", Type: "object", Required: true, Children: []apidoc.Field{
				{Name: "items", Type: "Order[]", Required: true, Children: []apidoc.Field{
					{Name: "orderNo", Type: "string", Required: true, Description: "来源单号"},
					{Name: "amount", Type: "number", Required: true},
					{Name: "privateNote", Type: "string"},
				}},
				{Name: "total", Type: "integer", Required: true},
			}},
		},
		RequestExample:  json.RawMessage(`{"shopId":7,"filters":[{"sku":"S001","unused":"hidden"}],"page":1}`),
		ResponseExample: json.RawMessage(`{"code":0,"msg":"成功","data":{"items":[{"orderNo":"O001","amount":12.5,"privateNote":"private"}],"total":1}}`),
	}
}

func selectedConfig() openapi.Config {
	return openapi.Config{
		SourceID: "orders", Title: "定制订单", Description: "用于对账",
		RequestFields: []openapi.FieldConfig{
			{Source: "shopId", Name: "storeId", Enabled: true},
			{Source: "filters", Name: "conditions", Enabled: true, Children: []openapi.FieldConfig{
				{Source: "sku", Name: "productCode", Enabled: true},
			}},
		},
		ResponseFields: []openapi.FieldConfig{
			{Source: "items", Name: "orders", Enabled: true, Children: []openapi.FieldConfig{
				{Source: "orderNo", SemanticCode: "order_number", Description: "对账关联键", Enabled: true},
			}},
		},
	}
}

func compileSelected(t *testing.T) openapi.Contract {
	t.Helper()
	c, err := openapi.Compile(selectedConfig(), sourceOperation(), map[string]openapi.SemanticField{
		"order_number": {Code: "order_number", Name: "orderId", Description: "统一订单编号"},
	})
	if err != nil {
		t.Fatal(err)
	}
	return c
}

func TestCompileMapsActualRequestAndResponse(t *testing.T) {
	t.Parallel()
	c := compileSelected(t)
	request, err := c.MapRequest(map[string]any{"storeId": float64(7), "conditions": []any{map[string]any{"productCode": "S001"}}})
	if err != nil {
		t.Fatal(err)
	}
	wantRequest := map[string]any{"shopId": float64(7), "filters": []any{map[string]any{"sku": "S001"}}}
	if !reflect.DeepEqual(request, wantRequest) {
		t.Fatalf("request = %#v, want %#v", request, wantRequest)
	}
	response, err := c.MapResponse(map[string]any{
		"code": float64(0), "msg": "成功", "internal": "hidden",
		"data": map[string]any{"items": []any{map[string]any{"orderNo": "O001", "amount": 12.5, "privateNote": "private", "future": "hidden"}}, "total": 1},
	})
	if err != nil {
		t.Fatal(err)
	}
	wantResponse := map[string]any{"code": float64(0), "msg": "成功", "data": map[string]any{"orders": []any{map[string]any{"orderId": "O001"}}}}
	if !reflect.DeepEqual(response, wantResponse) {
		t.Fatalf("response = %#v, want %#v", response, wantResponse)
	}
}

func TestMapRequestRejectsUnknownAndMissingRequiredFields(t *testing.T) {
	t.Parallel()
	c := compileSelected(t)
	tests := []struct {
		name string
		body map[string]any
	}{
		{name: "unknown root", body: map[string]any{"storeId": 7, "shopId": 7}},
		{name: "hidden source", body: map[string]any{"storeId": 7, "page": 1}},
		{name: "unknown nested", body: map[string]any{"storeId": 7, "conditions": []any{map[string]any{"productCode": "S001", "unused": "x"}}}},
		{name: "missing required root", body: map[string]any{}},
		{name: "missing required nested", body: map[string]any{"storeId": 7, "conditions": []any{map[string]any{}}}},
		{name: "wrong composite shape", body: map[string]any{"storeId": 7, "conditions": "x"}},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			if _, err := c.MapRequest(tt.body); err == nil {
				t.Fatal("invalid request was accepted")
			}
		})
	}
}

func TestCompileRejectsInvalidConfiguration(t *testing.T) {
	t.Parallel()
	tests := []struct {
		name   string
		change func(*openapi.Config)
	}{
		{name: "unknown source", change: func(c *openapi.Config) { c.ResponseFields[0].Source = "secret" }},
		{name: "duplicate names", change: func(c *openapi.Config) { c.RequestFields[1].Name = "storeId" }},
		{name: "duplicate source", change: func(c *openapi.Config) { c.ResponseFields = append(c.ResponseFields, c.ResponseFields[0]) }},
		{name: "missing required", change: func(c *openapi.Config) { c.RequestFields = c.RequestFields[1:] }},
		{name: "hidden required", change: func(c *openapi.Config) { c.RequestFields[0].Enabled = false }},
		{name: "hidden nested required", change: func(c *openapi.Config) { c.RequestFields[1].Children[0].Enabled = false }},
		{name: "unknown semantic", change: func(c *openapi.Config) { c.RequestFields[0].SemanticCode = "missing" }},
		{name: "empty response", change: func(c *openapi.Config) { c.ResponseFields = nil }},
		{name: "empty nested response", change: func(c *openapi.Config) { c.ResponseFields[0].Children = nil }},
		{name: "expression name", change: func(c *openapi.Config) { c.ResponseFields[0].Name = "data.items" }},
		{name: "header selected", change: func(c *openapi.Config) {
			c.RequestFields = append(c.RequestFields, openapi.FieldConfig{Source: "token", Enabled: true})
		}},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			config := selectedConfig()
			config.ResponseFields[0].Children[0].SemanticCode = ""
			tt.change(&config)
			if _, err := openapi.Compile(config, sourceOperation(), nil); err == nil {
				t.Fatal("invalid config was accepted")
			}
		})
	}
}

func TestCompiledSchemaExamplesAndSemanticsFollowMapping(t *testing.T) {
	t.Parallel()
	c := compileSelected(t)
	if c.Operation.Path != "" || c.Operation.ID != "" {
		t.Fatal("compiled operation must await dynamic route assignment")
	}
	if c.Operation.Title != "定制订单" || c.Operation.Description != "用于对账" {
		t.Fatalf("operation metadata = %#v", c.Operation)
	}
	field := c.Operation.ResponseFields[2].Children[0].Children[0]
	if field.Name != "orderId" || !strings.Contains(field.Description, "统一订单编号") || !strings.Contains(field.Description, "对账关联键") {
		t.Fatalf("semantic field = %#v", field)
	}
	var request, response map[string]any
	if err := json.Unmarshal(c.Operation.RequestExample, &request); err != nil {
		t.Fatal(err)
	}
	if err := json.Unmarshal(c.Operation.ResponseExample, &response); err != nil {
		t.Fatal(err)
	}
	if !reflect.DeepEqual(request, map[string]any{"storeId": float64(7), "conditions": []any{map[string]any{"productCode": "S001"}}}) {
		t.Fatalf("request example = %#v", request)
	}
	if !reflect.DeepEqual(response, map[string]any{"code": float64(0), "msg": "成功", "data": map[string]any{"orders": []any{map[string]any{"orderId": "O001"}}}}) {
		t.Fatalf("response example = %#v", response)
	}
	encoded, err := json.Marshal(c)
	if err != nil {
		t.Fatal(err)
	}
	if strings.Contains(string(encoded), "real-secret-token") {
		t.Fatal("credential example leaked")
	}
}

func TestDefaultConfigIncludesAllDocumentedBusinessFields(t *testing.T) {
	t.Parallel()
	config := openapi.DefaultConfig(sourceOperation())
	if len(config.RequestFields) != 3 || len(config.ResponseFields) != 2 {
		t.Fatalf("default config = %#v", config)
	}
	if _, err := openapi.Compile(config, sourceOperation(), nil); err != nil {
		t.Fatal(err)
	}
}

func TestMappedScalarsCannotLeakUnexpectedObjects(t *testing.T) {
	t.Parallel()
	c := compileSelected(t)
	if _, err := c.MapRequest(map[string]any{"storeId": map[string]any{"hidden": "value"}}); err == nil {
		t.Fatal("object accepted for scalar request field")
	}
	if _, err := c.MapResponse(map[string]any{
		"code": 0, "msg": "成功", "data": map[string]any{
			"items": []any{map[string]any{"orderNo": map[string]any{"secret": "hidden"}}},
		},
	}); err == nil {
		t.Fatal("unexpected object leaked through scalar response field")
	}
}

func TestContractRetainsMappingAfterJSONRoundTrip(t *testing.T) {
	t.Parallel()
	c := compileSelected(t)
	encoded, err := json.Marshal(c)
	if err != nil {
		t.Fatal(err)
	}
	var restored openapi.Contract
	if err := json.Unmarshal(encoded, &restored); err != nil {
		t.Fatal(err)
	}
	request, err := restored.MapRequest(map[string]any{"storeId": 7})
	if err != nil {
		t.Fatal(err)
	}
	if !reflect.DeepEqual(request, map[string]any{"shopId": 7}) {
		t.Fatalf("request = %#v", request)
	}
}

func TestFieldEditorMetadataAlwaysComesFromSourceSchema(t *testing.T) {
	t.Parallel()
	config := selectedConfig()
	config.ResponseFields[0].Children[0].SemanticCode = ""
	raw, err := json.Marshal(config)
	if err != nil {
		t.Fatal(err)
	}
	var tree map[string]any
	if err := json.Unmarshal(raw, &tree); err != nil {
		t.Fatal(err)
	}
	requests := tree["requestFields"].([]any)
	requests[0].(map[string]any)["required"] = false
	requests[0].(map[string]any)["sourceDescription"] = "伪造说明"
	requests[1].(map[string]any)["type"] = "string"
	raw, err = json.Marshal(tree)
	if err != nil {
		t.Fatal(err)
	}
	if err := json.Unmarshal(raw, &config); err != nil {
		t.Fatal(err)
	}
	contract, err := openapi.Compile(config, sourceOperation(), nil)
	if err != nil {
		t.Fatal(err)
	}
	raw, err = json.Marshal(contract.Config)
	if err != nil {
		t.Fatal(err)
	}
	if err := json.Unmarshal(raw, &tree); err != nil {
		t.Fatal(err)
	}
	requests = tree["requestFields"].([]any)
	if requests[0].(map[string]any)["required"] != true || requests[1].(map[string]any)["type"] != "object[]" || requests[0].(map[string]any)["sourceDescription"] != "商店ID" {
		t.Fatalf("metadata = %#v", requests)
	}
}
