package openapi_test

import (
	"archive/zip"
	"bytes"
	"encoding/json"
	"io"
	"strings"
	"testing"

	"gin-biz-web-api/internal/apidoc"
	"gin-biz-web-api/internal/openapi"
)

func TestMappedExamplesRetainExactNumbersAndReplaceSourceText(t *testing.T) {
	t.Parallel()
	source := apidoc.Operation{
		ID: "exact-values", Method: "POST", Path: "/api/open/exact-values", Title: "精确金额",
		RequestFields: []apidoc.Field{
			{Name: "sequence", Type: "integer", Required: true, Location: "body"},
			{Name: "amount", Type: "number", Required: true, Location: "body"},
		},
		ResponseFields: []apidoc.Field{
			{Name: "code", Type: "integer", Required: true}, {Name: "msg", Type: "string", Required: true},
			{Name: "data", Type: "object", Required: true, Children: []apidoc.Field{
				{Name: "ID", Type: "number", Required: true}, {Name: "amount", Type: "number", Required: true},
				{Name: "privateNote", Type: "string"},
			}},
		},
		RequestExample:      json.RawMessage(`{"sequence":900719925474099312,"amount":12.340000000000000001}`),
		ResponseExample:     json.RawMessage(`{"code":0,"msg":"ok","data":{"ID":900000000000000001,"amount":1.00,"privateNote":"hidden value"}}`),
		RequestExampleText:  `{"sourceOnly":"stale request"}`,
		ResponseExampleText: `{"privateNote":"hidden value"}`,
	}
	config := openapi.DefaultConfig(source)
	config.RequestFields[0].Name = "recordId"
	config.ResponseFields[0].Name = "id"
	config.ResponseFields = config.ResponseFields[:2]
	contract, err := openapi.Compile(config, source, nil)
	if err != nil {
		t.Fatal(err)
	}
	for _, literal := range []string{"900719925474099312", "12.340000000000000001"} {
		if !bytes.Contains(contract.Operation.RequestExample, []byte(literal)) {
			t.Errorf("request example lost %s: %s", literal, contract.Operation.RequestExample)
		}
	}
	for _, literal := range []string{"900000000000000001", "1.00"} {
		if !bytes.Contains(contract.Operation.ResponseExample, []byte(literal)) {
			t.Errorf("response example lost %s: %s", literal, contract.Operation.ResponseExample)
		}
	}
	if strings.Contains(contract.Operation.RequestExampleText, "sourceOnly") || strings.Contains(contract.Operation.ResponseExampleText, "privateNote") {
		t.Fatal("mapped operation retained source-only example text")
	}
	for _, pair := range []struct {
		raw  json.RawMessage
		text string
	}{
		{raw: contract.Operation.RequestExample, text: contract.Operation.RequestExampleText},
		{raw: contract.Operation.ResponseExample, text: contract.Operation.ResponseExampleText},
	} {
		var compact bytes.Buffer
		if err := json.Compact(&compact, []byte(pair.text)); err != nil {
			t.Fatal(err)
		}
		if !bytes.Equal(compact.Bytes(), pair.raw) {
			t.Fatalf("example text diverged: %s vs %s", pair.text, pair.raw)
		}
	}
	contract.Operation.ID, contract.Operation.Path = "custom-exact-values", "/api/open/custom/v1/exact-values"
	word, api, err := openapi.BuildDocuments(contract.Operation)
	if err != nil {
		t.Fatal(err)
	}
	if len(word) == 0 {
		t.Fatal("Word document missing")
	}
	archive, err := zip.NewReader(bytes.NewReader(word), int64(len(word)))
	if err != nil {
		t.Fatal(err)
	}
	var wordXML []byte
	for _, part := range archive.File {
		if part.Name == "word/document.xml" {
			reader, err := part.Open()
			if err != nil {
				t.Fatal(err)
			}
			wordXML, err = io.ReadAll(reader)
			reader.Close()
			if err != nil {
				t.Fatal(err)
			}
		}
	}
	for _, literal := range []string{"900719925474099312", "900000000000000001", "12.340000000000000001", "1.00"} {
		if !bytes.Contains(api, []byte(literal)) {
			t.Errorf("OpenAPI lost %s", literal)
		}
		if !bytes.Contains(wordXML, []byte(literal)) {
			t.Errorf("Word lost %s", literal)
		}
	}
}

func TestPipeSeparatedUnionSupportsNumericAndStringResponses(t *testing.T) {
	t.Parallel()
	source := sourceOperation()
	source.ResponseFields[2].Children[0].Children[0].Type = "number | string"
	config := selectedConfig()
	config.ResponseFields[0].Children[0].SemanticCode = ""
	contract, err := openapi.Compile(config, source, nil)
	if err != nil {
		t.Fatal(err)
	}
	for _, value := range []any{json.Number("900000000000000001"), "000123"} {
		_, err := contract.MapResponse(map[string]any{"code": 0, "msg": "ok", "data": map[string]any{"items": []any{map[string]any{"orderNo": value}}}})
		if err != nil {
			t.Errorf("union rejected %T: %v", value, err)
		}
	}
	contract.Operation.ID, contract.Operation.Path = "custom-union", "/api/open/custom/v1/union"
	_, api, err := openapi.BuildDocuments(contract.Operation)
	if err != nil {
		t.Fatal(err)
	}
	var spec map[string]any
	if err := json.Unmarshal(api, &spec); err != nil {
		t.Fatal(err)
	}
	post := spec["paths"].(map[string]any)[contract.Operation.Path].(map[string]any)["post"].(map[string]any)
	response := post["responses"].(map[string]any)["200"].(map[string]any)["content"].(map[string]any)["application/json"].(map[string]any)
	properties := response["schema"].(map[string]any)["properties"].(map[string]any)["data"].(map[string]any)["properties"].(map[string]any)
	field := properties["orders"].(map[string]any)["items"].(map[string]any)["properties"].(map[string]any)["orderNo"].(map[string]any)
	variants, ok := field["oneOf"].([]any)
	if !ok || len(variants) != 2 {
		t.Fatalf("union schema = %#v", field)
	}
}
