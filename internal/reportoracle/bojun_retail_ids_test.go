package reportoracle

import (
	"database/sql"
	"strings"
	"testing"
)

func TestQueryBojunRetailByIDsUsesBoundHeadersAndExistingBatchDetails(t *testing.T) {
	registerBojunRetailQueryTestDriver.Do(func() { sql.Register(bojunRetailQueryTestDriverName, bojunRetailQueryTestDriver{}) })
	state := &bojunRetailQueryTestState{}
	activeBojunRetailQueryTestState = state
	t.Cleanup(func() { activeBojunRetailQueryTestState = nil })
	db, err := sql.Open(bojunRetailQueryTestDriverName, "")
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	adapter := &Adapter{db: db, prefetchRows: 100, fetchArraySize: 100}
	orders, err := adapter.QueryBojunRetailByIDs(t.Context(), []uint64{45077, 45078, 45077})
	if err != nil {
		t.Fatal(err)
	}
	if len(orders) != 2 || state.headerCalls != 1 || state.itemCalls != 1 || state.payItemCalls != 1 {
		t.Fatalf("orders=%d headers=%d items=%d payments=%d", len(orders), state.headerCalls, state.itemCalls, state.payItemCalls)
	}
	query := state.headerQueries[0]
	for _, fragment := range []string{BojunRetailTable, bojunRetailSourceHeadTable, "h.STATUS = 2", "h.ISACTIVE = 'Y'", "r.M_RETAIL_ID IN (:1, :2)", "ORDER BY r.M_RETAIL_ID"} {
		if !strings.Contains(query, fragment) {
			t.Fatalf("missing Oracle eligibility %q: %s", fragment, query)
		}
	}
	if strings.Contains(query, "45077") || len(state.headerArgs[0]) != 4 || state.headerArgs[0][0].Value != uint64(45077) || state.headerArgs[0][1].Value != uint64(45078) {
		t.Fatalf("unbound or duplicate ID query: %s args=%#v", query, state.headerArgs[0])
	}
	if orders[0].ItemsJSON == "[]" || orders[0].PayItemsJSON == "[]" {
		t.Fatal("existing item/payment enrichment was not reused")
	}
}
