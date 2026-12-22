package reportoracle

import (
	"context"
	"database/sql/driver"
	"errors"
	"reflect"
	"regexp"
	"strconv"
	"strings"
	"testing"
	"time"
)

func TestTmallFailureDiagnosticsPreserveCauseAndSeparateQueryFromRead(t *testing.T) {
	for _, phase := range []string{"query", "read"} {
		t.Run(phase, func(t *testing.T) {
			cause := errors.New("fake Oracle failure")
			rows := tmallTestRows(TmallOrders)
			rows.nextErr = cause
			adapter := newBojunQueryTestAdapter(t, func(context.Context, string, []driver.NamedValue) (driver.Rows, error) {
				if phase == "query" {
					return nil, cause
				}
				return rows, nil
			})
			adapter.db.SetMaxOpenConns(3)
			result, err := adapter.QueryTmall(t.Context(), TmallOrders, tmallDiagnosticQuery())
			if !errors.Is(err, cause) || result != nil {
				t.Fatalf("result=%v error=%v", result, err)
			}
			if !strings.HasPrefix(err.Error(), phase+" tmall orders: ") {
				t.Fatalf("lost existing error prefix: %v", err)
			}
			for key, want := range map[string]string{
				"phase": phase, "deadline_remaining_ms": "none", "oracle_pool_metrics_scope": "pool_global",
				"oracle_pool_max_open": "3", "oracle_pool_open": "1", "oracle_pool_in_use": "0", "oracle_pool_idle": "1",
				"oracle_pool_wait_count_delta": "0", "oracle_pool_wait_duration_delta_ms": "0",
			} {
				if got := tmallDiagnosticField(t, err, key); got != want {
					t.Errorf("%s=%s want=%s; error=%v", key, got, want, err)
				}
			}
			if tmallDiagnosticInt(t, err, "elapsed_ms") < 0 {
				t.Fatalf("negative elapsed: %v", err)
			}
			for _, private := range []string{"hidden-order-value", "SELECT ", "DWD_TF_TM_ORDERS"} {
				if strings.Contains(err.Error(), private) {
					t.Errorf("diagnostics include query data %q: %v", private, err)
				}
			}
			if phase == "read" && !rows.closed {
				t.Fatal("read failure left rows open")
			}
		})
	}
}

func TestTmallFailureDiagnosticsDistinguishPoolWaitFromDriverTimeout(t *testing.T) {
	for _, blockedPool := range []bool{false, true} {
		name := "driver timeout"
		if blockedPool {
			name = "pool exhausted"
		}
		t.Run(name, func(t *testing.T) {
			queryCalls := 0
			adapter := newBojunQueryTestAdapter(t, func(ctx context.Context, _ string, _ []driver.NamedValue) (driver.Rows, error) {
				queryCalls++
				<-ctx.Done()
				return nil, ctx.Err()
			})
			adapter.db.SetMaxOpenConns(1)
			if blockedPool {
				// Hold the fake pool's sole connection; no external database is used.
				conn, err := adapter.db.Conn(t.Context())
				if err != nil {
					t.Fatal(err)
				}
				t.Cleanup(func() {
					if err := conn.Close(); err != nil {
						t.Error(err)
					}
				})
				// Seed the pool's cumulative counters so the test rejects reporting
				// lifetime totals as the current observation window's wait delta.
				seed, cancel := context.WithTimeout(t.Context(), 10*time.Millisecond)
				_, err = adapter.db.Conn(seed)
				cancel()
				if !errors.Is(err, context.DeadlineExceeded) {
					t.Fatalf("seed pool wait: %v", err)
				}
			}
			ctx, cancel := context.WithTimeout(t.Context(), 30*time.Millisecond)
			defer cancel()
			_, err := adapter.QueryTmall(ctx, TmallOrders, tmallDiagnosticQuery())
			if !errors.Is(err, context.DeadlineExceeded) {
				t.Fatalf("deadline cause lost: %v", err)
			}
			if tmallDiagnosticField(t, err, "phase") != "query" || tmallDiagnosticField(t, err, "oracle_pool_metrics_scope") != "pool_global" {
				t.Fatalf("missing query/pool scope: %v", err)
			}
			if tmallDiagnosticInt(t, err, "elapsed_ms") < 1 || tmallDiagnosticInt(t, err, "deadline_remaining_ms") > 0 {
				t.Fatalf("incorrect timing diagnostics: %v", err)
			}
			if blockedPool {
				if queryCalls != 0 || tmallDiagnosticInt(t, err, "oracle_pool_wait_count_delta") != 1 ||
					tmallDiagnosticInt(t, err, "oracle_pool_wait_duration_delta_ms") < 1 ||
					tmallDiagnosticInt(t, err, "oracle_pool_in_use") != 1 || tmallDiagnosticInt(t, err, "oracle_pool_idle") != 0 {
					t.Fatalf("pool wait not identified: calls=%d error=%v", queryCalls, err)
				}
			} else if queryCalls != 1 || tmallDiagnosticInt(t, err, "oracle_pool_wait_count_delta") != 0 {
				t.Fatalf("driver timeout incorrectly reported as pool wait: calls=%d error=%v", queryCalls, err)
			}
		})
	}
}

func TestTmallDiagnosticsLeaveSuccessfulResultsUnchanged(t *testing.T) {
	values := make([]driver.Value, len(TmallColumns(TmallOrders)))
	for i, column := range TmallColumns(TmallOrders) {
		switch column.Name {
		case "TID":
			values[i] = "00123"
		case "PAYMENT":
			values[i] = "123456789.12345678"
		}
	}
	rows := tmallTestRows(TmallOrders, values)
	adapter := newBojunQueryTestAdapter(t, func(context.Context, string, []driver.NamedValue) (driver.Rows, error) {
		return rows, nil
	})
	got, err := adapter.QueryTmall(t.Context(), TmallOrders, tmallDiagnosticQuery())
	if err != nil {
		t.Fatal(err)
	}
	want := TmallRow{}
	for i, column := range TmallColumns(TmallOrders) {
		want[column.Name] = wantOpenColumnValue(column.DataType, values[i])
	}
	if !reflect.DeepEqual(got, []TmallRow{want}) || !rows.closed {
		t.Fatalf("successful result changed or rows left open: rows=%v closed=%v", got, rows.closed)
	}
}

func tmallDiagnosticQuery() TmallQuery {
	return TmallQuery{StartTime: "2026-12-21 00:00:00", EndTime: "2026-12-22 00:00:00", PageSize: 1,
		Filters: map[string]string{"TID": "hidden-order-value"}}
}

func tmallDiagnosticField(t *testing.T, err error, key string) string {
	t.Helper()
	match := regexp.MustCompile(`(?:^|[ ;])` + regexp.QuoteMeta(key) + `=([^ ;]+)`).FindStringSubmatch(err.Error())
	if len(match) != 2 {
		t.Fatalf("missing %s in %v", key, err)
	}
	return match[1]
}

func tmallDiagnosticInt(t *testing.T, err error, key string) int64 {
	t.Helper()
	value, parseErr := strconv.ParseInt(tmallDiagnosticField(t, err, key), 10, 64)
	if parseErr != nil {
		t.Fatalf("invalid %s in %v: %v", key, err, parseErr)
	}
	return value
}
