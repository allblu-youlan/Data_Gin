package data_dao

import (
	"context"
	"gin-biz-web-api/model"
	"gorm.io/gorm"
	"time"
)

func (dao *BojunRetailOrderDAO) FindPendingBojunOrders(ctx context.Context, store, code string, start, end time.Time, afterID uint, beforeOracleID uint64, limit int) ([]model.BojunRetailOrder, error) {
	if dao == nil || dao.db == nil || ctx == nil || store == "" || code == "" || start.IsZero() || !end.After(start) || limit <= 0 {
		return nil, gorm.ErrInvalidData
	}
	orders := make([]model.BojunRetailOrder, 0)
	if beforeOracleID == 0 {
		return orders, nil
	}
	err := dao.db.WithContext(ctx).
		Where("c_store_code = ? AND completed_at >= ? AND completed_at < ? AND id > ?", store, start, end, afterID).
		Where("oracle_retail_id IS NOT NULL AND oracle_retail_id > 0 AND oracle_retail_id <= ?", beforeOracleID).
		Where("synced IN ? AND is_to_shop = ?", []int{0, 2}, "Y").
		Where(`NOT EXISTS (SELECT 1 FROM delivery_logs l WHERE l.clean_record_id = bojun_retail_orders.id
AND l.business_key = bojun_retail_orders.docno AND (l.source_code = ? OR (COALESCE(l.source_code, '') = '' AND l.destination_id = 0))
AND l.destination_code = ? AND l.dataset_kind = ? AND (l.success = ? OR l.status IN ? OR l.response_body = ?))`,
			"bojun_order", code, "retail_order", true, []string{"success", "skipped"}, "skipped_by_order_push_policy").
		Order("id ASC").Limit(limit).Find(&orders).Error
	return orders, err
}
