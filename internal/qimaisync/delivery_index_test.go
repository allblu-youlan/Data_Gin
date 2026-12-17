package qimaisync

import (
	"database/sql/driver"
	"strings"
	"testing"
)

func TestDeliveryIndexesCreatedOnceAndRespectOracleKeyWidth(t *testing.T) {
	for _, tc := range []struct {
		name, table, index, status string
		narrow, existing           bool
	}{
		{"sales", "QIMAI_01_SALES_ORDER", "QIMAI_SALE_PENDING_IX", "ORDER_STATUS_CODE", false, false},
		{"refund-small-block", "QIMAI_05_REFUND_ORDER", "QIMAI_REFUND_PENDING_IX", "REFUND_STATUS_CODE", true, false},
		{"equivalent-custom", "QIMAI_05_REFUND_ORDER", "CUSTOM_IDX", "REFUND_STATUS_CODE", false, true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			full := []string{"STORE_CODE", "IS_PUSHED", tc.status, "ID"}
			narrow := []string{"STORE_CODE", "IS_PUSHED", "ID"}
			var columns []string
			if tc.existing {
				columns = full
			}
			state := &oracleTestDB{
				query: func(query string, args []driver.NamedValue) ([][]driver.Value, error) {
					if args[0].Value != tc.table || !strings.Contains(query, "i.status = 'VALID'") || !strings.Contains(query, "ORDER BY i.index_name, c.column_position") {
						t.Fatal(query, args)
					}
					var result [][]driver.Value
					for _, col := range columns {
						result = append(result, []driver.Value{tc.index, col})
					}
					return result, nil
				},
				exec: func(query string, _ []driver.NamedValue) error {
					if columns != nil {
						t.Fatal("recreated existing index", query)
					}
					create := "CREATE INDEX " + tc.index + " ON " + tc.table + " ("
					switch query {
					case create + strings.Join(full, ", ") + ")":
						if tc.narrow {
							return oracleTestCode(1450)
						}
						columns = full
					case create + strings.Join(narrow, ", ") + ")":
						if !tc.narrow {
							t.Fatal("created unnecessary narrow index")
						}
						columns = narrow
					default:
						t.Fatal(query)
					}
					return nil
				},
			}
			store := newOracleTestStore(t, state)
			for range 2 {
				tx, err := store.begin(t.Context())
				if err != nil {
					t.Fatal(err)
				}
				if err := ensureDeliveryIndex(t.Context(), tx, tc.table); err != nil {
					t.Fatal(err)
				}
				if err := tx.Commit(); err != nil {
					t.Fatal(err)
				}
			}
		})
	}
}
