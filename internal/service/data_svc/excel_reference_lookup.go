package data_svc

import (
	"bufio"
	"context"
	"encoding/csv"
	"errors"
	"io"
	"os"
	"path/filepath"
	"strings"

	"github.com/xuri/excelize/v2"
)

func (config ExcelMatchConfig) requiresExcelReference() bool {
	if config.Operation != "" && config.Operation != excelOperationExportMatch {
		return false
	}
	for _, step := range config.Steps {
		if step.isEnabled() && step.MatchMode == excelMatchModeExcelLookup {
			return true
		}
	}
	return false
}

type excelReferenceColumns struct {
	sheet string
	key   string
	value string
}

type excelReferenceLookup struct {
	base    ExcelMatchLookup
	isCSV   bool
	indexes map[excelReferenceColumns]map[string]string
}

func (lookup *excelReferenceLookup) columns(step ExcelMatchStep) excelReferenceColumns {
	sheet := step.ReferenceSheetName
	if lookup.isCSV {
		sheet = ""
	}
	return excelReferenceColumns{sheet: sheet, key: step.ReferenceMatchColumn, value: step.ReferenceValueColumn}
}

func newExcelReferenceLookup(ctx context.Context, config ExcelMatchConfig, referencePath string, base ExcelMatchLookup) (ExcelMatchLookup, error) {
	if !config.requiresExcelReference() {
		return base, nil
	}
	if referencePath == "" {
		return nil, newExcelReferenceError("请上传参考文件", nil)
	}
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	extension := strings.ToLower(filepath.Ext(referencePath))
	lookup := &excelReferenceLookup{
		base:    base,
		isCSV:   extension == ".csv",
		indexes: make(map[excelReferenceColumns]map[string]string),
	}
	var sheets []string
	columnsBySheet := make(map[string][]excelReferenceColumns)
	for _, step := range config.Steps {
		if !step.isEnabled() || step.MatchMode != excelMatchModeExcelLookup {
			continue
		}
		columns := lookup.columns(step)
		if _, exists := lookup.indexes[columns]; exists {
			continue
		}
		lookup.indexes[columns] = make(map[string]string)
		if _, exists := columnsBySheet[columns.sheet]; !exists {
			sheets = append(sheets, columns.sheet)
		}
		columnsBySheet[columns.sheet] = append(columnsBySheet[columns.sheet], columns)
	}
	switch extension {
	case ".csv":
		file, err := os.Open(referencePath)
		if err != nil {
			return nil, withExcelFailureContext(err, "无法打开参考 CSV 文件", nil)
		}
		defer file.Close()
		stream := bufio.NewReader(file)
		if prefix, _ := stream.Peek(3); string(prefix) == "\xef\xbb\xbf" {
			_, _ = stream.Discard(3)
		}
		reader := csv.NewReader(stream)
		reader.FieldsPerRecord = -1
		reader.ReuseRecord = true
		if err := lookup.readSheet(ctx, "", columnsBySheet[""], func() ([]string, int, error) {
			record, err := reader.Read()
			var parseErr *csv.ParseError
			if errors.As(err, &parseErr) {
				return nil, parseErr.Line, err
			}
			if err != nil {
				return nil, 0, err
			}
			line, _ := reader.FieldPos(0)
			return record, line, nil
		}); err != nil {
			return nil, err
		}
	case ".xlsx":
		file, err := excelize.OpenFile(referencePath)
		if err != nil {
			return nil, withExcelFailureContext(err, "无法打开参考 Excel 文件", nil)
		}
		defer file.Close()
		workbookSheets := file.GetSheetList()
		for _, sheet := range sheets {
			if !sheetExists(workbookSheets, sheet) {
				return nil, newExcelReferenceError("参考文件缺少所选工作表", map[string]interface{}{"sheet": sheet})
			}
			if err := lookup.readExcelSheet(ctx, file, sheet, columnsBySheet[sheet]); err != nil {
				return nil, err
			}
		}
	default:
		return nil, newExcelReferenceError("参考文件仅支持 .xlsx 和 .csv", nil)
	}
	return lookup, nil
}

func (lookup *excelReferenceLookup) Lookup(ctx context.Context, step ExcelMatchStep, keys []string) (map[string]string, error) {
	if step.MatchMode != excelMatchModeExcelLookup {
		if lookup.base == nil {
			return nil, errors.New("数据库匹配器未初始化")
		}
		return lookup.base.Lookup(ctx, step, keys)
	}
	index := lookup.indexes[lookup.columns(step)]
	matches := make(map[string]string, len(keys))
	for _, key := range keys {
		if value, exists := index[key]; exists {
			matches[key] = value
		}
	}
	return matches, nil
}

func (lookup *excelReferenceLookup) readExcelSheet(ctx context.Context, file *excelize.File, sheet string, columns []excelReferenceColumns) error {
	rows, err := file.Rows(sheet)
	if err != nil {
		return withExcelFailureContext(err, "无法读取参考文件工作表", map[string]interface{}{"sheet": sheet})
	}
	defer rows.Close()
	line := 0
	return lookup.readSheet(ctx, sheet, columns, func() ([]string, int, error) {
		line++
		if rows.Next() {
			record, err := rows.Columns()
			return record, line, err
		}
		if err := rows.Error(); err != nil {
			return nil, line, err
		}
		return nil, line, io.EOF
	})
}

func (lookup *excelReferenceLookup) readSheet(ctx context.Context, sheet string, columns []excelReferenceColumns, next func() ([]string, int, error)) error {
	detail := make(map[string]interface{})
	if sheet != "" {
		detail["sheet"] = sheet
	}
	headers, _, err := next()
	if errors.Is(err, io.EOF) || (err == nil && len(headers) == 0) {
		return newExcelReferenceError("参考文件首行缺少表头", detail)
	}
	if err != nil {
		return withExcelFailureContext(err, "读取参考文件表头失败", detail)
	}
	indexByHeader := make(map[string]int, len(headers))
	for column, header := range normalizeHeaders(headers) {
		if _, exists := indexByHeader[header]; exists {
			indexByHeader[header] = -1
			continue
		}
		indexByHeader[header] = column
	}
	type mapping struct {
		keyColumn   int
		valueColumn int
		field       string
		index       map[string]string
	}
	mappings := make([]mapping, 0, len(columns))
	for _, pair := range columns {
		for _, header := range []string{pair.key, pair.value} {
			column, ok := indexByHeader[header]
			if !ok || column < 0 {
				detail["header"] = header
				return newExcelReferenceError("参考文件配置的表头缺失或重复", detail)
			}
		}
		mappings = append(mappings, mapping{
			keyColumn: indexByHeader[pair.key], valueColumn: indexByHeader[pair.value],
			field: pair.value, index: lookup.indexes[pair],
		})
	}
	for {
		if err := ctx.Err(); err != nil {
			return err
		}
		row, line, err := next()
		if errors.Is(err, io.EOF) {
			return nil
		}
		if err != nil {
			detail["row"] = line
			return withExcelFailureContext(err, "读取参考文件数据失败", detail)
		}
		for _, target := range mappings {
			key := excelMatchRowValue(row, target.keyColumn)
			if key == "" {
				continue
			}
			var value string
			if target.valueColumn < len(row) {
				value = row[target.valueColumn]
			}
			if previous, exists := target.index[key]; exists {
				if previous != value {
					detail["row"], detail["header"] = line, target.field
					return newExcelReferenceError("参考文件中相同匹配键对应多个不同值", detail)
				}
				continue
			}
			if lookup.isCSV {
				// encoding/csv shares one string among all fields in a record.
				// Keep only the selected values when the reference has extra columns.
				key = strings.Clone(key)
				value = strings.Clone(value)
			}
			target.index[key] = value
		}
	}
}

func newExcelReferenceError(reason string, detail map[string]interface{}) error {
	return withExcelFailureContext(errors.New(reason), reason, detail)
}
