package qimaisync

import (
	"context"
	"crypto/sha256"
	"database/sql"
	"encoding/hex"
	"errors"
	"fmt"
	"io"
	"strconv"
	"strings"
	"time"

	"gin-biz-web-api/internal/reportoracle"

	"github.com/godror/godror"
)

// OracleClient is implemented by the shared Oracle adapter and by database/sql.
type OracleClient interface {
	BeginTx(context.Context, *sql.TxOptions) (*sql.Tx, error)
	Close() error
}

type OracleStore struct {
	client          OracleClient
	deliveryEnabled bool
}

func NewOracleStore(client OracleClient) *OracleStore { return &OracleStore{client: client} }

func OpenOracleStore(ctx context.Context, cfg reportoracle.Config) (*OracleStore, error) {
	adapter, err := reportoracle.Open(ctx, cfg)
	if err != nil {
		return nil, oracleError("open qimai oracle", err)
	}
	return NewOracleStore(adapter), nil
}

func (s *OracleStore) Close() error {
	if s == nil || s.client == nil {
		return nil
	}
	if err := s.client.Close(); err != nil {
		return oracleError("close qimai oracle", err)
	}
	return nil
}

func (s *OracleStore) begin(ctx context.Context) (*sql.Tx, error) {
	if s == nil || s.client == nil {
		return nil, errors.New("qimai oracle client is unavailable")
	}
	tx, err := s.client.BeginTx(ctx, nil)
	if err != nil {
		return nil, oracleError("begin qimai oracle transaction", err)
	}
	return tx, nil
}

func (s *OracleStore) StartRun(ctx context.Context, runID string) error {
	if err := validateOracleRunID(runID); err != nil {
		return err
	}
	tx, err := s.begin(ctx)
	if err != nil {
		return err
	}
	defer tx.Rollback()
	_, err = tx.ExecContext(ctx, `INSERT INTO QIMAI_SYNC_RUN (RUN_ID, STATUS, STARTED_AT) VALUES (:1, 'RUNNING', SYSTIMESTAMP)`, runID)
	if err != nil {
		return oracleError("start qimai sync run", err)
	}
	if err := tx.Commit(); err != nil {
		return oracleError("commit qimai sync run", err)
	}
	return nil
}

func (s *OracleStore) WriteBatch(ctx context.Context, runID string, supplied Table, rows [][]any) error {
	if err := validateOracleRunID(runID); err != nil {
		return err
	}
	table, err := oracleCanonicalTable(supplied.Target)
	if err != nil {
		return err
	}
	if len(rows) == 0 {
		return nil
	}
	arguments, err := oracleBatchArguments(runID, table, rows)
	if err != nil {
		return err
	}
	names := []string{"RUN_ID"}
	for _, column := range table.Columns {
		names = append(names, column.Target)
	}
	names = append(names, "ROW_HASH")
	binds := make([]string, len(names))
	for i := range binds {
		binds[i] = ":" + strconv.Itoa(i+1)
	}
	// All identifiers come from Tables(), never from runtime connection configuration.
	statement := "INSERT INTO " + table.Stage + " (" + strings.Join(names, ", ") + ") VALUES (" + strings.Join(binds, ", ") + ")"
	tx, err := s.begin(ctx)
	if err != nil {
		return err
	}
	defer tx.Rollback()
	if _, err := tx.ExecContext(ctx, statement, arguments...); err != nil {
		return oracleError("write qimai stage batch", err)
	}
	if err := tx.Commit(); err != nil {
		return oracleError("commit qimai stage batch", err)
	}
	return nil
}

func (s *OracleStore) Publish(ctx context.Context, runID string, counts map[string]int64) error {
	if err := validateOracleRunID(runID); err != nil {
		return err
	}
	tables := Tables()
	for _, table := range tables {
		if count, ok := counts[table.Target]; !ok || count < 0 {
			return errors.New("qimai publish requires both source row counts")
		}
	}
	tx, err := s.begin(ctx)
	if err != nil {
		return err
	}
	defer tx.Rollback()
	var status string
	if err := tx.QueryRowContext(ctx, `SELECT STATUS FROM QIMAI_SYNC_RUN WHERE RUN_ID = :1 FOR UPDATE`, runID).Scan(&status); err != nil {
		return oracleError("lock qimai sync run", err)
	}
	if status == "SUCCESS" {
		return nil
	}
	if status != "RUNNING" {
		return errors.New("qimai sync run is not running")
	}
	// Validate both complete stages before changing either business table.
	for _, table := range tables {
		if err := oracleValidateStage(ctx, tx, runID, table, counts[table.Target]); err != nil {
			return err
		}
	}
	for _, table := range tables {
		if _, err := tx.ExecContext(ctx, oracleMergeSQL(table), runID); err != nil {
			return oracleError("merge qimai "+table.Target, err)
		}
	}
	if s.deliveryEnabled {
		if err := archiveInitialDelivery(ctx, tx, tables); err != nil {
			return err
		}
	}
	result, err := tx.ExecContext(ctx, `UPDATE QIMAI_SYNC_RUN SET STATUS = 'SUCCESS', FINISHED_AT = SYSTIMESTAMP, PUBLISHED_AT = SYSTIMESTAMP, SALES_COUNT = :1, REFUND_COUNT = :2, ERROR_SUMMARY = NULL WHERE RUN_ID = :3 AND STATUS = 'RUNNING'`, counts[tables[0].Target], counts[tables[1].Target], runID)
	if err != nil {
		return oracleError("mark qimai publish success", err)
	}
	if affected, err := result.RowsAffected(); err != nil || affected != 1 {
		return errors.New("qimai publish status update did not affect one run")
	}
	if err := tx.Commit(); err != nil {
		// The SUCCESS marker is committed with both MERGEs, so a lost COMMIT response
		// can be resolved without replaying or changing an already successful run.
		if current, lookupErr := s.runStatus(ctx, runID); lookupErr == nil && current == "SUCCESS" {
			return nil
		}
		return oracleError("commit qimai publish", err)
	}
	return nil
}

// The marker has a reserved key and status, so normal sync history cleanup
// never removes it. Both MERGEs, both flag updates and the marker commit together.
const deliveryMarkerID = "QIMAI_DELIVERY_BASELINE"
const deliveryMarkerStatus = "DELIVERY_READY"

func archiveInitialDelivery(ctx context.Context, tx *sql.Tx, tables []Table) error {
	result, err := tx.ExecContext(ctx, `INSERT INTO QIMAI_SYNC_RUN (RUN_ID, STATUS, STARTED_AT, FINISHED_AT, PUBLISHED_AT)
SELECT :1, :2, SYSTIMESTAMP, SYSTIMESTAMP, SYSTIMESTAMP FROM DUAL
WHERE NOT EXISTS (SELECT 1 FROM QIMAI_SYNC_RUN WHERE RUN_ID = :3)`, deliveryMarkerID, deliveryMarkerStatus, deliveryMarkerID)
	if err != nil {
		return oracleError("create qimai delivery baseline", err)
	}
	n, err := result.RowsAffected()
	if err != nil {
		return oracleError("check qimai delivery baseline", err)
	}
	if n == 0 {
		return nil
	}
	archived := make([]int64, len(tables))
	for i, table := range tables {
		result, err := tx.ExecContext(ctx, "UPDATE "+table.Target+" SET IS_PUSHED = 2 WHERE IS_PUSHED <> 2")
		if err != nil {
			return oracleError("archive historical qimai delivery rows", err)
		}
		archived[i], err = result.RowsAffected()
		if err != nil {
			return oracleError("count archived qimai delivery rows", err)
		}
	}
	result, err = tx.ExecContext(ctx, `UPDATE QIMAI_SYNC_RUN SET SALES_COUNT = :1, REFUND_COUNT = :2 WHERE RUN_ID = :3 AND STATUS = :4`, archived[0], archived[1], deliveryMarkerID, deliveryMarkerStatus)
	if err != nil {
		return oracleError("record qimai delivery baseline counts", err)
	}
	n, err = result.RowsAffected()
	if err != nil {
		return oracleError("check qimai delivery baseline count update", err)
	}
	if n != 1 {
		return errors.New("qimai delivery baseline count update did not affect one marker")
	}
	return nil
}

func oracleValidateStage(ctx context.Context, tx *sql.Tx, runID string, table Table, expected int64) error {
	var count int64
	if err := tx.QueryRowContext(ctx, "SELECT COUNT(*) FROM "+table.Stage+" WHERE RUN_ID = :1", runID).Scan(&count); err != nil {
		return oracleError("count qimai stage", err)
	}
	if count != expected {
		return fmt.Errorf("qimai stage count mismatch for %s: expected %d, staged %d", table.Target, expected, count)
	}
	nulls := make([]string, len(table.Keys))
	for i, key := range table.Keys {
		nulls[i] = key + " IS NULL"
	}
	if err := tx.QueryRowContext(ctx, "SELECT COUNT(*) FROM "+table.Stage+" WHERE RUN_ID = :1 AND ("+strings.Join(nulls, " OR ")+")", runID).Scan(&count); err != nil {
		return oracleError("check qimai stage keys", err)
	}
	if count != 0 {
		return fmt.Errorf("qimai stage has empty keys for %s", table.Target)
	}
	if err := tx.QueryRowContext(ctx, "SELECT COUNT(*) FROM (SELECT "+strings.Join(table.Keys, ", ")+" FROM "+table.Stage+" WHERE RUN_ID = :1 GROUP BY "+strings.Join(table.Keys, ", ")+" HAVING COUNT(*) > 1)", runID).Scan(&count); err != nil {
		return oracleError("check qimai stage duplicate keys", err)
	}
	if count != 0 {
		return fmt.Errorf("qimai stage has duplicate keys for %s", table.Target)
	}
	return nil
}

func oracleMergeSQL(table Table) string {
	keys := make(map[string]bool, len(table.Keys))
	on := make([]string, len(table.Keys))
	for i, key := range table.Keys {
		keys[key] = true
		on[i] = "target." + key + " = source." + key
	}
	names, values, updates := make([]string, 0, len(table.Columns)+1), make([]string, 0, len(table.Columns)+1), make([]string, 0, len(table.Columns))
	for _, col := range table.Columns {
		names = append(names, col.Target)
		values = append(values, "source."+col.Target)
		if !keys[col.Target] {
			updates = append(updates, "target."+col.Target+" = source."+col.Target)
		}
	}
	names = append(names, "ROW_HASH")
	values = append(values, "source.ROW_HASH")
	sourceNames := "RUN_ID, " + strings.Join(names, ", ")
	names = append(names, "SYNC_RUN_ID")
	values = append(values, "source.RUN_ID")
	updates = append(updates, "target.ROW_HASH = source.ROW_HASH", "target.UPDATED_AT = SYSTIMESTAMP", "target.SYNC_RUN_ID = source.RUN_ID")
	// Identity and creation time use their defaults only on INSERT. An unchanged
	// row keeps its last actual modification time and the run that wrote it.
	return "MERGE INTO " + table.Target + " target USING (SELECT " + sourceNames + " FROM " + table.Stage + " WHERE RUN_ID = :1) source ON (" + strings.Join(on, " AND ") + ") WHEN MATCHED THEN UPDATE SET " + strings.Join(updates, ", ") + " WHERE target.ROW_HASH <> source.ROW_HASH OR target.ROW_HASH IS NULL WHEN NOT MATCHED THEN INSERT (" + strings.Join(names, ", ") + ") VALUES (" + strings.Join(values, ", ") + ")"
}

func (s *OracleStore) FailRun(ctx context.Context, runID string, cause error) error {
	if err := validateOracleRunID(runID); err != nil {
		return err
	}
	tx, err := s.begin(ctx)
	if err != nil {
		return err
	}
	defer tx.Rollback()
	var status string
	if err := tx.QueryRowContext(ctx, `SELECT STATUS FROM QIMAI_SYNC_RUN WHERE RUN_ID = :1 FOR UPDATE`, runID).Scan(&status); err != nil {
		return oracleError("check qimai failed run", err)
	}
	if status == "SUCCESS" {
		return nil
	}
	_, err = tx.ExecContext(ctx, `UPDATE QIMAI_SYNC_RUN SET STATUS = 'FAILED', FINISHED_AT = SYSTIMESTAMP, ERROR_SUMMARY = :1 WHERE RUN_ID = :2 AND STATUS <> 'SUCCESS'`, oracleFailureSummary(cause), runID)
	if err != nil {
		return oracleError("mark qimai run failed", err)
	}
	if err := tx.Commit(); err != nil {
		return oracleError("commit qimai failed run", err)
	}
	return nil
}

func (s *OracleStore) runStatus(ctx context.Context, runID string) (string, error) {
	tx, err := s.begin(ctx)
	if err != nil {
		return "", err
	}
	defer tx.Rollback()
	var status string
	err = tx.QueryRowContext(ctx, `SELECT STATUS FROM QIMAI_SYNC_RUN WHERE RUN_ID = :1`, runID).Scan(&status)
	return status, err
}

// Cleanup requires the sync lock. Completed stages are disposable immediately;
// abandoned stages expire after one day, while run history remains for seven days.
func (s *OracleStore) Cleanup(ctx context.Context) error {
	tx, err := s.begin(ctx)
	if err != nil {
		return err
	}
	defer tx.Rollback()
	for _, table := range Tables() {
		statement := "DELETE FROM " + table.Stage + " WHERE RUN_ID IN (SELECT RUN_ID FROM QIMAI_SYNC_RUN WHERE STATUS IN ('SUCCESS', 'FAILED') OR (STATUS = 'RUNNING' AND STARTED_AT < SYSTIMESTAMP - INTERVAL '1' DAY))"
		if _, err := tx.ExecContext(ctx, statement); err != nil {
			return oracleError("clean qimai stage", err)
		}
	}
	if _, err := tx.ExecContext(ctx, `DELETE FROM QIMAI_SYNC_RUN WHERE RUN_ID <> :1 AND ((FINISHED_AT < SYSTIMESTAMP - INTERVAL '7' DAY AND STATUS IN ('SUCCESS', 'FAILED')) OR (STATUS = 'RUNNING' AND STARTED_AT < SYSTIMESTAMP - INTERVAL '7' DAY))`, deliveryMarkerID); err != nil {
		return oracleError("clean qimai sync runs", err)
	}
	if err := tx.Commit(); err != nil {
		return oracleError("commit qimai cleanup", err)
	}
	return nil
}

func validateOracleRunID(runID string) error {
	if runID == deliveryMarkerID {
		return errors.New("reserved qimai run id")
	}
	if strings.TrimSpace(runID) == "" || len(runID) > 36 {
		return errors.New("qimai run id must contain 1 to 36 characters")
	}
	return nil
}

func oracleCanonicalTable(target string) (Table, error) {
	for _, table := range Tables() {
		if table.Target == target {
			return table, nil
		}
	}
	return Table{}, errors.New("qimai table is not in the fixed mapping")
}

func oracleBatchArguments(runID string, table Table, rows [][]any) ([]any, error) {
	for _, row := range rows {
		if len(row) != len(table.Columns) {
			return nil, errors.New("qimai normalized row has unexpected column count")
		}
	}
	arguments := make([]any, 0, len(table.Columns)+2)
	runIDs := make([]string, len(rows))
	hashes := make([]string, len(rows))
	for i, row := range rows {
		runIDs[i] = runID
		hash, err := oracleRowHash(row)
		if err != nil {
			return nil, err
		}
		hashes[i] = hash
	}
	arguments = append(arguments, runIDs)
	for i, col := range table.Columns {
		var values any
		var err error
		switch col.DataType {
		case "NUMBER":
			values, err = oracleColumnValues[godror.Number](rows, i)
		case "TIMESTAMP", "DATE":
			values, err = oracleColumnValues[time.Time](rows, i)
		case "CLOB", "NCLOB":
			var lobs []godror.Lob
			lobs, err = oracleColumnValues[godror.Lob](rows, i)
			for j := range lobs {
				lobs[j].IsClob = true
			}
			values = lobs
		default:
			values, err = oracleColumnValues[string](rows, i)
		}
		if err != nil {
			return nil, fmt.Errorf("qimai column %s has invalid normalized type", col.Target)
		}
		arguments = append(arguments, values)
	}
	return append(arguments, hashes), nil
}

func oracleColumnValues[T any](rows [][]any, index int) ([]T, error) {
	values := make([]T, len(rows))
	for i, row := range rows {
		if row[index] != nil {
			value, ok := row[index].(T)
			if !ok {
				return nil, errors.New("unexpected normalized value type")
			}
			values[i] = value
		}
	}
	return values, nil
}

func oracleRowHash(row []any) (string, error) {
	hash := sha256.New()
	for _, value := range row {
		var text string
		kind := "null"
		switch typed := value.(type) {
		case nil:
		case string:
			kind = "text"
			text = typed
		case godror.Number:
			kind = "number"
			text = string(typed)
		case time.Time:
			kind = "time"
			text = typed.Format("2006-01-02T15:04:05.999999999")
		case godror.Lob:
			kind = "lob"
			if typed.Reader != nil {
				// OperationValue creates strings.Reader. ReadAt preserves its cursor for binding.
				reader, ok := typed.Reader.(interface {
					io.ReaderAt
					Size() int64
				})
				if !ok {
					return "", errors.New("qimai normalized lob requires a non-consuming reader")
				}
				content, err := io.ReadAll(io.NewSectionReader(reader, 0, reader.Size()))
				if err != nil {
					return "", errors.New("cannot hash qimai normalized lob")
				}
				text = string(content)
			}
		default:
			return "", errors.New("qimai row contains an unsupported normalized value")
		}
		fmt.Fprintf(hash, "%s:%d:", kind, len(text))
		io.WriteString(hash, text)
	}
	return hex.EncodeToString(hash.Sum(nil)), nil
}

// Keep diagnostics useful without persisting source values or driver DSNs.
func oracleFailureSummary(err error) string {
	switch {
	case errors.Is(err, context.Canceled):
		return "sync canceled"
	case errors.Is(err, context.DeadlineExceeded):
		return "sync deadline exceeded"
	}
	var coded interface{ Code() int }
	if errors.As(err, &coded) {
		return fmt.Sprintf("oracle operation failed (ORA-%05d)", coded.Code())
	}
	return "sync operation failed; inspect sanitized application logs"
}

type oracleStoreError struct {
	operation string
	cause     error
}

func (e *oracleStoreError) Error() string { return e.operation + ": " + oracleFailureSummary(e.cause) }
func (e *oracleStoreError) Unwrap() error { return e.cause }
func oracleError(operation string, cause error) error {
	return &oracleStoreError{operation: operation, cause: cause}
}
