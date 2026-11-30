package data_ctrl

import (
	"encoding/json"
	"path"
	"regexp"
	"strings"
	"unicode"
)

// Failure details are an explicit public allowlist, never the stored raw error.
type excelJobFailureResponse struct {
	Code      string `json:"code"`
	Reason    string `json:"reason"`
	Stage     string `json:"stage,omitempty"`
	StepIndex int    `json:"step_index,omitempty"`
	StepName  string `json:"step_name,omitempty"`
	File      string `json:"file,omitempty"`
	Sheet     string `json:"sheet,omitempty"`
	Row       int    `json:"row,omitempty"`
	EndFile   string `json:"end_file,omitempty"`
	EndSheet  string `json:"end_sheet,omitempty"`
	EndRow    int    `json:"end_row,omitempty"`
	Field     string `json:"field,omitempty"`
	Header    string `json:"header,omitempty"`
}

var excelFailureOracleCode = regexp.MustCompile(`^ORA-[0-9]{5}$`)

func safeExcelJobFailure(raw string) *excelJobFailureResponse {
	var details struct {
		Failure *excelJobFailureResponse `json:"failure"`
	}
	if err := json.Unmarshal([]byte(raw), &details); err != nil || details.Failure == nil {
		return nil
	}
	failure := details.Failure
	switch failure.Code {
	case "UNCLASSIFIED", "IMPORT_INPUT_INVALID", "TIMEOUT", "CANCELED":
	default:
		if !excelFailureOracleCode.MatchString(failure.Code) {
			return nil
		}
	}
	// Only fixed service descriptions are allowed; historical free-form errors
	// can contain SQL, connection credentials or cell contents.
	switch failure.Reason {
	case "操作失败，请凭任务编号查询服务端日志",
		"无法打开 Excel 文件，请检查文件是否存在或损坏",
		"Excel 表头重复", "Excel 缺少表头", "Excel 缺少配置的表头行",
		"单元格格式与目标字段类型不符", "Oracle 必填字段为空",
		"缺少 Oracle 必填字段映射（无数据库生成来源）",
		"操作超时，请检查数据库状态或任务执行时间", "任务已取消或服务正在停止",
		"Oracle 执行失败，请按错误码检查数据库", "主键或唯一约束冲突，请检查重复数据",
		"Oracle 必填字段为空，请检查字段映射和单元格", "Oracle 数值格式无效，请检查数值字段",
		"字段内容超过数据库允许长度", "数值超过字段允许精度", "日期格式与数据库要求不符",
		"Oracle 认证失败，请联系管理员检查连接配置", "Oracle 表空间不足，请联系数据库管理员处理":
	default:
		return nil
	}
	if failure.StepIndex < 0 || failure.Row < 0 || failure.EndRow < 0 {
		return nil
	}
	switch failure.Stage {
	case "", "open_file", "header", "mapping", "convert", "validate", "write_batch", "counting", "inspect_table", "begin_transaction", "prepare", "read", "commit", "identifier":
	default:
		failure.Stage = ""
	}
	for _, file := range []*string{&failure.File, &failure.EndFile} {
		if *file != "" {
			*file = path.Base(strings.ReplaceAll(*file, `\`, "/"))
		}
	}
	for _, text := range []*string{&failure.StepName, &failure.File, &failure.Sheet, &failure.EndFile, &failure.EndSheet, &failure.Field, &failure.Header} {
		*text = strings.TrimSpace(strings.Map(func(r rune) rune {
			if unicode.IsControl(r) {
				return ' '
			}
			return r
		}, *text))
		if *text != "" {
			*text = safeExcelMatchJobLogMessage(*text)
			if runes := []rune(*text); len(runes) > 100 {
				*text = string(runes[:99]) + "…"
			}
		}
	}
	return failure
}
