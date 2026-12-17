package reportoracle

import (
	"context"
	"fmt"
)

func (adapter *Adapter) QueryBojunRetailByIDs(ctx context.Context, ids []uint64) ([]BojunRetailRow, error) {
	result := make([]BojunRetailRow, 0)
	if len(ids) == 0 {
		return result, nil
	}
	if adapter == nil || adapter.db == nil {
		return nil, fmt.Errorf("query bojun Oracle retail orders by ids: adapter is closed")
	}
	orders := make([]BojunRetailRow, 0, len(ids))
	seen := make(map[uint64]bool, len(ids))
	for _, id := range ids {
		if id == 0 {
			return nil, fmt.Errorf("query bojun Oracle retail orders by ids: retail id is required")
		}
		if !seen[id] {
			orders = append(orders, BojunRetailRow{RetailID: id})
			seen[id] = true
		}
	}
	for start := 0; start < len(orders); start += maxBojunRetailBatchSize {
		end := min(start+maxBojunRetailBatchSize, len(orders))
		bindings, arguments, err := buildBojunRetailIDBindings(orders[start:end], "headers")
		if err != nil {
			return nil, err
		}
		statement := "SELECT " + bojunRetailSourceColumns + " FROM " + BojunRetailTable + " r JOIN " + bojunRetailSourceHeadTable +
			" h ON h.ID = r.M_RETAIL_ID WHERE h.STATUS = 2 AND h.ISACTIVE = 'Y' AND r.M_RETAIL_ID IN (" + bindings + ") ORDER BY r.M_RETAIL_ID"
		rows, err := adapter.queryBojunRetailRows(ctx, statement, arguments...)
		if err != nil {
			return nil, err
		}
		result = append(result, rows...)
	}
	return result, nil
}
