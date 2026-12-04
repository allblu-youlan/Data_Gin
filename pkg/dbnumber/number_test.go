package dbnumber

import (
	"encoding/json"
	"testing"
)

func TestParse(t *testing.T) {
	for raw, want := range map[string]string{
		"90071992547409931234567890123456789012": "90071992547409931234567890123456789012",
		"-.0012300":                              "-0.0012300", "+007.20": "7.20", "1.": "1", "1.25E-30": "1.25E-30",
		"": "", ".": "", "--1": "", "NaN": "", "null": "", "1 2": "", "invalid": "",
	} {
		t.Run(raw, func(t *testing.T) {
			n, err := Parse(raw)
			if want == "" {
				if err == nil {
					t.Fatalf("unexpected number %s", n)
				}
				return
			}
			if err != nil {
				t.Fatal(err)
			}
			b, err := json.Marshal(n)
			if err != nil || string(b) != want {
				t.Fatalf("encoded %s, want %s, err %v", b, want, err)
			}
		})
	}
}
