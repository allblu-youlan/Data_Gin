package reportoracle

import (
	"context"
	"database/sql/driver"
	"errors"
	"strings"
	"testing"
)

func TestInspectResultTableMissingMetadataIdentifiesNormalizedObject(t *testing.T) {
	rows := &bojunQueryTestRows{columns: []string{
		"COLUMN_NAME", "COLUMN_ID", "DATA_TYPE", "DATA_LENGTH", "DATA_PRECISION", "DATA_SCALE",
		"NULLABLE", "COMMENTS", "DATA_DEFAULT", "IDENTITY_COLUMN", "DEFAULT_ON_NULL", "HAS_INSERT_TRIGGER",
	}}
	calls := 0
	adapter := newBojunQueryTestAdapter(t, func(ctx context.Context, statement string, arguments []driver.NamedValue) (driver.Rows, error) {
		calls++
		if ctx != t.Context() || arguments[0].Value != "DEMO" || arguments[1].Value != "ADS_JST_FIN_ANALYSIS_REPORT" {
			t.Fatalf("metadata query did not use the normalized object and caller context: %+v", arguments)
		}
		if !strings.Contains(statement, "WHERE c.owner = :1 AND c.table_name = :2") || strings.Contains(statement, "ADS_JST_FIN_ANALYSIS_REPORT") {
			t.Fatal("metadata object must remain bound to the existing query")
		}
		return rows, nil
	})
	columns, err := adapter.InspectResultTable(t.Context(), ResultTableRef{Owner: " demo ", Name: " ads_jst_fin_analysis_report "})
	if !errors.Is(err, ErrMetadataMismatch) || columns != nil || calls != 1 || !rows.closed {
		t.Fatalf("columns=%v calls=%d closed=%t error=%v", columns, calls, rows.closed, err)
	}
	if !strings.Contains(err.Error(), "no matching result table for DEMO.ADS_JST_FIN_ANALYSIS_REPORT") {
		t.Fatalf("missing normalized object in diagnostic: %v", err)
	}
	if strings.Contains(err.Error(), "SELECT ") || strings.Contains(err.Error(), "all_tab_columns") {
		t.Fatalf("diagnostic exposed metadata SQL: %v", err)
	}
}
