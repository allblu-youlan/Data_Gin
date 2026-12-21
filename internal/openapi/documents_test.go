package openapi_test

import (
	"archive/zip"
	"bytes"
	"encoding/json"
	"encoding/xml"
	"io"
	"reflect"
	"strings"
	"testing"

	"gin-biz-web-api/internal/apidoc"
	"gin-biz-web-api/internal/openapi"
)

func TestBuildDocumentsProducesMatchingOpenAPIAndWord(t *testing.T) {
	t.Parallel()
	c := compileSelected(t)
	c.Operation.ID = "custom-order-query"
	c.Operation.Path = "/api/open/configured/order-query"
	c.Operation.Title = `订单 <对账> & "导出"`
	word, api, err := openapi.BuildDocuments(c.Operation)
	if err != nil {
		t.Fatal(err)
	}
	var spec map[string]any
	if err := json.Unmarshal(api, &spec); err != nil {
		t.Fatal(err)
	}
	if spec["openapi"] != "3.0.3" {
		t.Fatalf("version = %v", spec["openapi"])
	}
	paths := spec["paths"].(map[string]any)
	if len(paths) != 1 || paths[c.Operation.Path] == nil {
		t.Fatalf("paths = %#v", paths)
	}
	post := paths[c.Operation.Path].(map[string]any)["post"].(map[string]any)
	if post["operationId"] != "custom-order-query" {
		t.Fatalf("operation = %#v", post)
	}
	body := post["requestBody"].(map[string]any)["content"].(map[string]any)["application/json"].(map[string]any)
	properties := body["schema"].(map[string]any)["properties"].(map[string]any)
	if len(properties) != 2 || properties["storeId"] == nil || properties["conditions"] == nil {
		t.Fatalf("request schema = %#v", properties)
	}
	responses := post["responses"].(map[string]any)["200"].(map[string]any)["content"].(map[string]any)["application/json"].(map[string]any)
	responseSchema := responses["schema"].(map[string]any)["properties"].(map[string]any)
	dataProperties := responseSchema["data"].(map[string]any)["properties"].(map[string]any)
	orders := dataProperties["orders"].(map[string]any)["items"].(map[string]any)["properties"].(map[string]any)
	if len(orders) != 1 || orders["orderId"] == nil {
		t.Fatalf("response schema = %#v", orders)
	}
	reader, err := zip.NewReader(bytes.NewReader(word), int64(len(word)))
	if err != nil {
		t.Fatal(err)
	}
	parts := map[string]string{}
	for _, file := range reader.File {
		r, err := file.Open()
		if err != nil {
			t.Fatal(err)
		}
		content, err := io.ReadAll(r)
		r.Close()
		if err != nil {
			t.Fatal(err)
		}
		decoder := xml.NewDecoder(bytes.NewReader(content))
		for {
			_, err = decoder.Token()
			if err != nil {
				break
			}
		}
		if err != io.EOF {
			t.Fatalf("invalid XML in %s: %v", file.Name, err)
		}
		parts[file.Name] = string(content)
	}
	for _, required := range []string{"[Content_Types].xml", "_rels/.rels", "word/document.xml", "word/styles.xml", "word/_rels/document.xml.rels"} {
		if parts[required] == "" {
			t.Errorf("missing Word package part %s", required)
		}
	}
	var text strings.Builder
	decoder := xml.NewDecoder(strings.NewReader(parts["word/document.xml"]))
	for {
		token, err := decoder.Token()
		if err == io.EOF {
			break
		}
		if err != nil {
			t.Fatal(err)
		}
		if chars, ok := token.(xml.CharData); ok {
			text.Write(chars)
		}
	}
	for _, required := range []string{c.Operation.Title, "用于对账", "请求字段", "响应字段", "storeId", "orders[].orderId", "统一订单编号", "curl", c.Operation.Path, "OPEN_API_TOKEN"} {
		if !strings.Contains(text.String(), required) {
			t.Errorf("Word missing %q", required)
		}
	}
	for _, secret := range []string{"real-secret-token", "privateNote", "/api/open/orders/query"} {
		if strings.Contains(text.String(), secret) || bytes.Contains(api, []byte(secret)) {
			t.Errorf("documents leaked %q", secret)
		}
	}
}

func TestOpenAPISeparatesQueryFromBodyAndUsesTypeUnions(t *testing.T) {
	t.Parallel()
	operation := apidoc.Operation{
		ID: "query", Method: "POST", Path: "/api/open/configured/query", Title: "查询",
		RequestFields: []apidoc.Field{
			{Name: "token", Type: "string", Location: "header", Required: true, Example: "real-secret-token"},
			{Name: "cursor", Type: "string", Location: "query"},
			{Name: "ids", Type: "array<string / integer>", Location: "body", Required: true},
		},
		ResponseFields:  []apidoc.Field{{Name: "data", Type: "object", Children: []apidoc.Field{{Name: "count", Type: "integer / null", Nullable: true}}}},
		RequestExample:  json.RawMessage(`{"cursor":"next","ids":["01",2],"token":"real-secret-token"}`),
		ResponseExample: json.RawMessage(`{"data":{"count":null}}`),
	}
	_, data, err := openapi.BuildDocuments(operation)
	if err != nil {
		t.Fatal(err)
	}
	if bytes.Contains(data, []byte("real-secret-token")) {
		t.Fatal("credential leaked")
	}
	var spec map[string]any
	if err := json.Unmarshal(data, &spec); err != nil {
		t.Fatal(err)
	}
	post := spec["paths"].(map[string]any)[operation.Path].(map[string]any)["post"].(map[string]any)
	parameters := post["parameters"].([]any)
	if len(parameters) != 1 || parameters[0].(map[string]any)["name"] != "cursor" {
		t.Fatalf("query params = %#v", parameters)
	}
	body := post["requestBody"].(map[string]any)["content"].(map[string]any)["application/json"].(map[string]any)
	properties := body["schema"].(map[string]any)["properties"].(map[string]any)
	if len(properties) != 1 || properties["ids"] == nil {
		t.Fatalf("body schema = %#v", properties)
	}
	items := properties["ids"].(map[string]any)["items"].(map[string]any)
	if len(items["oneOf"].([]any)) != 2 {
		t.Fatalf("union schema = %#v", items)
	}
	if len(body["example"].(map[string]any)) != 1 {
		t.Fatalf("body example = %#v", body["example"])
	}
}

func TestBuildDocumentsRequiresPublishedIdentity(t *testing.T) {
	t.Parallel()
	c := compileSelected(t)
	if _, _, err := openapi.BuildDocuments(c.Operation); err == nil {
		t.Fatal("unassigned route identity accepted")
	}
}

func TestDocumentationKeepsOptionalParametersOutOfWorkingExamples(t *testing.T) {
	t.Parallel()
	source := sourceOperation()
	source.RequestExample = json.RawMessage(`{"shopId":7}`)
	contract, err := openapi.Compile(openapi.DefaultConfig(source), source, nil)
	if err != nil {
		t.Fatal(err)
	}
	var example map[string]any
	if err := json.Unmarshal(contract.Operation.RequestExample, &example); err != nil {
		t.Fatal(err)
	}
	if !reflect.DeepEqual(example, map[string]any{"shopId": float64(7)}) {
		t.Fatalf("optional fake filters injected: %#v", example)
	}
	contract.Operation.ID, contract.Operation.Path = "optional", "/api/open/custom/v1/optional"
	_, api, err := openapi.BuildDocuments(contract.Operation)
	if err != nil {
		t.Fatal(err)
	}
	var spec map[string]any
	if err := json.Unmarshal(api, &spec); err != nil {
		t.Fatal(err)
	}
	post := spec["paths"].(map[string]any)[contract.Operation.Path].(map[string]any)["post"].(map[string]any)
	body := post["requestBody"].(map[string]any)["content"].(map[string]any)["application/json"].(map[string]any)
	if !reflect.DeepEqual(body["example"], map[string]any{"shopId": float64(7)}) {
		t.Fatalf("optional fields injected into OpenAPI example: %#v", body["example"])
	}
}

func TestEmptyPOSTExampleStillSendsJSONBody(t *testing.T) {
	t.Parallel()
	operation := apidoc.Operation{ID: "empty", Method: "POST", Path: "/api/open/custom/v1/empty", Title: "空参数查询",
		RequestExample: json.RawMessage(`{}`), ResponseExample: json.RawMessage(`{}`)}
	_, data, err := openapi.BuildDocuments(operation)
	if err != nil {
		t.Fatal(err)
	}
	var spec map[string]any
	if err := json.Unmarshal(data, &spec); err != nil {
		t.Fatal(err)
	}
	post := spec["paths"].(map[string]any)[operation.Path].(map[string]any)["post"].(map[string]any)
	if !strings.Contains(post["x-curl-example"].(string), "--data-raw '{}'") {
		t.Fatalf("curl = %s", post["x-curl-example"])
	}
}

func TestDocumentsIdentifyPublishedRelease(t *testing.T) {
	t.Parallel()
	operation := compileSelected(t).Operation
	operation.ID, operation.Path = "release-test", "/api/open/custom/v1/release-test"
	raw, err := json.Marshal(operation)
	if err != nil {
		t.Fatal(err)
	}
	var fields map[string]any
	if err := json.Unmarshal(raw, &fields); err != nil {
		t.Fatal(err)
	}
	fields["releaseVersion"] = 7
	raw, err = json.Marshal(fields)
	if err != nil {
		t.Fatal(err)
	}
	if err := json.Unmarshal(raw, &operation); err != nil {
		t.Fatal(err)
	}
	word, api, err := openapi.BuildDocuments(operation)
	if err != nil {
		t.Fatal(err)
	}
	var spec map[string]any
	if err := json.Unmarshal(api, &spec); err != nil {
		t.Fatal(err)
	}
	if spec["info"].(map[string]any)["version"] != "7" || spec["x-api-release"] != float64(7) {
		t.Fatalf("release metadata = %#v", spec["info"])
	}
	archive, err := zip.NewReader(bytes.NewReader(word), int64(len(word)))
	if err != nil {
		t.Fatal(err)
	}
	for _, file := range archive.File {
		if file.Name == "word/document.xml" {
			r, err := file.Open()
			if err != nil {
				t.Fatal(err)
			}
			xmlBytes, err := io.ReadAll(r)
			r.Close()
			if err != nil {
				t.Fatal(err)
			}
			if !bytes.Contains(xmlBytes, []byte("发布版本")) {
				t.Fatal("Word has no release metadata")
			}
		}
	}
}
