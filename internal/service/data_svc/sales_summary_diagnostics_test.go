package data_svc

import (
	"context"
	"database/sql"
	"database/sql/driver"
	"errors"
	"fmt"
	"io"
	"strings"
	"testing"
	"time"

	"gin-biz-web-api/model"
	"gorm.io/driver/mysql"
	"gorm.io/gorm"
	"gorm.io/gorm/logger"
)

func TestSalesSummaryReadPushedOrdersFailureDiagnostics(t *testing.T) {
	cause := context.DeadlineExceeded
	for _, test := range []struct {
		name          string
		queryErr      error
		rowCount      int
		iterationErr  error
		failVisit     int
		wantStage     string
		wantProcessed int
	}{
		{name: "query timeout", queryErr: cause, wantStage: "query"},
		{name: "stream timeout after two orders", rowCount: 2, iterationErr: cause, wantStage: "iterate", wantProcessed: 2},
		{name: "aggregation fails on second order", rowCount: 3, failVisit: 2, wantStage: "aggregate", wantProcessed: 1},
		{name: "successful stream", rowCount: 3, wantProcessed: 3},
	} {
		t.Run(test.name, func(t *testing.T) {
			rows := &salesSummaryDiagnosticRows{remaining: test.rowCount, terminalErr: test.iterationErr}
			sqlDB := sql.OpenDB(salesSummaryDiagnosticConnector{rows: rows, err: test.queryErr})
			t.Cleanup(func() { _ = sqlDB.Close() })
			db, err := gorm.Open(mysql.New(mysql.Config{Conn: sqlDB, SkipInitializeWithVersion: true}),
				&gorm.Config{DisableAutomaticPing: true, Logger: logger.Default.LogMode(logger.Silent)})
			if err != nil {
				t.Fatal(err)
			}
			store := &salesSummaryDBStore{db: db}
			visited := 0
			err = store.ReadPushedOrders(t.Context(), "ABCN001A003", 20261101, 20261130, func(model.BojunRetailOrder) error {
				visited++
				if visited == test.failVisit {
					return cause
				}
				return nil
			})
			if test.wantStage == "" {
				if err != nil || visited != test.wantProcessed {
					t.Fatalf("successful stream changed: visits=%d error=%v", visited, err)
				}
			} else {
				if !errors.Is(err, cause) {
					t.Fatalf("lost database/visitor cause: %v", err)
				}
				for _, diagnostic := range []string{
					`mall_code="ABCN001A003"`, "start=20261101", "end=20261130",
					"stage=" + test.wantStage, fmt.Sprintf("processed_rows=%d", test.wantProcessed),
				} {
					if !strings.Contains(err.Error(), diagnostic) {
						t.Errorf("missing %s in %v", diagnostic, err)
					}
				}
				if strings.Contains(err.Error(), "SELECT") || strings.Contains(err.Error(), "delivery_logs") {
					t.Errorf("diagnostic exposed SQL: %v", err)
				}
			}
			if test.queryErr == nil && !rows.closed {
				t.Fatal("result stream was not closed")
			}
		})
	}
}

func TestSalesSummaryQueryPreservesDatabaseCause(t *testing.T) {
	cause := context.DeadlineExceeded
	service := &SalesSummaryService{routes: bojunPageTestSkipConfig{},
		store:     &fakeSalesSummaryStore{orderErr: fmt.Errorf("query diagnostic: %w", cause)},
		mallScope: &fakeBusinessOverviewMallScope{allowed: []string{"ABCN001A003"}}, now: time.Now,
	}
	result, err := service.Query(t.Context(), 17, "ABCN001A003", "2026-11-01", "2026-11-30")
	if result != nil || !errors.Is(err, ErrSalesSummaryUnavailable) || !errors.Is(err, cause) {
		t.Fatalf("service lost failure classification or database cause: result=%+v error=%v", result, err)
	}
}

type salesSummaryDiagnosticConnector struct {
	rows *salesSummaryDiagnosticRows
	err  error
}

func (connector salesSummaryDiagnosticConnector) Connect(context.Context) (driver.Conn, error) {
	return salesSummaryDiagnosticConn{connector}, nil
}

func (salesSummaryDiagnosticConnector) Driver() driver.Driver { return salesSummaryDiagnosticDriver{} }

type salesSummaryDiagnosticDriver struct{}

func (salesSummaryDiagnosticDriver) Open(string) (driver.Conn, error) {
	return nil, errors.New("use connector")
}

type salesSummaryDiagnosticConn struct {
	salesSummaryDiagnosticConnector
}

func (salesSummaryDiagnosticConn) Prepare(string) (driver.Stmt, error) {
	return nil, errors.New("unexpected prepare")
}
func (salesSummaryDiagnosticConn) Begin() (driver.Tx, error) {
	return nil, errors.New("unexpected transaction")
}
func (salesSummaryDiagnosticConn) Close() error { return nil }
func (conn salesSummaryDiagnosticConn) QueryContext(context.Context, string, []driver.NamedValue) (driver.Rows, error) {
	return conn.rows, conn.err
}

type salesSummaryDiagnosticRows struct {
	remaining   int
	terminalErr error
	closed      bool
}

func (*salesSummaryDiagnosticRows) Columns() []string {
	return []string{"docno", "oracle_retail_id", "order_type_code", "push_amount", "tot_amt_actual", "tot_qty", "items_json"}
}
func (rows *salesSummaryDiagnosticRows) Close() error {
	rows.closed = true
	return nil
}
func (rows *salesSummaryDiagnosticRows) Next(dest []driver.Value) error {
	if rows.remaining == 0 {
		if rows.terminalErr != nil {
			return rows.terminalErr
		}
		return io.EOF
	}
	rows.remaining--
	copy(dest, []driver.Value{"order", nil, "CMR", float64(80), float64(80), int64(2), ""})
	return nil
}
