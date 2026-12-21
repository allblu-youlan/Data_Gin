package openapi_test

import (
	"encoding/json"
	"os"
	"testing"

	"gin-biz-web-api/internal/apidoc"
	"gin-biz-web-api/internal/openapi"
)

func TestAllReviewedSourcesSupportDefaultMappingAndDocuments(t *testing.T) {
	t.Parallel()
	raw, err := os.ReadFile("../apidoc/catalog.json")
	if err != nil {
		t.Fatal(err)
	}
	var catalog struct {
		Operations []apidoc.Operation `json:"operations"`
	}
	if err := json.Unmarshal(raw, &catalog); err != nil {
		t.Fatal(err)
	}
	if len(catalog.Operations) == 0 {
		t.Fatal("source catalog is empty")
	}
	for _, source := range catalog.Operations {
		t.Run(source.ID, func(t *testing.T) {
			contract, err := openapi.Compile(openapi.DefaultConfig(source), source, nil)
			if err != nil {
				t.Fatal(err)
			}
			var request, response map[string]any
			if err := json.Unmarshal(contract.Operation.RequestExample, &request); err != nil {
				t.Fatal(err)
			}
			if err := json.Unmarshal(source.ResponseExample, &response); err != nil {
				t.Fatal(err)
			}
			if _, err := contract.MapRequest(request); err != nil {
				t.Fatalf("request example: %v", err)
			}
			if _, err := contract.MapResponse(response); err != nil {
				t.Fatalf("response example: %v", err)
			}
			contract.Operation.ID = "custom-" + source.ID
			contract.Operation.Path = "/api/open/custom/v1/" + source.ID
			if _, _, err := openapi.BuildDocuments(contract.Operation); err != nil {
				t.Fatal(err)
			}
		})
	}
}
