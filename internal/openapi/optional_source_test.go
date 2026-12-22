package openapi_test

import (
	"bytes"
	"encoding/json"
	"testing"

	"gin-biz-web-api/internal/apidoc"
	"gin-biz-web-api/internal/openapi"
)

func TestTmallOptionalSourceFieldsAreAvailableButHiddenUntilPublished(t *testing.T) {
	doc, err := apidoc.Build(map[string]bool{"POST /api/open/tmall/orders/realtime/query": true})
	if err != nil {
		t.Fatal(err)
	}
	public := doc.Groups[0].Children[0].Operations[0]
	before, _ := json.Marshal(public)
	source := apidoc.ConfigurableSource(public)
	config := openapi.DefaultConfig(source)
	fields := config.ResponseFields[0].Children
	if len(fields) != 36 {
		t.Fatalf("expected all 36 configurable fields, got %d", len(fields))
	}
	hidden := 0
	for i := range fields {
		if !fields[i].Enabled {
			hidden++
		}
		if fields[i].Source == "ID" {
			fields[i].Enabled = true
			fields[i].Name = "rowId"
		}
	}
	if hidden != 9 {
		t.Fatalf("hidden fields = %d", hidden)
	}
	contract, err := openapi.Compile(config, source, nil)
	if err != nil {
		t.Fatal(err)
	}
	if len(contract.Operation.ResponseFields[2].Children[0].Children) != 28 {
		t.Fatal("published optional field missing")
	}
	var input map[string]any
	decoder := json.NewDecoder(bytes.NewReader(source.ResponseExample))
	decoder.UseNumber()
	if err := decoder.Decode(&input); err != nil {
		t.Fatal(err)
	}
	output, err := contract.MapResponse(input)
	if err != nil {
		t.Fatal(err)
	}
	rows := output["data"].(map[string]any)["items"].([]any)
	row := rows[0].(map[string]any)
	if _, exists := row["rowId"]; !exists {
		t.Fatal("enabled source field was not returned under its configured name")
	}
	if _, exists := row["CREATED_ADS"]; exists {
		t.Fatal("default hidden field leaked")
	}
	after, _ := json.Marshal(public)
	if string(before) != string(after) {
		t.Fatal("configurable source mutated the public catalog")
	}
}
