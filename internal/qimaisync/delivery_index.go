package qimaisync

import (
	"context"
	"database/sql"
	"fmt"
	"slices"
	"strings"
)

// Only the two business tables use these indexes. The ID suffix lets the
// worker seek directly to its next page without sorting a store's full history.
func ensureDeliveryIndex(ctx context.Context, tx *sql.Tx, table string) error {
	var name, status string
	switch table {
	case "QIMAI_01_SALES_ORDER":
		name, status = "QIMAI_SALE_PENDING_IX", "ORDER_STATUS_CODE"
	case "QIMAI_05_REFUND_ORDER":
		name, status = "QIMAI_REFUND_PENDING_IX", "REFUND_STATUS_CODE"
	default:
		return fmt.Errorf("unknown qimai delivery index table")
	}

	full := []string{"STORE_CODE", "IS_PUSHED", status, "ID"}
	narrow := []string{"STORE_CODE", "IS_PUSHED", "ID"}
	inspect := func() (bool, error) {
		rows, err := tx.QueryContext(ctx, `SELECT i.index_name, c.column_name FROM user_indexes i
JOIN user_ind_columns c ON c.index_name = i.index_name AND c.table_name = i.table_name
WHERE i.table_name = :1 AND i.status = 'VALID' AND i.visibility = 'VISIBLE' AND i.index_type = 'NORMAL'
ORDER BY i.index_name, c.column_position`, table)
		if err != nil {
			return false, oracleError("inspect qimai delivery indexes", err)
		}
		defer rows.Close()
		indexes := map[string][]string{}
		for rows.Next() {
			var idx, col string
			if err := rows.Scan(&idx, &col); err != nil {
				return false, oracleError("read qimai delivery index", err)
			}
			indexes[idx] = append(indexes[idx], col)
		}
		if err := rows.Err(); err != nil {
			return false, oracleError("iterate qimai delivery indexes", err)
		}
		for _, columns := range indexes {
			if slices.Equal(columns, full) || slices.Equal(columns, narrow) {
				return true, nil
			}
		}
		return false, nil
	}
	if exists, err := inspect(); exists || err != nil {
		return err
	}
	create := func(columns []string) error {
		_, err := tx.ExecContext(ctx, "CREATE INDEX "+name+" ON "+table+" ("+strings.Join(columns, ", ")+")")
		return err
	}
	err := create(full)
	// Both source text columns support 500 national characters. On smaller
	// Oracle block sizes, leave status as a residual predicate to fit the key.
	if oracleHasCode(err, 1450) {
		err = create(narrow)
	}
	if err == nil {
		return nil
	}
	if !oracleHasCode(err, 955) && !oracleHasCode(err, 1408) {
		return oracleError("create qimai delivery index", err)
	}
	// A concurrent initializer or an existing custom index can own the key.
	if exists, err := inspect(); err != nil || exists {
		return err
	}
	return fmt.Errorf("qimai delivery index conflict for %s", table)
}
