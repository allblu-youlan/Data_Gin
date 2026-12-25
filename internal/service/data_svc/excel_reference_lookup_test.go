package data_svc

import (
	"encoding/json"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"testing"

	"github.com/xuri/excelize/v2"
)

func TestNormalizeExcelReferenceAndCopyRules(t *testing.T) {
	var config ExcelMatchConfig
	if err := json.Unmarshal([]byte(`{"steps":[
		{"matchMode":"excel_lookup","matchExcelColumn":" 主键 ","referenceMatchColumn":" 参考键 ","referenceValueColumn":" 参考值 ","outputColumnName":"结果"},
		{"matchMode":"copy_column","matchExcelColumn":"结果","outputColumnName":"复制"}
	]}`), &config); err != nil {
		t.Fatal(err)
	}
	normalized, err := normalizeExcelMatchExecutionConfig(config)
	if err != nil {
		t.Fatal(err)
	}
	if err := validateExcelExportSteps(t.Context(), normalized, nil); err != nil {
		t.Fatalf("Excel-only rules should skip database validation: %v", err)
	}
	step := normalized.Steps[0]
	if step.ReferenceSheetName != defaultExcelSheetName || step.ReferenceMatchColumn != "参考键" || step.ReferenceValueColumn != "参考值" {
		t.Fatalf("reference configuration was not normalized: %+v", step)
	}
}

func TestExcelReferenceLookupAndCopyPreviewAndExport(t *testing.T) {
	dir := t.TempDir()
	inputPath := filepath.Join(dir, "source.xlsx")
	referencePath := filepath.Join(dir, "reference.xlsx")
	outputPath := filepath.Join(dir, "result.xlsx")
	input := saveExcelReferenceFixture(t, inputPath, "Sheet1", [][]string{
		{"主键", "区域", "渠道"},
		{" A ", "原值", "自营"},
		{"a", "未匹配", "自营"},
		{"B", "筛选跳过", "其他"},
		{"", "空键跳过", "自营"},
	})
	saveExcelReferenceFixture(t, referencePath, "区域资料", [][]string{
		{"参考键", "参考值"},
		{"A", " 华东 "},
		{" A ", " 华东 "},
		{"B", "华西"},
		{"", "不能匹配"},
	})
	config, err := normalizeExcelMatchExecutionConfig(ExcelMatchConfig{Steps: []ExcelMatchStep{
		{
			MatchMode: excelMatchModeExcelLookup, MatchExcelColumn: "主键", OutputColumnName: "区域",
			ReferenceSheetName: "区域资料", ReferenceMatchColumn: "参考键", ReferenceValueColumn: "参考值",
			Filters: []ExcelMatchFilter{{Column: "渠道", Op: "eq", Value: "自营"}},
		},
		{
			MatchMode: excelMatchModeCopyColumn, MatchExcelColumn: "区域", OutputColumnName: "区域备份",
			Filters: []ExcelMatchFilter{{Column: "渠道", Op: "eq", Value: "自营"}},
		},
	}})
	if err != nil {
		t.Fatal(err)
	}
	lookup, err := newExcelReferenceLookup(t.Context(), config, referencePath, nil)
	if err != nil {
		t.Fatal(err)
	}
	preview, err := processExcelMatchPreview(t.Context(), input, config, lookup, 10, 10)
	if err != nil {
		t.Fatal(err)
	}
	stats, err := processExcelMatchFile(t.Context(), inputPath, outputPath, config, lookup)
	if err != nil {
		t.Fatal(err)
	}
	if preview.Stats != stats {
		t.Fatalf("preview and export differ: %+v / %+v", preview.Stats, stats)
	}
	output, err := excelize.OpenFile(outputPath)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = output.Close() })
	got, err := output.GetRows(defaultExcelResultSheet)
	if err != nil {
		t.Fatal(err)
	}
	want := [][]string{
		{"主键", "区域", "渠道", "区域备份"},
		{" A ", " 华东 ", "自营", " 华东 "},
		{"a", "未匹配", "自营", "未匹配"},
		{"B", "筛选跳过", "其他"},
		{"", "空键跳过", "自营", "空键跳过"},
	}
	if !reflect.DeepEqual(got, want) {
		t.Fatalf("result = %#v, want %#v", got, want)
	}
	for i, wantStatus := range []string{"matched", "unmatched", "skipped", "unmatched"} {
		if result := preview.Samples[i].StepResults[0]; result.Status != wantStatus {
			t.Errorf("reference lookup status for row %d = %s, want %s", i+2, result.Status, wantStatus)
		}
	}
}

func TestExcelReferenceCSVUsesQuotedFieldsAndIgnoresSheet(t *testing.T) {
	referencePath := filepath.Join(t.TempDir(), "reference.CSV")
	content := "\xef\xbb\xbf\"参考键\",\"参考值\"\r\n001,\"杭州,湖滨\"\r\n002\r\n,忽略\r\n"
	if err := os.WriteFile(referencePath, []byte(content), 0600); err != nil {
		t.Fatal(err)
	}
	config, err := normalizeExcelMatchExecutionConfig(ExcelMatchConfig{Steps: []ExcelMatchStep{{
		MatchMode: excelMatchModeExcelLookup, MatchExcelColumn: "主键", OutputColumnName: "区域",
		ReferenceSheetName: "不读取工作表", ReferenceMatchColumn: "参考键", ReferenceValueColumn: "参考值",
	}}})
	if err != nil {
		t.Fatal(err)
	}
	lookup, err := newExcelReferenceLookup(t.Context(), config, referencePath, nil)
	if err != nil {
		t.Fatal(err)
	}
	matches, err := lookup.Lookup(t.Context(), config.Steps[0], []string{"001", "1", "002", ""})
	if err != nil {
		t.Fatal(err)
	}
	if want := map[string]string{"001": "杭州,湖滨", "002": ""}; !reflect.DeepEqual(matches, want) {
		t.Fatalf("matches = %#v, want %#v", matches, want)
	}
}

func TestExcelReferenceRejectsConflictingValuesAndInvalidHeaders(t *testing.T) {
	config, err := normalizeExcelMatchExecutionConfig(ExcelMatchConfig{Steps: []ExcelMatchStep{{
		MatchMode: excelMatchModeExcelLookup, MatchExcelColumn: "主键", OutputColumnName: "区域",
		ReferenceMatchColumn: "参考键", ReferenceValueColumn: "参考值",
	}}})
	if err != nil {
		t.Fatal(err)
	}
	for _, tc := range []struct {
		name    string
		content string
		reason  string
	}{
		{name: "conflicting values", content: "参考键,参考值\nA,华东\n A ,华西\n", reason: "相同匹配键"},
		{name: "missing header", content: "参考键,其他\nA,华东\n", reason: "表头缺失或重复"},
		{name: "duplicate header", content: "参考键,参考值,参考值\nA,华东,华西\n", reason: "表头缺失或重复"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			path := filepath.Join(t.TempDir(), "reference.csv")
			if err := os.WriteFile(path, []byte(tc.content), 0600); err != nil {
				t.Fatal(err)
			}
			_, err := newExcelReferenceLookup(t.Context(), config, path, nil)
			if err == nil || !strings.Contains(err.Error(), tc.reason) {
				t.Fatalf("reference error = %v, want %q", err, tc.reason)
			}
		})
	}
}

func saveExcelReferenceFixture(t *testing.T, path, sheet string, values [][]string) *excelize.File {
	t.Helper()
	file := excelize.NewFile()
	t.Cleanup(func() { _ = file.Close() })
	if sheet != defaultExcelSheetName {
		if err := file.SetSheetName(defaultExcelSheetName, sheet); err != nil {
			t.Fatal(err)
		}
	}
	for i, row := range values {
		cell, err := excelize.CoordinatesToCellName(1, i+1)
		if err != nil {
			t.Fatal(err)
		}
		if err := file.SetSheetRow(sheet, cell, &row); err != nil {
			t.Fatal(err)
		}
	}
	if err := file.SaveAs(path); err != nil {
		t.Fatal(err)
	}
	return file
}
