package data_ctrl

import (
	"encoding/json"
	"strings"
	"testing"

	"gin-biz-web-api/model"
)

func TestExcelJobLogsExposeLocatedFailureWithoutPrivateDetails(t *testing.T) {
	logs := safeExcelMatchJobLogs([]model.ExcelMatchJobLog{{
		JobID: 201, Level: "error", Message: "导入失败",
		DetailJSON: `{"failure":{"code":"IMPORT_INPUT_INVALID","reason":"Excel 表头重复","step_index":1,"step_name":"导入汇总表","stage":"counting","file":"/private/jobs/source_001.xlsx","sheet":"Sheet1","row":1,"header":"日期","error_type":"private-driver","sql":"private-sql","raw_error":"private-error"},"password":"private-password"}`,
	}})
	encoded, err := json.Marshal(logs)
	if err != nil {
		t.Fatal(err)
	}
	response := string(encoded)
	for _, want := range []string{`"failure":`, `"code":"IMPORT_INPUT_INVALID"`, `"reason":"Excel 表头重复"`, `"header":"日期"`, `"file":"source_001.xlsx"`, `"row":1`, `"step_index":1`} {
		if !strings.Contains(response, want) {
			t.Errorf("missing %s in %s", want, response)
		}
	}
	for _, private := range []string{"private-", "/private/", "error_type", "raw_error", "detail_json"} {
		if strings.Contains(response, private) {
			t.Errorf("private diagnostic leaked: %s", response)
		}
	}
}

func TestExcelJobLogsRejectUntrustedFailurePayloads(t *testing.T) {
	for _, raw := range []string{
		`broken`,
		`{"failure":null}`,
		`{"failure":{"code":"RAW_SQL","reason":"SELECT private-data"}}`,
		`{"failure":{"code":"IMPORT_INPUT_INVALID","reason":"SELECT private-data"}}`,
		`{"failure":{"code":"IMPORT_INPUT_INVALID","reason":"Excel 表头重复","row":-1}}`,
		`{"failure":{"code":"IMPORT_INPUT_INVALID","reason":"Excel 表头重复","row":"1"}}`,
	} {
		logs := safeExcelMatchJobLogs([]model.ExcelMatchJobLog{{Message: "已记录", DetailJSON: raw}})
		encoded, err := json.Marshal(logs)
		if err != nil || strings.Contains(string(encoded), `"failure":`) {
			t.Fatalf("invalid failure exposed: raw=%s response=%s error=%v", raw, encoded, err)
		}
	}
}

func TestExcelJobFailureRedactsMetadata(t *testing.T) {
	logs := safeExcelMatchJobLogs([]model.ExcelMatchJobLog{{
		Message: "导入失败", DetailJSON: `{"failure":{"code":"ORA-01400","reason":"Oracle 必填字段为空，请检查字段映射和单元格","file":"C:\\private\\orders.xlsx","sheet":"password=private-sheet","field":"ID","step_name":"token=private-step"}}`,
	}})
	encoded, err := json.Marshal(logs)
	if err != nil || !strings.Contains(string(encoded), `"code":"ORA-01400"`) || strings.Contains(string(encoded), "private") || !strings.Contains(string(encoded), `"file":"orders.xlsx"`) {
		t.Fatalf("unsafe metadata handling: %s error=%v", encoded, err)
	}
}
