package data_svc

import (
	"bytes"
	"encoding/json"
	"reflect"
	"strings"
	"testing"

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
