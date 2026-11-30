package data_svc

import (
	"context"
	"errors"
	"fmt"
	"regexp"
	"strings"
	"unicode"

	"gin-biz-web-api/pkg/providerhttp"
)

// Only explicit metadata and fixed descriptions cross the task API boundary.
// The original error chain remains available to server-side diagnostics.
type excelFailureContextError struct {
	cause  error
	reason string
	detail map[string]interface{}
}

func (err *excelFailureContextError) Error() string { return err.cause.Error() }
func (err *excelFailureContextError) Unwrap() error { return err.cause }

func withExcelFailureContext(err error, reason string, detail map[string]interface{}) error {
	return &excelFailureContextError{cause: err, reason: reason, detail: detail}
}

var excelOracleColumnPattern = regexp.MustCompile(`\("[A-Za-z][A-Za-z0-9_$#]*"\."[A-Za-z][A-Za-z0-9_$#]*"\."([A-Za-z][A-Za-z0-9_$#]*)"\)`)

func excelWorkflowFailureDetail(err error) map[string]interface{} {
	detail := map[string]interface{}{"code": "UNCLASSIFIED", "reason": "操作失败，请凭任务编号查询服务端日志"}
	for current := err; current != nil; current = errors.Unwrap(current) {
		detail["error_type"] = fmt.Sprintf("%T", current)
		if located, ok := current.(*excelFailureContextError); ok {
			for key, value := range located.detail {
				if text, ok := value.(string); ok {
					value = safeExcelDiagnosticText(text, 100)
				}
				detail[key] = value
			}
			if located.reason != "" {
				detail["reason"], detail["code"] = located.reason, "IMPORT_INPUT_INVALID"
			}
		}
	}
	var oracleError interface {
		Code() int
		Error() string
	}
	switch {
	case errors.Is(err, context.DeadlineExceeded):
		detail["code"], detail["reason"] = "TIMEOUT", "操作超时，请检查数据库状态或任务执行时间"
	case errors.Is(err, context.Canceled):
		detail["code"], detail["reason"] = "CANCELED", "任务已取消或服务正在停止"
	case errors.As(err, &oracleError):
		code := oracleError.Code()
		detail["code"], detail["reason"] = fmt.Sprintf("ORA-%05d", code), "Oracle 执行失败，请按错误码检查数据库"
		switch code {
		case 1:
			detail["reason"] = "主键或唯一约束冲突，请检查重复数据"
		case 1400:
			detail["reason"] = "Oracle 必填字段为空，请检查字段映射和单元格"
		case 1722:
			detail["reason"] = "Oracle 数值格式无效，请检查数值字段"
		case 12899:
			detail["reason"] = "字段内容超过数据库允许长度"
		case 1438:
			detail["reason"] = "数值超过字段允许精度"
		case 1843, 1861:
			detail["reason"] = "日期格式与数据库要求不符"
		case 1017:
			detail["reason"] = "Oracle 认证失败，请联系管理员检查连接配置"
		case 1653, 1654, 1658, 1692:
			detail["reason"] = "Oracle 表空间不足，请联系数据库管理员处理"
		}
		if code == 1400 || code == 12899 {
			if match := excelOracleColumnPattern.FindStringSubmatch(oracleError.Error()); len(match) == 2 {
				detail["field"] = match[1]
			}
		}
	}
	return detail
}

func safeExcelWorkflowFailureMessage(err error) string {
	detail := excelWorkflowFailureDetail(err)
	parts := []string{fmt.Sprint(detail["reason"]) + "（" + fmt.Sprint(detail["code"]) + "）"}
	if step, ok := detail["step_index"].(int); ok {
		parts = append(parts, fmt.Sprintf("第 %d 步「%s」", step, detail["step_name"]))
	}
	for _, field := range []struct{ key, label string }{{"file", "文件"}, {"sheet", "工作表"}, {"field", "字段"}, {"header", "表头"}} {
		if value, ok := detail[field.key]; ok {
			parts = append(parts, fmt.Sprintf("%s %v", field.label, value))
		}
	}
	if row, ok := detail["row"].(int); ok && row > 0 {
		parts = append(parts, fmt.Sprintf("第 %d 行", row))
	}
	if end, ok := detail["end_row"].(int); ok && end > 0 {
		parts = append(parts, fmt.Sprintf("至文件 %v，工作表 %v，第 %d 行", detail["end_file"], detail["end_sheet"], end))
	}
	if detail["code"] == "UNCLASSIFIED" {
		parts = append(parts, fmt.Sprintf("错误类型 %v", detail["error_type"]))
	}
	return strings.Join(parts, "；") + "；后续步骤已停止"
}

func safeExcelDiagnosticText(value string, limit int) string {
	value = providerhttp.RedactText(value)
	value = strings.Map(func(r rune) rune {
		if unicode.IsControl(r) {
			return ' '
		}
		return r
	}, value)
	runes := []rune(value)
	if len(runes) > limit {
		return string(runes[:limit-1]) + "…"
	}
	return value
}
