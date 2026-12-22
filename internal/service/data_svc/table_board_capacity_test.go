package data_svc

import (
	"bytes"
	"fmt"
	"testing"

	"gin-biz-web-api/internal/tableboard"
	"github.com/xuri/excelize/v2"
)

func TestBoardCapacityAcrossLayoutSnapshotAndExports(t *testing.T) {
	layout := tableboard.Layout{Foreground: "#000000", Background: "#ffffff", Sources: []tableboard.Source{}}
	for i := range 16 {
		name := fmt.Sprint("section", i+1)
		section := tableboard.Section{ID: name, Title: name}
		for range 100 {
			row := make([]tableboard.Cell, 25)
			for j := range row {
				row[j] = tableboard.Cell{Kind: "text", Text: "v"}
			}
			section.Cells = append(section.Cells, row)
		}
		layout.Sections = append(layout.Sections, section)
	}
	layout.Sections[15].Cells[99][24].Text = "final-cell"
	if err := layout.Validate(); err != nil {
		t.Fatal(err)
	}
	snapshot, err := BuildBoardSnapshot(layout, nil)
	if err != nil {
		t.Fatal(err)
	}
	csv, err := RenderBoardCSV(snapshot)
	if err != nil || !bytes.HasSuffix(csv, []byte("final-cell\n")) {
		t.Fatalf("large CSV: %v", err)
	}
	raw, err := RenderBoardXLSX(snapshot)
	if err != nil {
		t.Fatal(err)
	}
	book, err := excelize.OpenReader(bytes.NewReader(raw))
	if err != nil {
		t.Fatal(err)
	}
	defer book.Close()
	last, err := book.GetCellValue(book.GetSheetName(15), "Y100")
	if err != nil || last != "final-cell" {
		t.Fatalf("final XLSX cell=%q, error=%v", last, err)
	}
	layout.Sections = append(layout.Sections, tableboard.Section{ID: "overflow", Title: "overflow", Cells: [][]tableboard.Cell{{{Kind: "text"}}}})
	if err = layout.Validate(); err == nil {
		t.Fatal("layout accepted 40,001 cells")
	}
	snapshot.Sections = append(snapshot.Sections, BoardExportSheet{Title: "overflow", Rows: [][]string{{"v"}}})
	if err = snapshot.Validate(); err == nil {
		t.Fatal("export accepted 40,001 cells")
	}
}
