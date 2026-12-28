package data_svc

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"strings"
	"testing"
	"unicode/utf8"

	"gin-biz-web-api/model"
	"gin-biz-web-api/pkg/database"
	"go.uber.org/zap"
	"go.uber.org/zap/zaptest/observer"
	"gorm.io/gorm"
)

func TestExcelWorkflowFailurePersistsDiagnosticAfterCancellation(t *testing.T) {
	service, state := oracleImportStateGuardService(t)
	var savedMessage string
	if err := database.DB.Callback().Update().After("gorm:update").Register("test:workflow_failure_state", func(tx *gorm.DB) {
		tx.RowsAffected = 1
		if values, ok := tx.Statement.Dest.(map[string]interface{}); ok {
			if message, ok := values["error_message"].(string); ok {
				savedMessage = message
				if len(state.logs) != 1 || !strings.Contains(state.logs[0].DetailJSON, `"failure"`) {
					t.Error("failed status published before diagnostic log was persisted")
				}
			}
		}
	}); err != nil {
		t.Fatal(err)
	}
	err := service.processExcelWorkflowJob(t.Context(), &model.ExcelMatchJob{BaseModel: model.BaseModel{ID: 17}, ConfigJSON: "{invalid"})
	if err == nil || savedMessage == "" || len(state.logs) != 1 {
		t.Fatalf("failure not persisted: message=%q logs=%+v error=%v", savedMessage, state.logs, err)
	}
	if state.logContextErr != nil {
		t.Fatalf("failure audit used canceled worker context: %v", state.logContextErr)
	}
	for _, want := range []string{`"failure"`, `"job_id":17`, `"error_type"`} {
		if !strings.Contains(state.logs[0].DetailJSON, want) {
			t.Errorf("persisted diagnostic %s missing %s", state.logs[0].DetailJSON, want)
		}
	}
	if state.logs[0].Message != savedMessage {
		t.Fatalf("log and task reasons differ: log=%s task=%s", state.logs[0].Message, savedMessage)
	}
}

func TestExcelJobFailureLogIsBoundedAndPersistenceFailureIsVisible(t *testing.T) {
	service, state := oracleImportStateGuardService(t)
	service.logJob(t.Context(), 17, "error", strings.Repeat("失败详情", 100), map[string]interface{}{"failure": map[string]interface{}{"code": "ORA-01400"}})
	if len(state.logs) != 1 || utf8.RuneCountInString(state.logs[0].Message) > 255 || !strings.Contains(state.logs[0].DetailJSON, "ORA-01400") {
		t.Fatalf("invalid bounded log: %+v", state.logs)
	}
	core, observed := observer.New(zap.WarnLevel)
	restore := zap.ReplaceGlobals(zap.New(core))
	defer restore()
	if err := database.DB.Callback().Create().After("gorm:create").Register("test:workflow_log_write_failed", func(tx *gorm.DB) { tx.AddError(errors.New("database unavailable")) }); err != nil {
		t.Fatal(err)
	}
	service.logJob(t.Context(), 17, "error", "已知失败原因", nil)
	if observed.FilterMessage("Excel job log could not be recorded").Len() != 1 {
		t.Fatal("log persistence error was silently discarded")
	}
}

func TestExcelWorkflowFailureKeepsOracleColumnAndBatchLocation(t *testing.T) {
	path := oracleImportTestFile(t, [][]interface{}{{"说明"}, {"订单号", "金额"}, {"A", "10"}, {"B", "20"}})
	cause := fakeReportOracleError{code: 1400, message: `ORA-01400: cannot insert NULL into ("YL_DBS"."PRIVATE_TABLE"."INSERT_DATE") password=secret`}
	state := &oracleOperationsTestState{writeError: cause}
	db := sql.OpenDB(oracleOperationsTestConnector{state: state})
	defer db.Close()
	_, err := executeOracleExcelImportOnConnection(t.Context(), oracleOperationsFakeConnection{db: db, columns: oracleImportTestColumns()}, path, oracleImportTestConfig())
	message := safeExcelWorkflowFailureMessage(err)
	for _, want := range []string{"ORA-01400", "INSERT_DATE", "第 3 行", "第 4 行"} {
		if !strings.Contains(message, want) {
			t.Errorf("message %s missing %s", message, want)
		}
	}
	if strings.Contains(message, "PRIVATE_TABLE") || strings.Contains(message, "secret") {
		t.Fatalf("unsafe cause copied: %s", message)
	}
	if !errors.Is(err, cause) {
		t.Fatalf("original error chain lost: %v", err)
	}
}

func TestExcelWorkflowFailureIdentifiesInvalidCellWithoutValue(t *testing.T) {
	path := oracleImportWorkbook(t, "source_001.xlsx", oracleImportSheetFixture{name: "Sheet1", rows: [][]interface{}{{"订单号", "金额"}, {"A", "private-cell-value"}}})
	config := oracleImportTestConfig()
	config.HeaderRow = 1
	state := &oracleOperationsTestState{}
	db := sql.OpenDB(oracleOperationsTestConnector{state: state})
	defer db.Close()
	_, cause := executeOracleExcelImportOnConnection(t.Context(), oracleOperationsFakeConnection{db: db, columns: oracleImportTestColumns()}, path, config)
	message := safeExcelWorkflowFailureMessage(cause)
	for _, want := range []string{"source_001.xlsx", "Sheet1", "第 2 行", "AMOUNT", "格式"} {
		if !strings.Contains(message, want) {
			t.Errorf("diagnostic %q missing %q", message, want)
		}
	}
	if strings.Contains(message, "private-cell-value") {
		t.Fatalf("exposed cell contents: %s", message)
	}
}

func TestExcelWorkflowFailureIdentifiesMissingImportHeader(t *testing.T) {
	path := oracleImportWorkbook(t, "source_001.xlsx", oracleImportSheetFixture{name: "Sheet1", rows: [][]interface{}{{"订单号"}, {"A"}}})
	config := oracleImportTestConfig()
	config.HeaderRow = 1
	config.SheetName = "Sheet1"
	_, cause := readOracleExcelImportLocated(t.Context(), path, config, oracleImportTestColumns(), nil)
	message := safeExcelWorkflowFailureMessage(cause)
	for _, want := range []string{"source_001.xlsx", "Sheet1", "金额", "缺少表头"} {
		if !strings.Contains(message, want) {
			t.Errorf("diagnostic %q missing %q", message, want)
		}
	}
}

func TestExcelWorkflowFailureIdentifiesDuplicateImportDateHeader(t *testing.T) {
	path := oracleImportWorkbook(t, "source_001.xlsx", oracleImportSheetFixture{name: "Sheet1", rows: [][]interface{}{{"日期", "日期"}, {"2025-01-01", "2025-01-01"}}})
	config := OracleExcelImportConfig{SheetName: "Sheet1", HeaderRow: 1, AllSheets: true, Mappings: []OracleExcelImportMapping{{ExcelColumn: "日期", Field: "YMD_DATE"}}}
	_, err := readOracleExcelImportLocated(t.Context(), path, config, nil, nil)
	message := safeExcelWorkflowFailureMessage(err)
	for _, want := range []string{"Excel 表头重复", "日期", "source_001.xlsx", "Sheet1", "第 1 行"} {
		if !strings.Contains(message, want) {
			t.Errorf("message %q missing %q", message, want)
		}
	}
	detail := excelWorkflowFailureDetail(err)
	if detail["header"] != "日期" || detail["stage"] != "header" {
		t.Fatalf("duplicate header diagnostic lost: %+v", detail)
	}
	if strings.Contains(message, "2025-01-01") {
		t.Fatalf("diagnostic contains cell contents: %s", message)
	}
}

func TestExcelWorkflowFailureReportsStepAndOracleCause(t *testing.T) {
	for _, test := range []struct {
		code   int
		reason string
	}{{1, "唯一"}, {1400, "必填"}, {1722, "数值"}, {12899, "长度"}, {1017, "认证"}} {
		cause := fakeReportOracleError{code: test.code, message: `private SQL password=secret`}
		_, err := runExcelWorkflow(context.Background(), workflowTestConfig(), "upload.xlsx", func(context.Context, int, ExcelWorkflowStep, string) (string, error) { return "", cause }, func(int) error { return nil })
		message := safeExcelWorkflowFailureMessage(err)
		for _, want := range []string{"第 1 步", "匹配", fmt.Sprintf("ORA-%05d", test.code), test.reason} {
			if !strings.Contains(message, want) {
				t.Errorf("diagnostic %q missing %q", message, want)
			}
		}
		if strings.Contains(message, "secret") || strings.Contains(message, "private SQL") {
			t.Fatalf("unsafe diagnostic: %s", message)
		}
	}
}

func TestExcelWorkflowReportsOracleCapacityFailureSafely(t *testing.T) {
	for _, code := range []int{1653, 1654, 1658, 1692} {
		t.Run(fmt.Sprint(code), func(t *testing.T) {
			cause := fakeReportOracleError{code: code, message: "private_table password=secret-value"}
			message := safeExcelWorkflowFailureMessage(fmt.Errorf("第 1 步失败: %w", cause))
			for _, want := range []string{fmt.Sprintf("ORA-%05d", code), "表空间", "管理员", "后续步骤已停止"} {
				if !strings.Contains(message, want) {
					t.Fatalf("message %q missing %q", message, want)
				}
			}
			for _, private := range []string{"private_table", "secret-value", "password"} {
				if strings.Contains(message, private) {
					t.Fatalf("message leaks private diagnostic: %s", message)
				}
			}
		})
	}
}

func TestExcelWorkflowKeepsUnknownFailurePrivate(t *testing.T) {
	for _, cause := range []error{nil, errors.New("ORA-01658: password=secret-value")} {
		message := safeExcelWorkflowFailureMessage(cause)
		if !strings.Contains(message, "UNCLASSIFIED") || strings.Contains(message, "secret-value") || strings.Contains(message, "ORA-01658") {
			t.Fatalf("unknown failure message = %q", message)
		}
	}
}
