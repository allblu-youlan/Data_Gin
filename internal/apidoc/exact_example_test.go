package apidoc

import (
	"encoding/json"
	"testing"
)

func TestExactExampleTextPreservesDisplayedNumbers(t *testing.T) {
	for _, source := range []string{"9007199254740993", "12.340000000000000001", "1.00", "1e-250", "-0"} {
		raw := json.RawMessage(`{"items":[{"value":` + source + `}]}`)
		want := "{\n  \"items\": [\n    {\n      \"value\": " + source + "\n    }\n  ]\n}"
		if got := exactExampleText(raw); got != want {
			t.Errorf("%s: got %q, want %q", source, got, want)
		}
	}
	if got := exactExampleText(json.RawMessage(`{"id":"00123","amount":"12.30","counts":[9007199254740991,-1]}`)); got != "" {
		t.Errorf("unnecessary source text for exact examples: %s", got)
	}
}
