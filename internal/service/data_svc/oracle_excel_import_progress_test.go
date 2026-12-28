package data_svc

import (
	"database/sql"
	"errors"
	"fmt"
	"strings"
	"testing"
)

func TestOracleExcelImportProgressStreamsAndCommitsAllFiles(t *testing.T) {
	rows := [][]interface{}{{"订单号", "金额"}, {"", ""}}
	for index := 0; index < 1001; index++ {
		rows = append(rows, []interface{}{fmt.Sprintf("ORDER_%d", index), "10"})
	}
	first := oracleImportWorkbook(t, "first.xlsx", oracleImportSheetFixture{name: "订单", rows: rows})
	second := oracleImportWorkbook(t, "second.xlsx", oracleImportSheetFixture{name: "店铺A", rows: [][]interface{}{{"订单号", "金额"}, {"A", "20"}}}, oracleImportSheetFixture{name: "店铺B", rows: [][]interface{}{{"订单号", "金额"}, {"B", "30"}}})
	for _, fail := range []bool{false, true} {
		t.Run(fmt.Sprintf("second_batch_fails_%t", fail), func(t *testing.T) {
			state := &oracleOperationsTestState{}
			if fail {
				state.writeError, state.writeErrorAt = errors.New("Oracle batch rejected"), 2
			}
			db := sql.OpenDB(oracleOperationsTestConnector{state: state})
			defer db.Close()
			var events []OracleExcelImportProgress
			count, err := executeOracleExcelImportFilesWithProgressOnConnection(t.Context(), oracleOperationsFakeConnection{db: db, columns: oracleImportFilesColumns()}, []string{first, second}, oracleImportFilesConfig(), oracleImportTestIdentifier, func(progress OracleExcelImportProgress) {
				events = append(events, progress)
				if progress.Stage == "completed" && state.commits != 1 {
					t.Fatal("success was published before Oracle committed")
				}
				if progress.Stage == "failed" && state.rollbacks != 1 {
					t.Fatal("failure was published before Oracle rolled back")
				}
			})
			if (err != nil) != fail || len(events) < 3 {
				t.Fatalf("count=%d events=%+v error=%v", count, events, err)
			}
			if events[0].Stage != "importing" || events[0].TotalKnown || events[0].FileIndex != 1 {
				t.Fatalf("import must start at the first file without pre-counting: %+v", events[0])
			}
			intermediate, committing := false, false
			for _, progress := range events {
				switch progress.Stage {
				case "counting":
					t.Fatalf("import scanned the workbook before writing: %+v", progress)
				case "importing":
					if progress.TotalKnown || progress.Identifier != "42" {
						t.Fatalf("progress reported an early total or wrong identifier: %+v", progress)
					}
					intermediate = intermediate || progress.ProcessedRows == 1000
				case "committing":
					if !progress.TotalKnown || progress.TotalRows != 1003 {
						t.Fatalf("commit did not report the final row count: %+v", progress)
					}
					committing = true
				}
			}
			last := events[len(events)-1]
			if !intermediate || last.FileIndex != 2 || last.FileName != "second.xlsx" || last.SheetName != "店铺B" {
				t.Fatalf("progress lost intermediate count or source location: %+v", events)
			}
			if fail {
				if count != 0 || last.Stage != "failed" || last.ProcessedRows != 1000 || committing || state.commits != 0 {
					t.Fatalf("failed batch reported successful rows: count=%d last=%+v", count, last)
				}
			} else if count != 1003 || !committing || last.Stage != "completed" || last.ProcessedRows != 1003 || last.TotalRows != 1003 {
				t.Fatalf("final progress did not match committed rows: count=%d last=%+v", count, last)
			}
		})
	}
}

func TestOracleExcelImportProgressMessageUsesWrittenRowsUntilTotalIsKnown(t *testing.T) {
	message := oracleExcelImportProgressMessage(OracleExcelImportProgress{
		Stage: "importing", ProcessedRows: 1000, FileIndex: 1, FileCount: 3,
	})
	if !strings.Contains(message, "已写入 1000 行") || !strings.Contains(message, "文件 1/3") {
		t.Fatalf("progress used an unknown total as a row count: %s", message)
	}
}

func TestOracleExcelImportProgressCompletesEmptySheet(t *testing.T) {
	path := oracleImportWorkbook(t, "empty.xlsx", oracleImportSheetFixture{name: "Sheet1", rows: [][]interface{}{{"订单号", "金额"}, {"", ""}}})
	state := &oracleOperationsTestState{}
	db := sql.OpenDB(oracleOperationsTestConnector{state: state})
	defer db.Close()
	var last OracleExcelImportProgress
	count, err := executeOracleExcelImportFilesWithProgressOnConnection(t.Context(), oracleOperationsFakeConnection{db: db, columns: oracleImportFilesColumns()}, []string{path}, oracleImportFilesConfig(), oracleImportTestIdentifier, func(progress OracleExcelImportProgress) { last = progress })
	if err != nil || count != 0 || state.commits != 1 || last.Stage != "completed" || !last.TotalKnown || last.TotalRows != 0 || last.ProcessedRows != 0 {
		t.Fatalf("empty import progress=%+v count=%d error=%v", last, count, err)
	}
}
