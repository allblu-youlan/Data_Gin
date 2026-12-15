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

func TestParameterOffsetRoundTripAndResolution(t *testing.T) {
	for _, tc := range []struct {
		name, value, offset, want string
		valid                     bool
	}{
		{"legacy text", "0046", "", "0046", true},
		{"zero text", "normal", "0", "normal", true},
		{"previous", "+046", "-1", "45", true},
		{"earlier this year", "2", "-4", "-2", true},
		{"forward", "-2", "4", "2", true},
		{"largest shift", "0", "10000", "10000", true},
		{"smallest shift", "0", "-10000", "-10000", true},
		{"fractional value", "46.5", "-1", "", false},
		{"nonnumeric", "normal", "1", "", false},
		{"shift too large", "1", "10001", "", false},
		{"shift too small", "1", "-10001", "", false},
		{"overflow", "9223372036854775807", "1", "", false},
		{"underflow", "-9223372036854775808", "-1", "", false},
		{"value out of range", "9223372036854775808", "-1", "", false},
		{"fractional shift", "46", "0.5", "", false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			j := strings.Replace(parameterFixture, `"value":"46"`, `"value":"`+tc.value+`"`, 1)
			if tc.offset != "" {
				j = strings.Replace(j, `"parameterId":"week"`, `"parameterId":"week","parameterOffset":`+tc.offset, 1)
			}
			var layout Layout
			err := json.Unmarshal([]byte(j), &layout)
			if err == nil {
				err = layout.Validate()
			}
			if (err == nil) != tc.valid {
				t.Fatalf("valid=%t, err=%v", tc.valid, err)
			}
			if err != nil {
				return
			}
			stored, err := json.Marshal(layout)
			if err != nil {
				t.Fatal(err)
			}
			hasShift := tc.offset != "" && tc.offset != "0"
			if strings.Contains(string(stored), `"parameterOffset"`) != hasShift {
				t.Fatalf("saved offset on wrong layout: %s", stored)
			}
			var reopened Layout
			if err = json.Unmarshal(stored, &reopened); err != nil {
				t.Fatal(err)
			}
			b, err := reopened.Bindings()
			if err != nil {
				t.Fatal(err)
			}
			_, cell, err := b.ForCell(reopened.Metrics[1], reopened.Sections[0].Cells[0][1])
			if err != nil {
				t.Fatal(err)
			}
			if got := cell.Filters[0]; got != (Filter{Field: "WEEK_NO", Op: "LTE", Value: tc.want}) {
				t.Fatalf("resolved filter = %+v", got)
			}
		})
	}
}

func TestOffsetRejectsLiteralAndWrongSource(t *testing.T) {
	for _, replacement := range []string{
		`"parameterOffset":-1,"value":"46"`,
		`"parameterId":"year","parameterOffset":-1,"value":""`,
	} {
		var layout Layout
		j := strings.Replace(parameterFixture, `"parameterId":"week","value":""`, replacement, 1)
		if err := json.Unmarshal([]byte(j), &layout); err != nil {
			t.Fatal(err)
		}
		if err := layout.Validate(); err == nil {
			t.Errorf("accepted filter %s", replacement)
		}
	}
}
