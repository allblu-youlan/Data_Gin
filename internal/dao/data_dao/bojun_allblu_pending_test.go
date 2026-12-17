package data_dao

import (
	"strings"
	"testing"
	"time"

	"gorm.io/gorm"
)

func TestFindPendingHangzhouKerryOrdersUsesEligibilityAndSuccessfulLogExclusion(t *testing.T) {
	db := dryRunWeatherDAOTestDB(t)
	var query string
	var values []interface{}
	if err := db.Callback().Query().After("gorm:query").Register("test:allblu_pending", func(tx *gorm.DB) {
		query = tx.Statement.SQL.String()
		values = append([]interface{}(nil), tx.Statement.Vars...)
	}); err != nil {
		t.Fatal(err)
	}
	start := time.Date(2026, 12, 17, 0, 0, 0, 0, time.Local)
	if _, err := NewBojunRetailOrderDAO(db).FindPendingHangzhouKerryOrders(t.Context(), start, start.AddDate(0, 0, 1), 77, 45078, 100); err != nil {
		t.Fatal(err)
	}
	for _, fragment := range []string{"c_store_code = ?", "completed_at >= ?", "completed_at < ?", "id > ?", "oracle_retail_id IS NOT NULL", "oracle_retail_id <= ?", "synced IN (?,?)", "is_to_shop = ?", "NOT EXISTS", "delivery_logs", "source_code = ?", "COALESCE(l.source_code, '') = ''", "l.destination_id = 0", "destination_code = ?", "dataset_kind = ?", "success = ?", "status IN (?,?)", "response_body = ?", "ORDER BY", "LIMIT 100"} {
		if !strings.Contains(query, fragment) {
			t.Fatalf("pending recovery query missing %q: %s", fragment, query)
		}
	}
	for _, expected := range []interface{}{"ABCN002A002", "Y", "bojun_order", "hangzhou_kerry_allblu", "retail_order", "success", "skipped", "skipped_by_order_push_policy", uint(77), uint64(45078), start, start.AddDate(0, 0, 1)} {
		found := false
		for _, value := range values {
			if value == expected {
				found = true
				break
			}
		}
		if !found {
			t.Fatalf("missing bound eligibility value %v: %#v", expected, values)
		}
	}
}
