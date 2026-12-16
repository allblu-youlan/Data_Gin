package qimaisync

import (
	"fmt"
	"strconv"
	"strings"
	"time"

	"gin-biz-web-api/internal/reportoracle"
)

// NormalizeRow retains SQL Server text/decimal values until the shared Oracle
// binder converts them. In particular, amounts are never scaled or parsed as floats.
func NormalizeRow(table Table, values []any) ([]any, error) {
	if len(values) != len(table.Columns) {
		return nil, fmt.Errorf("qimai row width does not match the column mapping")
	}
	result := make([]any, len(values))
	for index, value := range values {
		if value == nil {
			continue
		}
		column := table.Columns[index]
		text, err := qimaiValueText(value)
		if err != nil {
			return nil, fmt.Errorf("unsupported qimai value type for %s", column.Target)
		}
		if column.DataType == "NUMBER" && qimaiSignificantDigits(text) > 38 {
			return nil, fmt.Errorf("qimai number exceeds Oracle precision for %s", column.Target)
		}
		converted, err := reportoracle.OperationValue(column.DataType, text)
		if err != nil {
			// OperationValue errors contain the input. Keep only the column name.
			return nil, fmt.Errorf("invalid qimai value for %s", column.Target)
		}
		result[index] = converted
	}
	return result, nil
}

func qimaiValueText(value any) (string, error) {
	switch typed := value.(type) {
	case string:
		return typed, nil
	case []byte:
		return string(typed), nil
	case time.Time:
		// SQL Server datetime has no timezone. Preserve its displayed wall clock.
		return typed.Format("2006-01-02 15:04:05.999999999"), nil
	case int64:
		return strconv.FormatInt(typed, 10), nil
	case int:
		return strconv.Itoa(typed), nil
	case float64:
		return strconv.FormatFloat(typed, 'g', -1, 64), nil
	default:
		return "", fmt.Errorf("unsupported SQL Server value type")
	}
}

func qimaiSignificantDigits(value string) int {
	mantissa, _, _ := strings.Cut(strings.ToLower(strings.TrimSpace(value)), "e")
	mantissa = strings.TrimLeft(mantissa, "+-")
	mantissa = strings.ReplaceAll(mantissa, ".", "")
	mantissa = strings.Trim(mantissa, "0")
	return len(mantissa)
}
