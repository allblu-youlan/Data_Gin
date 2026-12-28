package data_svc

import (
	"fmt"
	"path/filepath"
	"testing"
	"time"

	"gin-biz-web-api/internal/reportoracle"
	"github.com/xuri/excelize/v2"
)

func TestOracleExcelImportTextDatesAcrossReadModes(t *testing.T) {
	tests := []struct {
		input string
		want  string
	}{
		{"2026/09/30 11:39", "2026-09-30T11:39:00+08:00"},
		{"2026-9-3 11:39:12", "2026-09-03T11:39:12+08:00"},
		{"2026.9.3 11:39:12.123", "2026-09-03T11:39:12.123+08:00"},
		{"2026年9月3日 11:39", "2026-09-03T11:39:00+08:00"},
		{"2026-09-30T11:39:12+05:30", "2026-09-30T11:39:12+05:30"},
	}
	file := excelize.NewFile()
	defer file.Close()
	if err := file.SetCellValue("Sheet1", "A1", "收货时间"); err != nil {
		t.Fatal(err)
	}
	for index, test := range tests {
		if err := file.SetCellValue("Sheet1", fmt.Sprintf("A%d", index+2), test.input); err != nil {
			t.Fatal(err)
		}
	}
	path := filepath.Join(t.TempDir(), "text-dates.xlsx")
	if err := file.SaveAs(path); err != nil {
		t.Fatal(err)
	}
	for _, raw := range []bool{false, true} {
		for _, dataType := range []string{"DATE", "TIMESTAMP(6)"} {
			t.Run(fmt.Sprintf("raw=%t/%s", raw, dataType), func(t *testing.T) {
				config := OracleExcelImportConfig{HeaderRow: 1, SheetName: "Sheet1", RawCellValues: raw, Mappings: []OracleExcelImportMapping{{ExcelColumn: "收货时间", Field: "CONFIRM_RECEIPT_TIME"}}}
				columns := []reportoracle.ResultColumn{{Name: "CONFIRM_RECEIPT_TIME", DataType: dataType}}
				var got []string
				count, err := readOracleExcelImport(t.Context(), path, config, columns, func(values []interface{}) error {
					date, ok := values[0].(time.Time)
					if !ok {
						return fmt.Errorf("expected time.Time, got %T", values[0])
					}
					got = append(got, date.Format(time.RFC3339Nano))
					return nil
				})
				if err != nil || count != len(tests) || len(got) != len(tests) {
					t.Fatalf("count=%d dates=%v error=%v", count, got, err)
				}
				for index, test := range tests {
					if got[index] != test.want {
						t.Errorf("input=%q got=%s want=%s", test.input, got[index], test.want)
					}
				}
			})
		}
	}
}

func TestOracleExcelImportSerialDatesAcrossReadModes(t *testing.T) {
	for _, date1904 := range []bool{false, true} {
		for _, styled := range []bool{false, true} {
			for _, raw := range []bool{false, true} {
				t.Run(fmt.Sprintf("date1904=%t/styled=%t/raw=%t", date1904, styled, raw), func(t *testing.T) {
					file := excelize.NewFile()
					defer file.Close()
					if err := file.SetWorkbookProps(&excelize.WorkbookPropsOptions{Date1904: &date1904}); err != nil {
						t.Fatal(err)
					}
					// The same local noon in each workbook date system.
					serial := 46318.5
					if date1904 {
						serial -= 1462
					}
					for cell, value := range map[string]interface{}{"A1": "日期", "B1": "时间", "A2": serial, "B2": serial} {
						if err := file.SetCellValue("Sheet1", cell, value); err != nil {
							t.Fatal(err)
						}
					}
					if styled {
						setOracleExcelRawStyle(t, file, "A2:B2", "yyyy/mm/dd hh:mm")
					}
					path := filepath.Join(t.TempDir(), "serial-dates.xlsx")
					if err := file.SaveAs(path); err != nil {
						t.Fatal(err)
					}
					config := OracleExcelImportConfig{HeaderRow: 1, SheetName: "Sheet1", RawCellValues: raw, Mappings: []OracleExcelImportMapping{{ExcelColumn: "日期", Field: "DATE_VALUE"}, {ExcelColumn: "时间", Field: "TIME_VALUE"}}}
					columns := []reportoracle.ResultColumn{{Name: "DATE_VALUE", DataType: "DATE"}, {Name: "TIME_VALUE", DataType: "TIMESTAMP(6)"}}
					var got []interface{}
					count, err := readOracleExcelImport(t.Context(), path, config, columns, func(values []interface{}) error { got = values; return nil })
					if err != nil || count != 1 || len(got) != len(columns) {
						t.Fatalf("count=%d dates=%v error=%v", count, got, err)
					}
					for index, value := range got {
						date, ok := value.(time.Time)
						if !ok || date.Format(time.RFC3339Nano) != "2026-10-23T12:00:00+08:00" {
							t.Errorf("field=%s got=%v, want 2026-10-23T12:00:00+08:00", columns[index].Name, value)
						}
					}
				})
			}
		}
	}
}
