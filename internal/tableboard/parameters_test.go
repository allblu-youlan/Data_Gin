package tableboard

import (
	"encoding/json"
	"strings"
	"testing"
)

const parameterFixture = `{
 "sources":[],"foreground":"#000000","background":"#ffffff",
 "metrics":[{"id":"anchor","name":"来源","datasourceId":1,"owner":"OPS","tableName":"SALES","aggregate":"COUNT","timeField":"CREATED"},
 {"id":"amount","name":"金额","datasourceId":1,"owner":"OPS","tableName":"SALES","aggregate":"SUM","valueField":"NET","timeField":"CREATED",
 "filters":[{"field":"YEAR_NO","op":"EQ","value":"","parameterId":"year"}],"dimensions":["WEEK_NO"]}],
 "parameters":[{"id":"year","label":"报告年","value":"2026","metricId":"anchor","field":"YEAR_NO"},
 {"id":"week","label":"报告周","value":"46","metricId":"anchor","field":"WEEK_NO"}],
 "sections":[{"id":"summary","title":"数据","cells":[[{"kind":"text","text":"{{year}} 年 {{week}} 周"},
 {"kind":"formula","metricId":"amount","period":"FILTER_ONLY","filters":[{"field":"WEEK_NO","op":"LTE","parameterId":"week","value":""}]}]]}]}`

func TestParameterLayoutPersistenceAndValidation(t *testing.T) {
	var layout Layout
	if err := json.Unmarshal([]byte(parameterFixture), &layout); err != nil {
		t.Fatal(err)
	}
	if err := layout.Validate(); err != nil {
		t.Fatal(err)
	}
	saved, err := json.Marshal(layout)
	if err != nil || !strings.Contains(string(saved), `"parameterId":"week"`) || !strings.Contains(string(saved), `"{{year}} 年 {{week}} 周"`) {
		t.Fatal(string(saved), err)
	}
	for _, tc := range []struct{ name, before, after string }{
		{"duplicate id", `"id":"week","label"`, `"id":"year","label"`},
		{"missing source", `"metricId":"anchor"`, `"metricId":"lost"`},
		{"wrong physical table", `"name":"来源","datasourceId":1`, `"name":"来源","datasourceId":2`},
		{"wrong field", `"parameterId":"week","value"`, `"parameterId":"year","value"`},
		{"missing parameter", `"parameterId":"year"`, `"parameterId":"missing"`},
		{"both values", `"value":"","parameterId":"year"`, `"value":"2025","parameterId":"year"`},
		{"unknown text token", "{{year}}", "{{missing}}"},
		{"effective table changed", `"period":"FILTER_ONLY"`, `"period":"FILTER_ONLY","overrides":{"tableName":"OTHER"}`},
	} {
		t.Run(tc.name, func(t *testing.T) {
			var bad Layout
			if err := json.Unmarshal([]byte(strings.Replace(parameterFixture, tc.before, tc.after, 1)), &bad); err != nil {
				t.Fatal(err)
			}
			if err := bad.Validate(); err == nil {
				t.Fatal("invalid parameter layout accepted")
			}
		})
	}
}
