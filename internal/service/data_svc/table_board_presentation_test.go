package data_svc

import (
	"bytes"
	"encoding/json"
	"reflect"
	"strings"
	"testing"
	"time"

	"gin-biz-web-api/internal/tableboard"

	"github.com/xuri/excelize/v2"
)

func TestBoardSnapshotUsesHierarchyAndCellColorsAfterReload(t *testing.T) {
	const input = `{"sources":[],"foreground":"#112233","background":"#ddeeff","sections":[
 {"id":"c2","parentId":"b","title":"2.2","cells":[[{"kind":"text","text":"后续"}]]},
 {"id":"a","title":"一","cells":[[{"kind":"text","text":"内容"}]]},
 {"id":"c1","parentId":"b","title":"2.1","cells":[[
  {"kind":"expression","expression":"=1/4","format":"percent_2","style":{"foreground":"#cc0011"}},
  {"kind":"text","text":"0007","style":{"background":"#ffee99"}},
  {"kind":"expression","expression":"=1/4","format":"percent_2","style":{"foreground":"#cc0011"}},
  {"kind":"text","text":"普通"}
 ]]},
 {"id":"b","title":"二","cells":[[{"kind":"text","text":"父"}]]}]}`
	var layout tableboard.Layout
	if err := json.Unmarshal([]byte(input), &layout); err != nil {
		t.Fatal(err)
	}
	amount := "0.25"
	results := []BoardCellResult{{SectionID: "c1", Address: "A1", Status: "ok", Value: &amount}, {SectionID: "c1", Address: "C1", Status: "ok", Value: &amount}}
	export, err := BuildBoardSnapshot(layout, results)
	if err != nil {
		t.Fatal(err)
	}
	// Reopen the immutable snapshot before either export, as the download route does.
	data, err := json.Marshal(export)
	if err != nil {
		t.Fatal(err)
	}
	var saved BoardExport
	if err = json.Unmarshal(data, &saved); err != nil {
		t.Fatal(err)
	}
	content, err := RenderBoardCSV(saved)
	if err != nil {
		t.Fatal(err)
	}
	if got, want := string(content), "\ufeff一\n内容\n二\n父\n2.2\n后续\n2.1\n25.00%,0007,25.00%,普通\n"; got != want {
		t.Errorf("CSV order or display differs: %q", got)
	}
	content, err = RenderBoardXLSX(saved)
	if err != nil {
		t.Fatal(err)
	}
	book, err := excelize.OpenReader(bytes.NewReader(content))
	if err != nil {
		t.Fatal(err)
	}
	defer book.Close()
	names := book.GetSheetList()
	if !reflect.DeepEqual(names, []string{"1 一", "2 二", "3 2.2", "4 2.1"}) {
		t.Errorf("sheet order: %v", names)
	}
	var sheet string
	for _, name := range names {
		if strings.HasSuffix(name, " 2.1") {
			sheet = name
		}
	}
	for _, tc := range []struct{ address, fg, bg, value string }{{"A1", "CC0011", "DDEEFF", "25.00%"}, {"B1", "112233", "FFEE99", "0007"}, {"D1", "112233", "DDEEFF", "普通"}} {
		id, err := book.GetCellStyle(sheet, tc.address)
		if err != nil {
			t.Fatal(err)
		}
		style, err := book.GetStyle(id)
		if err != nil {
			t.Fatal(err)
		}
		if style.Font == nil || !strings.EqualFold(style.Font.Color, tc.fg) || len(style.Fill.Color) != 1 || !strings.EqualFold(style.Fill.Color[0], tc.bg) {
			t.Errorf("%s font=%+v fill=%+v", tc.address, style.Font, style.Fill)
		}
		got, err := book.GetCellValue(sheet, tc.address)
		if err != nil || got != tc.value {
			t.Errorf("%s=%q err=%v", tc.address, got, err)
		}
	}
	raw, err := book.GetCellValue(sheet, "A1", excelize.Options{RawCellValue: true})
	if err != nil || raw != "0.25" {
		t.Fatal(raw, err)
	}
	idA, _ := book.GetCellStyle(sheet, "A1")
	idC, _ := book.GetCellStyle(sheet, "C1")
	if idA != idC {
		t.Fatal("identical styles did not reuse a workbook style")
	}
}

func TestBoardHiddenRowsInSnapshotDownloads(t *testing.T) {
	expr := func(formula string) []tableboard.Cell {
		return []tableboard.Cell{{Kind: "expression", Expression: formula, Format: "percent_2"}}
	}
	layout := tableboard.Layout{
		Foreground: "#000000", Background: "#ffffff", Sources: []tableboard.Source{},
		Sections: []tableboard.Section{
			{ID: "child", ParentID: "root", Title: "明细", HiddenRows: []int{1, 3},
				RowGroups: []tableboard.RowGroup{{First: 1, Last: 3, Rows: []int{1, 3}, Name: "组成项"}},
				Cells:     [][]tableboard.Cell{expr("=1/4"), expr("=1/2"), expr("=SUM(A1:A2)"), expr("=A3")}},
			{ID: "root", Title: "汇总", HiddenRows: []int{1},
				Cells: [][]tableboard.Cell{{{Kind: "text", Text: "隐藏标题行"}}}},
		},
	}
	if err := layout.Validate(); err != nil {
		t.Fatal(err)
	}
	results := EvaluateBoard(t.Context(), 1, layout, time.Now())
	snapshot, err := BuildBoardSnapshot(layout, results)
	if err != nil {
		t.Fatal(err)
	}
	layout.Sections[0].HiddenRows[0] = 2
	stored, err := json.Marshal(snapshot)
	if err != nil {
		t.Fatal(err)
	}
	var reopened BoardExport
	if err := json.Unmarshal(stored, &reopened); err != nil {
		t.Fatal(err)
	}
	data, err := RenderBoardCSV(reopened)
	if err != nil {
		t.Fatal(err)
	}
	if got, want := string(data), "\ufeff汇总\n明细\n50.00%\n75.00%\n"; got != want {
		t.Errorf("CSV rows or total = %q, want %q", got, want)
	}
	data, err = RenderBoardXLSX(reopened)
	if err != nil {
		t.Fatal(err)
	}
	book, err := excelize.OpenReader(bytes.NewReader(data))
	if err != nil {
		t.Fatal(err)
	}
	defer book.Close()
	for _, item := range []struct {
		sheet                 string
		row                   int
		visible               bool
		address, display, raw string
	}{
		{"1 汇总", 1, false, "A1", "隐藏标题行", "隐藏标题行"},
		{"2 明细", 1, false, "A1", "25.00%", "0.25"},
		{"2 明细", 2, true, "A2", "50.00%", "0.5"},
		{"2 明细", 3, false, "A3", "75.00%", "0.75"},
		{"2 明细", 4, true, "A4", "75.00%", "0.75"},
	} {
		visible, err := book.GetRowVisible(item.sheet, item.row)
		if err != nil || visible != item.visible {
			t.Errorf("%s row %d visible = %t, error %v", item.sheet, item.row, visible, err)
		}
		display, err := book.GetCellValue(item.sheet, item.address)
		if err != nil || display != item.display {
			t.Errorf("%s %s display = %q, error %v", item.sheet, item.address, display, err)
		}
		raw, err := book.GetCellValue(item.sheet, item.address, excelize.Options{RawCellValue: true})
		if err != nil || raw != item.raw {
			t.Errorf("%s %s raw = %q, error %v", item.sheet, item.address, raw, err)
		}
	}
}

func TestBoardExportRejectsInvalidHiddenRows(t *testing.T) {
	for _, hidden := range []string{"[0]", "[2]", "[1,1]"} {
		input := `{"foreground":"#000000","background":"#ffffff","sections":[{
			"title":"区块","rows":[["内容"]],"hiddenRows":` + hidden + `}]} `
		var snapshot BoardExport
		if err := json.Unmarshal([]byte(input), &snapshot); err != nil {
			t.Fatal(err)
		}
		if err := snapshot.Validate(); err == nil {
			t.Errorf("accepted hiddenRows=%s", hidden)
		}
	}
}
