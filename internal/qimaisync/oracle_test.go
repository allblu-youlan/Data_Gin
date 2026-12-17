package qimaisync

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

	"github.com/godror/godror"
)

// The driver records actual database/sql transaction boundaries without an Oracle server.
type oracleTestDB struct {
	events    []string
	exec      func(string, []driver.NamedValue) error
	query     func(string, []driver.NamedValue) ([][]driver.Value, error)
	commitErr error
	affected  func(string) int64
}
type oracleTestConnector struct{ db *oracleTestDB }

func (c oracleTestConnector) Connect(context.Context) (driver.Conn, error) {
	return &oracleTestConn{db: c.db}, nil
}
func (c oracleTestConnector) Driver() driver.Driver { return oracleTestDriver{} }

type oracleTestDriver struct{}

func (oracleTestDriver) Open(string) (driver.Conn, error) { return nil, errors.New("use connector") }

type oracleTestConn struct{ db *oracleTestDB }

func (c *oracleTestConn) Prepare(string) (driver.Stmt, error) {
	return nil, errors.New("unexpected prepare")
}
func (c *oracleTestConn) Close() error { return nil }
func (c *oracleTestConn) Begin() (driver.Tx, error) {
	c.db.events = append(c.db.events, "begin")
	return c, nil
}
func (c *oracleTestConn) BeginTx(context.Context, driver.TxOptions) (driver.Tx, error) {
	return c.Begin()
}
func (c *oracleTestConn) Commit() error {
	c.db.events = append(c.db.events, "commit")
	return c.db.commitErr
}
func (c *oracleTestConn) Rollback() error                          { c.db.events = append(c.db.events, "rollback"); return nil }
func (c *oracleTestConn) CheckNamedValue(*driver.NamedValue) error { return nil }
func (c *oracleTestConn) ExecContext(_ context.Context, query string, args []driver.NamedValue) (driver.Result, error) {
	c.db.events = append(c.db.events, query)
	if c.db.exec != nil {
		if err := c.db.exec(query, args); err != nil {
			return nil, err
		}
	}
	if c.db.affected != nil {
		return driver.RowsAffected(c.db.affected(query)), nil
	}
	return driver.RowsAffected(1), nil
}
func (c *oracleTestConn) QueryContext(_ context.Context, query string, args []driver.NamedValue) (driver.Rows, error) {
	c.db.events = append(c.db.events, query)
	if c.db.query == nil {
		return nil, fmt.Errorf("unexpected query: %s", query)
	}
	values, err := c.db.query(query, args)
	if err != nil {
		return nil, err
	}
	columns := []string{"value"}
	if len(values) > 0 {
		columns = make([]string, len(values[0]))
		for i := range columns {
			columns[i] = fmt.Sprint(i)
		}
	}
	return &oracleTestRows{columns: columns, values: values}, nil
}

type oracleTestRows struct {
	columns []string
	values  [][]driver.Value
}

func (r *oracleTestRows) Columns() []string { return r.columns }
func (r *oracleTestRows) Close() error      { return nil }
func (r *oracleTestRows) Next(dest []driver.Value) error {
	if len(r.values) == 0 {
		return io.EOF
	}
	copy(dest, r.values[0])
	r.values = r.values[1:]
	return nil
}
func newOracleTestStore(t *testing.T, state *oracleTestDB) *OracleStore {
	t.Helper()
	db := sql.OpenDB(oracleTestConnector{db: state})
	t.Cleanup(func() {
		if err := db.Close(); err != nil {
			t.Errorf("close fake db: %v", err)
		}
	})
	return NewOracleStore(db)
}
func oraclePublishFixture(query string, _ []driver.NamedValue) ([][]driver.Value, error) {
	switch {
	case strings.Contains(query, "SELECT STATUS"):
		return [][]driver.Value{{"RUNNING"}}, nil
	case strings.Contains(query, "COUNT(*)"):
		if strings.Contains(query, "HAVING") || strings.Contains(query, " IS NULL") {
			return [][]driver.Value{{int64(0)}}, nil
		}
		return [][]driver.Value{{int64(2)}}, nil
	default:
		return nil, fmt.Errorf("unexpected query: %s", query)
	}
}
func TestOraclePublishMergesBothTablesInOneCommit(t *testing.T) {
	state := &oracleTestDB{query: oraclePublishFixture}
	store := newOracleTestStore(t, state)
	tables := Tables()
	err := store.Publish(context.Background(), "run-1", map[string]int64{tables[0].Target: 2, tables[1].Target: 2})
	if err != nil {
		t.Fatal(err)
	}
	merges, commits, updates := 0, 0, 0
	for _, event := range state.events {
		if strings.HasPrefix(event, "MERGE INTO ") {
			merges++
			if strings.Contains(event, "IS_PUSHED") || strings.Contains(event, "PUSH_LOG_ID") {
				t.Fatalf("merge touched push metadata: %s", event)
			}
			matched, inserted, ok := strings.Cut(event, " WHEN NOT MATCHED THEN INSERT ")
			if !ok || strings.Contains(matched, "target.ID =") || strings.Contains(matched, "target.CREATED_AT =") {
				t.Fatalf("merge changed immutable audit columns: %s", event)
			}
			if !strings.Contains(matched, "target.UPDATED_AT = SYSTIMESTAMP") || !strings.Contains(matched, "target.SYNC_RUN_ID = source.RUN_ID") {
				t.Fatalf("merge omitted update audit fields: %s", event)
			}
			if strings.Contains(inserted, "(ID,") || strings.Contains(inserted, ", ID,") || strings.Contains(inserted, "CREATED_AT") || !strings.Contains(inserted, "SYNC_RUN_ID") || !strings.Contains(inserted, "source.RUN_ID") {
				t.Fatalf("merge did not use identity/defaults for insertion: %s", event)
			}
			if strings.Count(event, ":1") != 1 {
				t.Fatalf("merge repeated run id bind: %s", event)
			}
		}
		if event == "commit" {
			commits++
		}
		if strings.HasPrefix(event, "UPDATE QIMAI_SYNC_RUN") && strings.Contains(event, "SUCCESS") {
			updates++
		}
		if strings.Contains(event, "TRUNCATE") || strings.Contains(event, "DELETE FROM QIMAI_01_SALES_ORDER") {
			t.Fatalf("destructive publish: %s", event)
		}
	}
	if merges != 2 || commits != 1 || updates != 1 {
		t.Fatalf("merges=%d commits=%d success=%d events=%v", merges, commits, updates, state.events)
	}
}
func TestOraclePublishRollsBackWhenSecondMergeFails(t *testing.T) {
	state := &oracleTestDB{query: oraclePublishFixture}
	merges := 0
	state.exec = func(query string, _ []driver.NamedValue) error {
		if strings.HasPrefix(query, "MERGE INTO ") {
			merges++
			if merges == 2 {
				return errors.New("merge failed")
			}
		}
		return nil
	}
	store := newOracleTestStore(t, state)
	tables := Tables()
	if err := store.Publish(context.Background(), "run-2", map[string]int64{tables[0].Target: 2, tables[1].Target: 2}); err == nil {
		t.Fatal("wanted merge failure")
	}
	joined := strings.Join(state.events, "\n")
	if strings.Contains(joined, "\ncommit") || !strings.HasSuffix(joined, "rollback") || strings.Contains(joined, "SET STATUS = 'SUCCESS'") {
		t.Fatalf("partial publish: %s", joined)
	}
}
func TestOraclePublishRejectsIncompleteAndInvalidKeysBeforeMerge(t *testing.T) {
	for _, bad := range []string{"count", "null", "duplicate"} {
		t.Run(bad, func(t *testing.T) {
			state := &oracleTestDB{}
			state.query = func(query string, args []driver.NamedValue) ([][]driver.Value, error) {
				if strings.Contains(query, "COUNT(*)") {
					if bad == "null" && strings.Contains(query, " IS NULL") || bad == "duplicate" && strings.Contains(query, "HAVING") {
						return [][]driver.Value{{int64(1)}}, nil
					}
					if bad == "count" && !strings.Contains(query, "HAVING") && !strings.Contains(query, " IS NULL") {
						return [][]driver.Value{{int64(1)}}, nil
					}
				}
				return oraclePublishFixture(query, args)
			}
			store := newOracleTestStore(t, state)
			tables := Tables()
			if err := store.Publish(context.Background(), "invalid", map[string]int64{tables[0].Target: 2, tables[1].Target: 2}); err == nil {
				t.Fatal("invalid stage was published")
			}
			for _, event := range state.events {
				if strings.HasPrefix(event, "MERGE") || event == "commit" {
					t.Fatalf("published invalid stage: %v", state.events)
				}
			}
		})
	}
}
func TestOracleBatchPreservesDecimalNullAndLOBReader(t *testing.T) {
	table := Tables()[1]
	rows := make([][]any, 2)
	for i := range rows {
		rows[i] = make([]any, len(table.Columns))
	}
	var numberIndex, lobIndex int
	var timestampIndex int
	for i, col := range table.Columns {
		switch col.DataType {
		case "NUMBER":
			rows[0][i] = godror.Number("123456789012345678.12")
			numberIndex = i
		case "TIMESTAMP":
			rows[0][i] = time.Date(2026, 12, 16, 12, 30, 0, 123456789, time.UTC)
			timestampIndex = i
		case "NCLOB", "CLOB":
			rows[0][i] = godror.Lob{Reader: strings.NewReader("退款原因中文"), IsClob: true}
			lobIndex = i
		default:
			rows[0][i] = "value"
		}
	}
	state := &oracleTestDB{}
	state.exec = func(query string, args []driver.NamedValue) error {
		if !strings.HasPrefix(query, "INSERT INTO "+table.Stage) {
			t.Fatalf("batch wrote wrong table: %s", query)
		}
		values, ok := args[numberIndex+1].Value.([]godror.Number)
		if !ok || string(values[0]) != "123456789012345678.12" || values[1] != "" {
			t.Fatalf("number/null binding: %#v", args[numberIndex+1].Value)
		}
		timestamps, ok := args[timestampIndex+1].Value.([]time.Time)
		if !ok || timestamps[0].Nanosecond() != 123456789 || !timestamps[1].IsZero() {
			t.Fatalf("timestamp precision/null binding: %#v", args[timestampIndex+1].Value)
		}
		lobs, ok := args[lobIndex+1].Value.([]godror.Lob)
		if !ok || !lobs[1].IsClob || lobs[1].Reader != nil {
			t.Fatalf("lob/null binding: %#v", args[lobIndex+1].Value)
		}
		content, err := io.ReadAll(lobs[0].Reader)
		if err != nil || string(content) != "退款原因中文" {
			t.Fatalf("hash consumed lob: %q %v", content, err)
		}
		return nil
	}
	if err := newOracleTestStore(t, state).WriteBatch(context.Background(), "batch-run", table, rows); err != nil {
		t.Fatal(err)
	}
	if state.events[len(state.events)-1] != "commit" {
		t.Fatalf("batch not committed: %v", state.events)
	}
}
func TestOracleInitializeRejectsExistingIncompatibleTable(t *testing.T) {
	state := &oracleTestDB{query: func(query string, args []driver.NamedValue) ([][]driver.Value, error) {
		if strings.Contains(query, "user_tab_columns") {
			return [][]driver.Value{{"STORE_ID", "NUMBER", int64(0), int64(20), int64(0), "N"}}, nil
		}
		return nil, fmt.Errorf("unexpected query: %s", query)
	}}
	err := newOracleTestStore(t, state).Initialize(context.Background())
	if err == nil {
		t.Fatal("existing incompatible table accepted")
	}
	for _, event := range state.events {
		if strings.Contains(event, "CREATE TABLE") || strings.Contains(event, "DROP TABLE") {
			t.Fatalf("modified conflicting schema: %s", event)
		}
	}
}
func TestOracleFailRunKeepsCommittedSuccessAndSanitizesErrors(t *testing.T) {
	for _, status := range []string{"SUCCESS", "RUNNING"} {
		t.Run(status, func(t *testing.T) {
			state := &oracleTestDB{query: func(string, []driver.NamedValue) ([][]driver.Value, error) { return [][]driver.Value{{status}}, nil }}
			writes := 0
			state.exec = func(query string, args []driver.NamedValue) error {
				writes++
				for _, arg := range args {
					if strings.Contains(fmt.Sprint(arg.Value), "13812345678") || strings.Contains(fmt.Sprint(arg.Value), "secret") {
						t.Fatalf("raw error leaked: %#v", args)
					}
				}
				return nil
			}
			err := newOracleTestStore(t, state).FailRun(context.Background(), "failed", errors.New("13812345678 password=secret"))
			if err != nil {
				t.Fatal(err)
			}
			if status == "SUCCESS" && writes != 0 || status == "RUNNING" && writes != 1 {
				t.Fatalf("status %s writes=%d", status, writes)
			}
		})
	}
}

func TestOraclePublishActivatesDeliveryOnce(t *testing.T) {
	state := &oracleTestDB{query: oraclePublishFixture}
	store := newOracleTestStore(t, state)
	tables := Tables()
	counts := map[string]int64{tables[0].Target: 2, tables[1].Target: 2}
	// The first publish while disabled must leave both tables eligible for
	// the later cutover, even if the same sync has already run for months.
	if err := store.Publish(t.Context(), "disabled", counts); err != nil {
		t.Fatal(err)
	}
	for _, event := range state.events {
		if strings.Contains(event, "SET IS_PUSHED") || strings.HasPrefix(event, "INSERT INTO QIMAI_SYNC_RUN") {
			t.Fatalf("early cutover %s", event)
		}
	}
	state.events = nil
	store.deliveryEnabled = true
	haveMarker := false
	const audit = "UPDATE QIMAI_SYNC_RUN SET SALES_COUNT"
	auditWrites := 0
	state.exec = func(query string, args []driver.NamedValue) error {
		if strings.HasPrefix(query, audit) {
			auditWrites++
			if len(args) != 4 || args[0].Value != int64(51) || args[1].Value != int64(17) || args[2].Value != deliveryMarkerID || args[3].Value != deliveryMarkerStatus {
				t.Fatalf("incorrect archived counts or marker: %v", args)
			}
		}
		return nil
	}
	state.affected = func(query string) int64 {
		if strings.HasPrefix(query, "UPDATE "+tables[0].Target+" SET IS_PUSHED") {
			return 51
		}
		if strings.HasPrefix(query, "UPDATE "+tables[1].Target+" SET IS_PUSHED") {
			return 17
		}
		if strings.HasPrefix(query, "INSERT INTO QIMAI_SYNC_RUN") {
			if haveMarker {
				return 0
			}
			haveMarker = true
		}
		return 1
	}
	for _, runID := range []string{"cutover", "next"} {
		state.events = nil
		if err := store.Publish(t.Context(), runID, counts); err != nil {
			t.Fatal(err)
		}
		if state.events[len(state.events)-1] != "commit" {
			t.Fatal(state.events)
		}
		joined := strings.Join(state.events, "\n")
		if auditWrites != 1 || strings.Contains(joined, audit) != (runID == "cutover") {
			t.Fatalf("unexpected baseline audit for %s: %s", runID, joined)
		}
		for _, table := range tables {
			if strings.Contains(joined, "UPDATE "+table.Target+" SET IS_PUSHED = 2") != (runID == "cutover") {
				t.Fatalf("archive %s %s: %s", runID, table.Target, joined)
			}
		}
	}
}

func TestArchiveFailureRollsBackPublishAndMarker(t *testing.T) {
	for _, failAt := range []string{"UPDATE QIMAI_05_REFUND_ORDER SET IS_PUSHED", "UPDATE QIMAI_SYNC_RUN SET SALES_COUNT"} {
		t.Run(failAt, func(t *testing.T) {
			state := &oracleTestDB{query: oraclePublishFixture, exec: func(query string, _ []driver.NamedValue) error {
				if strings.HasPrefix(query, failAt) {
					return errors.New("archive failed")
				}
				return nil
			}}
			store := newOracleTestStore(t, state)
			store.deliveryEnabled = true
			tables := Tables()
			err := store.Publish(t.Context(), "failed-cutover", map[string]int64{tables[0].Target: 2, tables[1].Target: 2})
			if err == nil || state.events[len(state.events)-1] != "rollback" || strings.Contains(strings.Join(state.events, "\n"), "SET STATUS = 'SUCCESS'") {
				t.Fatalf("err=%v events=%v", err, state.events)
			}
		})
	}
}
