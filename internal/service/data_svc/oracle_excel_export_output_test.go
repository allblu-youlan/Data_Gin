package data_svc

import (
	"archive/zip"
	"encoding/json"
	"path/filepath"
	"testing"
)

func TestOracleExcelOutputOptions(t *testing.T) {
	for _, test := range []struct {
		input   string
		format  string
		rows    int
		wantErr bool
	}{
		{`{}`, "xlsx", 0, false},
		{`{"output_format":"xlsx","rows_per_file":300000}`, "xlsx", 0, false},
		{`{"output_format":"zip"}`, "zip", 1_000_000, false},
		{`{"output_format":"zip","rows_per_file":100000}`, "zip", 100_000, false},
		{`{"output_format":"zip","rows_per_file":500000}`, "zip", 500_000, false},
		{`{"output_format":"zip","rows_per_file":1000000}`, "zip", 1_000_000, false},
		{`{"output_format":"zip","rows_per_file":0}`, "", 0, true},
		{`{"output_format":"zip","rows_per_file":99999}`, "", 0, true},
		{`{"output_format":"zip","rows_per_file":1000001}`, "", 0, true},
		{`{"output_format":"csv"}`, "", 0, true},
	} {
		t.Run(test.input, func(t *testing.T) {
			var config OracleExcelExportConfig
			if err := json.Unmarshal([]byte(test.input), &config); err != nil {
				t.Fatal(err)
			}
			options, err := config.OracleExcelOutputOptions.normalized()
			if test.wantErr {
				if err == nil {
					t.Fatal("expected validation error")
				}
				return
			}
			if err != nil {
				t.Fatal(err)
			}
			if options.OutputFormat != test.format {
				t.Fatalf("format = %s", options.OutputFormat)
			}
			if test.rows == 0 {
				if options.RowsPerFile != nil {
					t.Fatal("unexpected volume size for single-file export")
				}
			} else if options.RowsPerFile == nil || *options.RowsPerFile != test.rows {
				t.Errorf("incorrect rows per file, expected %d", test.rows)
			}
		})
	}
}

func TestOracleExcelSavedFormatControlsExecution(t *testing.T) {
	for _, input := range []string{
		`{"owner":"DEMO","tableName":"TABLE_1","output_format":"zip","rows_per_file":200000}`,
		`{"sheets":[{"owner":"DEMO","tableName":"TABLE_1"}],"output_format":"zip","rows_per_file":200000}`,
	} {
		var config OracleExcelExportConfig
		if err := json.Unmarshal([]byte(input), &config); err != nil {
			t.Fatal(err)
		}
		connection := newOracleExcelSheetsTestConnection(t, []int{1})
		normalized, err := normalizeOracleExcelExportWithMetadata(t.Context(), config, connection.InspectResultTable)
		if err != nil {
			t.Fatal(err)
		}
		encoded, err := json.Marshal(normalized)
		if err != nil {
			t.Fatal(err)
		}
		var saved OracleExcelExportConfig
		if err := json.Unmarshal(encoded, &saved); err != nil {
			t.Fatal(err)
		}
		if saved.OutputFormat != "zip" || saved.RowsPerFile == nil || *saved.RowsPerFile != 200_000 {
			t.Fatal("saved scheme lost ZIP options")
		}
		output, rows, err := executeOracleExcelExport(t.Context(), connection, saved, t.TempDir(), oracleExcelRowsPerSheet, nil)
		if err != nil {
			t.Fatal(err)
		}
		if rows != 1 || filepath.Base(output) != "result.zip" {
			t.Fatalf("expected zipped export, got %s (%d rows)", output, rows)
		}
		pkg, err := zip.OpenReader(output)
		if err != nil {
			t.Fatal(err)
		}
		if len(pkg.File) != 1 || filepath.Ext(pkg.File[0].Name) != ".xlsx" {
			t.Error("expected one workbook inside ZIP")
		}
		if err := pkg.Close(); err != nil {
			t.Fatal(err)
		}
	}
}
