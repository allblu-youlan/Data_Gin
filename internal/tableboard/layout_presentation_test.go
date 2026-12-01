package tableboard

import (
	"encoding/json"
	"fmt"
	"slices"
	"testing"
)

func TestBoardPresentationRoundTrip(t *testing.T) {
	const input = `{"foreground":"#112233","background":"#ffffff","sources":[],"sections":[
 {"id":"detail","parentId":"summary","title":"2.1 明细","cells":[[{"kind":"text","text":"明细","style":{"foreground":"#aB0011"}}]]},
 {"id":"summary","title":"二","cells":[[{"kind":"text","text":"标题"}]]}]}`
	var layout Layout
	if err := json.Unmarshal([]byte(input), &layout); err != nil {
		t.Fatal(err)
	}
	if err := layout.Validate(); err != nil {
		t.Fatal(err)
	}
	saved, err := json.Marshal(layout)
	if err != nil {
		t.Fatal(err)
	}
	var reopened struct {
		Sections []struct {
			ParentID string `json:"parentId"`
			Cells    [][]struct {
				Style map[string]string `json:"style"`
			}
		}
	}
	if err := json.Unmarshal(saved, &reopened); err != nil {
		t.Fatal(err)
	}
	if reopened.Sections[0].ParentID != "summary" || reopened.Sections[0].Cells[0][0].Style["foreground"] != "#aB0011" {
		t.Fatalf("lost parent or color: %s", saved)
	}
	if len(reopened.Sections[0].Cells[0][0].Style) != 1 || reopened.Sections[1].Cells[0][0].Style != nil {
		t.Fatalf("serialized inherited settings: %s", saved)
	}
}

func TestBoardRejectsInvalidSectionHierarchy(t *testing.T) {
	for name, parents := range map[string][]string{
		"unknown": {"", "missing"}, "self": {"A", ""}, "cycle": {"B", "A"}, "third level": {"", "A", "B"},
	} {
		t.Run(name, func(t *testing.T) {
			layout := sampleLayout()
			layout.Sections = nil
			for i, parent := range parents {
				raw, _ := json.Marshal(map[string]any{"id": string(rune('A' + i)), "title": "区块", "parentId": parent, "cells": [][]Cell{{{Kind: "text"}}}})
				var s Section
				if err := json.Unmarshal(raw, &s); err != nil {
					t.Fatal(err)
				}
				layout.Sections = append(layout.Sections, s)
			}
			if err := layout.Validate(); err == nil {
				t.Fatal("invalid hierarchy accepted")
			}
		})
	}
}
func TestBoardRejectsInvalidCellColors(t *testing.T) {
	for _, style := range []string{`{"foreground":"#abc"}`, `{"background":"red"}`, `{"foreground":""}`} {
		layout := sampleLayout()
		if err := json.Unmarshal([]byte(`{"kind":"text","style":`+style+`}`), &layout.Sections[0].Cells[0][0]); err != nil {
			t.Fatal(err)
		}
		if err := layout.Validate(); err == nil {
			t.Fatal("invalid color accepted", style)
		}
	}
}

func TestBoardHiddenRowLayoutRoundTrip(t *testing.T) {
	const layoutJSON = `{"foreground":"#000000","background":"#ffffff","sources":[],
 "sections":[{"id":"section","title":"区块",%s"cells":[[{"kind":"text","text":"甲"}],[{"kind":"text","text":"乙"}]]}]}`
	for _, tc := range []struct {
		name, field, saved string
		valid              bool
	}{
		{"legacy", "", "", true},
		{"empty", `"hiddenRows":[],`, "", true},
		{"last row", `"hiddenRows":[2],`, "[2]", true},
		{"all rows", `"hiddenRows":[2,1],`, "[2,1]", true},
		{"zero", `"hiddenRows":[0],`, "", false},
		{"negative", `"hiddenRows":[-1],`, "", false},
		{"beyond grid", `"hiddenRows":[3],`, "", false},
		{"duplicate", `"hiddenRows":[1,1],`, "", false},
		{"fraction", `"hiddenRows":[1.5],`, "", false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			var layout Layout
			err := json.Unmarshal([]byte(fmt.Sprintf(layoutJSON, tc.field)), &layout)
			if err == nil {
				err = layout.Validate()
			}
			if !tc.valid {
				if err == nil {
					t.Fatal("accepted invalid hidden rows")
				}
				return
			}
			if err != nil {
				t.Fatal(err)
			}
			stored, err := json.Marshal(layout)
			if err != nil {
				t.Fatal(err)
			}
			var reopened struct {
				Sections []struct {
					HiddenRows json.RawMessage `json:"hiddenRows"`
					Cells      [][]Cell
				}
			}
			if err := json.Unmarshal(stored, &reopened); err != nil {
				t.Fatal(err)
			}
			s := reopened.Sections[0]
			if string(s.HiddenRows) != tc.saved || len(s.Cells) != 2 || s.Cells[1][0].Text != "乙" {
				t.Fatalf("hidden rows or original grid changed: %s", stored)
			}
		})
	}
}

func TestBoardRowGroupsPersistAfterExpand(t *testing.T) {
	const input = `{"sources":[],"foreground":"#000000","background":"#ffffff","sections":[{
		"id":"sheet","title":"明细","rowGroups":[{"first":3,"last":3},{"first":1,"last":2}],
		"hiddenRows":[1,2],"cells":[[{"kind":"text","text":"一"}],[{"kind":"text","text":"二"}],[{"kind":"text","text":"三"}]]
	}]}`
	var layout Layout
	if err := json.Unmarshal([]byte(input), &layout); err != nil {
		t.Fatal(err)
	}
	if err := layout.Validate(); err != nil {
		t.Fatal(err)
	}
	layout.Sections[0].HiddenRows = nil
	if err := layout.Validate(); err != nil {
		t.Fatal(err)
	}
	stored, err := json.Marshal(layout.Sections[0])
	if err != nil {
		t.Fatal(err)
	}
	var reopened struct {
		RowGroups  []struct{ First, Last int }
		HiddenRows []int
	}
	if err := json.Unmarshal(stored, &reopened); err != nil {
		t.Fatal(err)
	}
	want := []struct{ First, Last int }{{3, 3}, {1, 2}}
	if !slices.Equal(reopened.RowGroups, want) || len(reopened.HiddenRows) != 0 {
		t.Fatalf("saved expanded section = %s", stored)
	}
}

func TestBoardRejectsInvalidRowGroups(t *testing.T) {
	for name, groups := range map[string]string{
		"zero":          `[{"first":0,"last":1}]`,
		"negative":      `[{"first":-1,"last":1}]`,
		"beyond grid":   `[{"first":2,"last":4}]`,
		"reversed":      `[{"first":2,"last":1}]`,
		"missing bound": `[{"first":1}]`,
		"duplicate":     `[{"first":1,"last":1},{"first":1,"last":1}]`,
		"overlap":       `[{"first":2,"last":3},{"first":1,"last":2}]`,
		"fraction":      `[{"first":1.5,"last":2}]`,
	} {
		t.Run(name, func(t *testing.T) {
			layout := sampleLayout()
			s := &layout.Sections[0]
			s.Cells = [][]Cell{{{Kind: "text"}}, {{Kind: "text"}}, {{Kind: "text"}}}
			if err := json.Unmarshal([]byte(`{"rowGroups":`+groups+`}`), s); err == nil && layout.Validate() == nil {
				t.Fatal("accepted invalid row groups:", groups)
			}
		})
	}
}
