package data_svc

import (
	"archive/zip"
	"context"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"testing"

	"gin-biz-web-api/internal/reportoracle"

	"github.com/xuri/excelize/v2"
)

func volumeTestSnapshots(t *testing.T, counts ...int) []oracleExcelSheetSnapshot {
	t.Helper()
	var snapshots []oracleExcelSheetSnapshot
	for i, count := range counts {
		name := fmt.Sprintf("表%d", i+1)
		source := filepath.Join(t.TempDir(), "rows.jsonl")
		var data strings.Builder
		for row := 1; row <= count; row++ {
			fmt.Fprintf(&data, "[\"%d_%d\"]\n", i+1, row)
		}
		if err := os.WriteFile(source, []byte(data.String()), 0600); err != nil {
			t.Fatal(err)
		}
		snapshots = append(snapshots, oracleExcelSheetSnapshot{
			Sheet:  OracleExcelExportSheet{SheetName: name, Columns: []OracleExcelExportColumn{{Field: "CODE", Title: "编号"}}},
			Schema: []reportoracle.ResultColumn{{Name: "CODE", DataType: "VARCHAR2"}},
			Path:   source, Rows: count,
		})
	}
	return snapshots
}

func TestOracleExcelVolumesPackAcrossSheets(t *testing.T) {
	for _, test := range []struct {
		name     string
		counts   []int
		expected [][][]string
	}{
		{
			name: "cross both boundaries", counts: []int{2, 5, 0},
			expected: [][][]string{
				{{"表1", "编号", "1_1", "1_2"}, {"表2", "编号", "2_1"}},
				{{"表2", "编号", "2_2", "2_3", "2_4"}},
				{{"表2", "编号", "2_5"}, {"表3", "编号"}},
			},
		},
		{
			name: "exact last volume and empty sheets", counts: []int{0, 3, 3, 0},
			expected: [][][]string{
				{{"表1", "编号"}, {"表2", "编号", "2_1", "2_2", "2_3"}},
				{{"表3", "编号", "3_1", "3_2", "3_3"}, {"表4", "编号"}},
			},
		},
		{
			name: "headers only", counts: []int{0, 0},
			expected: [][][]string{{{"表1", "编号"}, {"表2", "编号"}}},
		},
	} {
		t.Run(test.name, func(t *testing.T) {
			dir := t.TempDir()
			path, total, err := renderOracleExcelVolumes(t.Context(), volumeTestSnapshots(t, test.counts...), dir, 3, nil)
			if err != nil {
				t.Fatal(err)
			}
			wantTotal := 0
			for _, n := range test.counts {
				wantTotal += n
			}
			if total != wantTotal || filepath.Base(path) != "result.zip" {
				t.Fatalf("result=%q rows=%d", path, total)
			}
			f, err := zip.OpenReader(path)
			if err != nil {
				t.Fatal(err)
			}
			defer f.Close()
			var got [][][]string
			for i, part := range f.File {
				if part.Name != fmt.Sprintf("part_%03d.xlsx", i+1) || part.Method != zip.Store {
					t.Fatalf("part=%s method=%d", part.Name, part.Method)
				}
				r, err := part.Open()
				if err != nil {
					t.Fatal(err)
				}
				book, err := excelize.OpenReader(r)
				_ = r.Close()
				if err != nil {
					t.Fatal(err)
				}
				var volume [][]string
				for _, sheet := range book.GetSheetList() {
					rows, err := book.GetRows(sheet)
					if err != nil {
						t.Fatal(err)
					}
					values := []string{sheet}
					for _, row := range rows {
						values = append(values, row[0])
					}
					style, err := book.GetCellStyle(sheet, "A1")
					if err != nil || style == 0 {
						t.Fatalf("lost header style in %s", sheet)
					}
					volume = append(volume, values)
				}
				_ = book.Close()
				got = append(got, volume)
			}
			if !reflect.DeepEqual(got, test.expected) {
				t.Fatalf("volumes=%v want=%v", got, test.expected)
			}
			names, err := os.ReadDir(dir)
			if err != nil || len(names) != 1 {
				t.Fatalf("output files=%v err=%v", names, err)
			}
		})
	}
}

func TestOracleExcelVolumesKeepOldResultOnFailure(t *testing.T) {
	for _, mode := range []string{"bad next snapshot", "cancel before publish"} {
		t.Run(mode, func(t *testing.T) {
			dir := t.TempDir()
			snapshots := volumeTestSnapshots(t, 3, 1)
			path := filepath.Join(dir, "result.zip")
			if err := os.WriteFile(path, []byte("old"), 0600); err != nil {
				t.Fatal(err)
			}
			if mode == "bad next snapshot" {
				if err := os.Remove(snapshots[1].Path); err != nil {
					t.Fatal(err)
				}
			}
			ctx, cancel := context.WithCancel(t.Context())
			defer cancel()
			_, _, err := renderOracleExcelVolumes(ctx, snapshots, dir, 3, func(int) error { cancel(); return nil })
			if err == nil || (mode == "cancel before publish" && !errors.Is(err, context.Canceled)) {
				t.Fatalf("render error=%v", err)
			}
			b, err := os.ReadFile(path)
			if err != nil || string(b) != "old" {
				t.Fatalf("old result changed: size=%d err=%v", len(b), err)
			}
			items, err := os.ReadDir(dir)
			if err != nil || len(items) != 1 {
				t.Fatalf("residue=%v err=%v", items, err)
			}
		})
	}
}
