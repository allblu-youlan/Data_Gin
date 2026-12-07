package tableboard

import (
	"encoding/json"
	"fmt"
	"slices"
	"strings"
	"testing"
)

func TestBoardInterleavedNamedRowGroupsRoundTrip(t *testing.T) {
	const groups = `[{"first":1,"last":5,"name":"销售渠道","rows":[5,1,3]},
		{"first":2,"last":4,"name":"成本","rows":[2,4]}]`
	layout := sampleLayout()
	section := &layout.Sections[0]
	section.Cells = make([][]Cell, 5)
	for i := range section.Cells {
		section.Cells[i] = []Cell{{Kind: "text"}}
	}
	if err := json.Unmarshal([]byte(groups), &section.RowGroups); err != nil {
		t.Fatal(err)
	}
	if err := layout.Validate(); err != nil {
		t.Fatal(err)
	}
	data, err := json.Marshal(layout)
	if err != nil {
		t.Fatal(err)
	}
	var decoded struct {
		Sections []struct {
			RowGroups []struct {
				Name string
				Rows []int
			}
		}
	}
	if err := json.Unmarshal(data, &decoded); err != nil {
		t.Fatal(err)
	}
	got := decoded.Sections[0].RowGroups
	if len(got) != 2 || got[0].Name != "销售渠道" || !slices.Equal(got[0].Rows, []int{5, 1, 3}) ||
		got[1].Name != "成本" || !slices.Equal(got[1].Rows, []int{2, 4}) {
		t.Fatalf("row group metadata changed: %s", data)
	}
}

func TestBoardRowGroupMembersAndNames(t *testing.T) {
	for _, tc := range []struct {
		name, groups string
		valid        bool
	}{
		{"legacy", `[{"first":1,"last":3}]`, true},
		{"untitled", `[{"first":1,"last":3,"name":"","rows":[1,3]}]`, true},
		{"mixed groups", `[{"first":1,"last":3,"rows":[3,1]},{"first":2,"last":2}]`, true},
		{"100 Unicode characters", fmt.Sprintf(`[{"first":1,"last":1,"name":"%s"}]`, strings.Repeat("行", 100)), true},
		{"overlap", `[{"first":1,"last":3,"rows":[1,3]},{"first":3,"last":3}]`, false},
		{"duplicate member", `[{"first":1,"last":3,"rows":[1,3,1]}]`, false},
		{"empty set", `[{"first":1,"last":1,"rows":[]}]`, false},
		{"null set", `[{"first":1,"last":1,"rows":null}]`, true},
		{"zero", `[{"first":1,"last":3,"rows":[0,1,3]}]`, false},
		{"outside grid", `[{"first":1,"last":3,"rows":[1,3,4]}]`, false},
		{"fractional member", `[{"first":1,"last":3,"rows":[1,2.5,3]}]`, false},
		{"wrong start", `[{"first":1,"last":3,"rows":[2,3]}]`, false},
		{"wrong end", `[{"first":1,"last":3,"rows":[1,2]}]`, false},
		{"white space", `[{"first":1,"last":1,"name":"　 "}]`, false},
		{"null name", `[{"first":1,"last":1,"name":null}]`, true},
		{"wrong name type", `[{"first":1,"last":1,"name":123}]`, false},
		{"long name", fmt.Sprintf(`[{"first":1,"last":1,"name":"%s"}]`, strings.Repeat("行", 101)), false},
		{"unknown property", `[{"first":1,"last":1,"other":true}]`, false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			layout := sampleLayout()
			s := &layout.Sections[0]
			s.Cells = [][]Cell{{{Kind: "text"}}, {{Kind: "text"}}, {{Kind: "text"}}}
			decoder := json.NewDecoder(strings.NewReader(tc.groups))
			decoder.DisallowUnknownFields()
			err := decoder.Decode(&s.RowGroups)
			if err == nil {
				err = layout.Validate()
			}
			if (err == nil) != tc.valid {
				t.Fatalf("valid=%v, error=%v", tc.valid, err)
			}
		})
	}
}
