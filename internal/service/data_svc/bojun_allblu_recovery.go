package data_svc

import (
	"context"
	"errors"
	"fmt"
	"strings"
	"time"

	"gin-biz-web-api/internal/reportoracle"
	"gin-biz-web-api/model"

	"gorm.io/gorm"
)

// recoverPendingOrders runs under the incremental sync's existing lease.
func (service *BojunOracleOrderService) recoverPendingOrders(
	ctx context.Context,
	connection bojunOracleConnection,
	datasource model.ReportDatasource,
	watermark uint64,
	runTime time.Time,
	result *BojunOrderSyncResult,
	plan bojunPushPlan, route bojunOrderPushTarget,
	renewLease func() error,
) error {
	now := runTime.In(time.FixedZone("Asia/Shanghai", 8*60*60))
	start := time.Date(now.Year(), now.Month(), now.Day(), 0, 0, 0, 0, now.Location())
	end := start.AddDate(0, 0, 1)
	// Recovery gets its own policy sequence; new incremental orders keep theirs.
	pushPosition := result.pushPosition
	defer func() { result.pushPosition = pushPosition }()
	var failures []error
	var afterID uint
	for page := 0; page < service.maxPages; page++ {
		if err := ctx.Err(); err != nil {
			return errors.Join(append(failures, err)...)
		}
		candidates, err := service.retailOrderDAO.FindPendingBojunOrders(ctx, route.Store, route.Code, start, end, afterID, watermark, service.batchSize)
		if err != nil {
			return errors.Join(append(failures, fmt.Errorf("find pending Bojun orders: %w", err))...)
		}
		if len(candidates) == 0 {
			break
		}
		afterID = candidates[len(candidates)-1].ID
		ids := make([]uint64, 0, len(candidates))
		for _, order := range candidates {
			if pendingBojunOrder(&order, route.Store, start, end, watermark) {
				ids = append(ids, *order.OracleRetailID)
			}
		}
		if len(ids) == 0 {
			continue
		}
		if err := renewLease(); err != nil {
			return errors.Join(append(failures, err)...)
		}
		queryCtx, cancel := reportOracleQueryContext(ctx, datasource)
		rows, err := connection.QueryBojunRetailByIDs(queryCtx, ids)
		cancel()
		if err != nil {
			return errors.Join(append(failures, fmt.Errorf("revalidate pending Bojun orders: %w", err))...)
		}
		rowsByID := make(map[uint64]reportoracle.BojunRetailRow, len(rows))
		for _, row := range rows {
			rowsByID[row.RetailID] = row
		}
		for _, candidate := range candidates {
			if !pendingBojunOrder(&candidate, route.Store, start, end, watermark) {
				continue
			}
			row, ok := rowsByID[*candidate.OracleRetailID]
			if !ok || row.DocNo != candidate.DocNo || !strings.EqualFold(strings.TrimSpace(row.StoreCode), route.Store) || row.StatusTime.Before(start) || !row.StatusTime.Before(end) {
				continue
			}
			if err := renewLease(); err != nil {
				return errors.Join(append(failures, err)...)
			}
			existing, err := service.retailOrderDAO.FindByDocNo(ctx, candidate.DocNo)
			if errors.Is(err, gorm.ErrRecordNotFound) {
				continue
			}
			if err != nil {
				failures = append(failures, err)
				continue
			}
			if !pendingBojunOrder(existing, route.Store, start, end, watermark) {
				continue
			}
			incoming, err := buildBojunRetailOrderFromOracle(row)
			if err != nil {
				result.FailedCount++
				failures = append(failures, fmt.Errorf("build pending Bojun order %s: %w", row.DocNo, err))
				continue
			}
			result.TotalCount++
			result.ExistingCount++
			if err := service.processExistingRow(ctx, connection, row, incoming, existing, result, plan, bojunOraclePreviewItem(incoming)); err != nil {
				failures = append(failures, err)
			}
		}
		if len(candidates) < service.batchSize {
			break
		}
	}
	return errors.Join(failures...)
}

func pendingBojunOrder(order *model.BojunRetailOrder, store string, start, end time.Time, watermark uint64) bool {
	return order != nil && strings.EqualFold(strings.TrimSpace(order.StoreCode), store) &&
		(order.Synced == 0 || order.Synced == 2) && strings.ToUpper(strings.TrimSpace(order.IsToShop)) == "Y" &&
		order.OracleRetailID != nil && *order.OracleRetailID > 0 && *order.OracleRetailID <= watermark &&
		order.CompletedAt != nil && !order.CompletedAt.Before(start) && order.CompletedAt.Before(end)
}
