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

// recoverPendingHangzhouKerry runs under the incremental sync's existing lease.
func (service *BojunOracleOrderService) recoverPendingHangzhouKerry(
	ctx context.Context,
	connection bojunOracleConnection,
	datasource model.ReportDatasource,
	watermark uint64,
	runTime time.Time,
	result *BojunOrderSyncResult,
	pushSkipConfig OrderPushSkipConfig,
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
		candidates, err := service.retailOrderDAO.FindPendingHangzhouKerryOrders(ctx, start, end, afterID, watermark, service.batchSize)
		if err != nil {
			return errors.Join(append(failures, fmt.Errorf("find pending Hangzhou allblu orders: %w", err))...)
		}
		if len(candidates) == 0 {
			break
		}
		afterID = candidates[len(candidates)-1].ID
		ids := make([]uint64, 0, len(candidates))
		for _, order := range candidates {
			if pendingHangzhouKerryOrder(&order, start, end, watermark) {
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
			return errors.Join(append(failures, fmt.Errorf("revalidate pending Hangzhou allblu orders: %w", err))...)
		}
		rowsByID := make(map[uint64]reportoracle.BojunRetailRow, len(rows))
		for _, row := range rows {
			rowsByID[row.RetailID] = row
		}
		for _, candidate := range candidates {
			if !pendingHangzhouKerryOrder(&candidate, start, end, watermark) {
				continue
			}
			row, ok := rowsByID[*candidate.OracleRetailID]
			if !ok || row.DocNo != candidate.DocNo || strings.TrimSpace(row.StoreCode) != "ABCN002A002" || row.StatusTime.Before(start) || !row.StatusTime.Before(end) {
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
			if !pendingHangzhouKerryOrder(existing, start, end, watermark) {
				continue
			}
			incoming, err := buildBojunRetailOrderFromOracle(row)
			if err != nil {
				result.FailedCount++
				failures = append(failures, fmt.Errorf("build pending Hangzhou allblu order %s: %w", row.DocNo, err))
				continue
			}
			result.TotalCount++
			result.ExistingCount++
			if err := service.processExistingRow(ctx, connection, row, incoming, existing, result, pushSkipConfig, bojunOraclePreviewItem(incoming)); err != nil {
				failures = append(failures, err)
			}
		}
		if len(candidates) < service.batchSize {
			break
		}
	}
	return errors.Join(failures...)
}

func pendingHangzhouKerryOrder(order *model.BojunRetailOrder, start, end time.Time, watermark uint64) bool {
	return order != nil && strings.TrimSpace(order.StoreCode) == "ABCN002A002" &&
		(order.Synced == 0 || order.Synced == 2) && strings.ToUpper(strings.TrimSpace(order.IsToShop)) == "Y" &&
		order.OracleRetailID != nil && *order.OracleRetailID > 0 && *order.OracleRetailID <= watermark &&
		order.CompletedAt != nil && !order.CompletedAt.Before(start) && order.CompletedAt.Before(end)
}
