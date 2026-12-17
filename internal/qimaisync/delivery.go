package qimaisync

import (
	"context"
	"database/sql"
	"errors"
	"strings"
	"time"
)

type DeliveryKind string

const (
	SaleDelivery   DeliveryKind = "sale"
	RefundDelivery DeliveryKind = "refund"
)

type DeliveryRow struct {
	Kind                                                     DeliveryKind
	ID                                                       int64
	StoreID, StoreCode, BusinessNo, OrderNo, OriginalOrderNo string
	AmountFen                                                int64
	CompletedAt                                              time.Time
	PushLogID                                                uint
	RowHash                                                  string
}

type deliveryColumns struct {
	table, key, status, amount, completedAt, originalOrderNo string
}

func columnsForDelivery(kind DeliveryKind) (deliveryColumns, error) {
	switch kind {
	case SaleDelivery:
		return deliveryColumns{table: "QIMAI_01_SALES_ORDER", key: "ORDER_NO", status: "ORDER_STATUS_CODE", amount: "PAID_AMOUNT_FEN", completedAt: "COMPLETED_AT", originalOrderNo: "NULL"}, nil
	case RefundDelivery:
		return deliveryColumns{table: "QIMAI_05_REFUND_ORDER", key: "REFUND_NO", status: "REFUND_STATUS_CODE", amount: "PAID_REFUND_AMOUNT_FEN", completedAt: "REFUND_PROCESSED_AT", originalOrderNo: "ORIGINAL_ORDER_NO"}, nil
	default:
		return deliveryColumns{}, errors.New("unknown qimai delivery kind")
	}
}

// ListPending uses the immutable local Oracle identity as the page cursor.
// Rows with an existing attempt remain visible so its result can be reconciled.
func (s *OracleStore) ListPending(ctx context.Context, kind DeliveryKind, storeCode, status string, afterID int64, limit int) ([]DeliveryRow, error) {
	cols, err := columnsForDelivery(kind)
	if err != nil {
		return nil, err
	}
	storeCode, status = strings.TrimSpace(storeCode), strings.TrimSpace(status)
	if storeCode == "" || status == "" || afterID < 0 || limit <= 0 {
		return nil, errors.New("missing or invalid qimai delivery filter")
	}
	query := "SELECT ID, STORE_ID, STORE_CODE, " + cols.key + " AS BUSINESS_NO, ORDER_NO, " + cols.originalOrderNo + ", " + cols.amount + ", " + cols.completedAt + ", PUSH_LOG_ID, ROW_HASH FROM " + cols.table +
		" WHERE IS_PUSHED = 0 AND STORE_CODE = :1 AND " + cols.status + " = :2 AND ID > :3 AND " + cols.amount + " IS NOT NULL" +
		" AND (" + cols.completedAt + " IS NOT NULL OR PUSH_LOG_ID IS NOT NULL)" +
		" AND EXISTS (SELECT 1 FROM QIMAI_SYNC_RUN WHERE RUN_ID = :4 AND STATUS = :5) ORDER BY ID FETCH FIRST :6 ROWS ONLY"
	tx, err := s.begin(ctx)
	if err != nil {
		return nil, err
	}
	defer tx.Rollback()
	rows, err := tx.QueryContext(ctx, query, storeCode, status, afterID, deliveryMarkerID, deliveryMarkerStatus, limit)
	if err != nil {
		return nil, oracleError("list pending qimai deliveries", err)
	}
	defer rows.Close()
	var result []DeliveryRow
	for rows.Next() {
		row := DeliveryRow{Kind: kind}
		var original, orderNo sql.NullString
		var completedAt sql.NullTime
		var logID sql.NullInt64
		if err := rows.Scan(&row.ID, &row.StoreID, &row.StoreCode, &row.BusinessNo, &orderNo, &original, &row.AmountFen, &completedAt, &logID, &row.RowHash); err != nil {
			return nil, oracleError("read pending qimai delivery", err)
		}
		row.OrderNo = orderNo.String
		row.OriginalOrderNo = original.String
		row.CompletedAt = completedAt.Time
		row.PushLogID = uint(logID.Int64)
		result = append(result, row)
	}
	if err := rows.Err(); err != nil {
		return nil, oracleError("iterate qimai deliveries", err)
	}
	return result, nil
}

// BindPushLog atomically replaces the previously observed attempt, if any.
// Only its winner may send the request belonging to logID.
func (s *OracleStore) BindPushLog(ctx context.Context, row DeliveryRow, logID uint) (bool, error) {
	if logID == row.PushLogID {
		return false, errors.New("qimai attempt must have a new log id")
	}
	if row.CompletedAt.IsZero() {
		return false, nil
	}
	if row.RowHash == "" {
		return false, errors.New("missing qimai delivery row hash")
	}
	return s.updateDelivery(ctx, row, logID, false)
}

// CompletePush records a terminal outcome only while logID still owns this row.
func (s *OracleStore) CompletePush(ctx context.Context, row DeliveryRow, logID uint) (bool, error) {
	return s.updateDelivery(ctx, row, logID, true)
}

func (s *OracleStore) updateDelivery(ctx context.Context, row DeliveryRow, logID uint, complete bool) (bool, error) {
	cols, err := columnsForDelivery(row.Kind)
	if err != nil {
		return false, err
	}
	if row.ID < 1 || row.StoreID == "" || row.BusinessNo == "" || logID == 0 {
		return false, errors.New("missing qimai delivery identity")
	}
	previousID := row.PushLogID
	set := "PUSH_LOG_ID = :1"
	if complete {
		set += ", IS_PUSHED = 1"
		previousID = logID
	}
	query := "UPDATE " + cols.table + " SET " + set +
		" WHERE ID = :2 AND STORE_ID = :3 AND " + cols.key + " = :4 AND IS_PUSHED = 0 AND NVL(PUSH_LOG_ID, 0) = :5"
	args := []any{logID, row.ID, row.StoreID, row.BusinessNo, previousID}
	if !complete {
		// MERGE changes ROW_HASH when any source field changes, including
		// eligibility, the monetary amount and the transaction timestamp.
		query += " AND ROW_HASH = :6 AND " + cols.completedAt + " IS NOT NULL"
		args = append(args, row.RowHash)
	}
	tx, err := s.begin(ctx)
	if err != nil {
		return false, err
	}
	defer tx.Rollback()
	res, err := tx.ExecContext(ctx, query, args...)
	if err != nil {
		return false, oracleError("update qimai delivery", err)
	}
	n, err := res.RowsAffected()
	if err != nil {
		return false, oracleError("check updated qimai delivery", err)
	}
	if n == 0 {
		return false, nil
	}
	if n != 1 {
		return false, errors.New("qimai delivery update affected multiple rows")
	}
	if err := tx.Commit(); err != nil {
		return false, oracleError("commit qimai delivery update", err)
	}
	return true, nil
}
