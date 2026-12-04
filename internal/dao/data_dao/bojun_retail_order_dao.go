package data_dao

import (
	"context"
	"encoding/json"
	"strings"
	"time"

	"gin-biz-web-api/model"
	"gin-biz-web-api/pkg/database"

	"gorm.io/gorm"
)

type BojunRetailOrderDAO struct {
	db *gorm.DB
}

type OpenBojunOrderQuery struct {
	StartCompletedAt  time.Time
	EndCompletedAt    time.Time
	BeforeCompletedAt *time.Time
	StartUpdatedAt    int64
	EndUpdatedAt      int64
	BeforeUpdatedAt   int64
	StartBillDate     int
	EndBillDate       int
	BeforeBillDate    int
	StoreCodes        []string
	OrderTypes        []string
	BeforeID          uint
	SnapshotMaxID     *uint
	SnapshotAt        time.Time
	Limit             int
}

func NewBojunRetailOrderDAO(databases ...*gorm.DB) *BojunRetailOrderDAO {
	db := database.DB
	if len(databases) > 0 && databases[0] != nil {
		db = databases[0]
	}
	return &BojunRetailOrderDAO{db: db}
}

func (dao *BojunRetailOrderDAO) Create(ctx context.Context, order *model.BojunRetailOrder) (uint, error) {
	now := int(time.Now().Unix())
	order.CreatedAt = now
	order.UpdatedAt = now

	err := dao.db.WithContext(ctx).Create(order).Error
	return order.ID, err
}

func (dao *BojunRetailOrderDAO) FindByDocNo(ctx context.Context, docNo string) (*model.BojunRetailOrder, error) {
	var order model.BojunRetailOrder
	err := dao.db.WithContext(ctx).
		Where("docno = ?", docNo).
		First(&order).
		Error
	return &order, err
}

func (dao *BojunRetailOrderDAO) FindByDocNos(ctx context.Context, docNos []string) ([]model.BojunRetailOrder, error) {
	keys := make([]string, 0, len(docNos))
	seen := make(map[string]struct{}, len(docNos))
	for _, docNo := range docNos {
		if _, exists := seen[docNo]; exists || docNo == "" {
			continue
		}
		seen[docNo] = struct{}{}
		keys = append(keys, docNo)
	}
	var orders []model.BojunRetailOrder
	const batchSize = 500
	for start := 0; start < len(keys); start += batchSize {
		end := min(start+batchSize, len(keys))
		var batch []model.BojunRetailOrder
		if err := dao.db.WithContext(ctx).Where("docno IN ?", keys[start:end]).Find(&batch).Error; err != nil {
			return nil, err
		}
		orders = append(orders, batch...)
	}
	return orders, nil
}

func (dao *BojunRetailOrderDAO) FindByID(ctx context.Context, id uint) (*model.BojunRetailOrder, error) {
	var order model.BojunRetailOrder
	err := dao.db.WithContext(ctx).First(&order, id).Error
	return &order, err
}

func (dao *BojunRetailOrderDAO) Update(ctx context.Context, order *model.BojunRetailOrder) error {
	order.UpdatedAt = int(time.Now().Unix())
	return dao.db.WithContext(ctx).Save(order).Error
}

func (dao *BojunRetailOrderDAO) CreateOrUpdate(ctx context.Context, order *model.BojunRetailOrder) error {
	_, err := dao.CreateOrUpdateWithCreated(ctx, order)
	return err
}

func (dao *BojunRetailOrderDAO) ExistsByDocNo(ctx context.Context, docNo string) (bool, error) {
	var count int64
	err := dao.db.WithContext(ctx).
		Model(&model.BojunRetailOrder{}).
		Where("docno = ?", docNo).
		Count(&count).
		Error
	return count > 0, err
}

func (dao *BojunRetailOrderDAO) CreateIfNotExists(ctx context.Context, order *model.BojunRetailOrder) (bool, error) {
	_, err := dao.Create(ctx, order)
	if err == nil {
		return true, nil
	}
	if !isMySQLDuplicateKeyError(err) {
		return false, err
	}
	exists, lookupErr := dao.ExistsByDocNo(ctx, order.DocNo)
	if lookupErr != nil {
		return false, lookupErr
	}
	if exists {
		return false, nil
	}
	return false, err
}

func (dao *BojunRetailOrderDAO) CreateOrUpdateWithCreated(ctx context.Context, order *model.BojunRetailOrder) (bool, error) {
	existing, err := dao.FindByDocNo(ctx, order.DocNo)
	if err != nil {
		if err == gorm.ErrRecordNotFound {
			_, err = dao.Create(ctx, order)
			return err == nil, err
		}
		return false, err
	}

	order.ID = existing.ID
	order.CreatedAt = existing.CreatedAt
	return false, dao.Update(ctx, order)
}

func (dao *BojunRetailOrderDAO) UpdateSyncStatus(ctx context.Context, id uint, synced int) error {
	return dao.db.WithContext(ctx).
		Model(&model.BojunRetailOrder{}).
		Where("id = ?", id).
		Updates(map[string]interface{}{
			"synced":     synced,
			"updated_at": time.Now().Unix(),
		}).
		Error
}

func (dao *BojunRetailOrderDAO) UpdateAPIBusinessFields(ctx context.Context, order *model.BojunRetailOrder) error {
	if dao == nil || dao.db == nil || ctx == nil || order == nil || strings.TrimSpace(order.DocNo) == "" {
		return gorm.ErrInvalidData
	}
	return dao.db.WithContext(ctx).
		Model(&model.BojunRetailOrder{}).
		Where("docno = ?", order.DocNo).
		Updates(map[string]interface{}{
			"otherdocno": order.OtherDocNo, "billdate": order.BillDate, "completed_at": order.CompletedAt,
			"c_store_code": order.StoreCode, "c_store_name": order.StoreName,
			"retailsaletype": order.RetailSaleType, "order_type_code": order.OrderTypeCode,
			"order_type_name": order.OrderTypeName, "tot_lines": order.TotalLines, "tot_qty": order.TotalQty,
			"tot_amt_list": order.TotalAmtList, "tot_amt_actual": order.TotalAmtActual,
			"avg_discount": order.AvgDiscount, "tot_amt_acc": order.TotalAmtAcc, "tot_amt_acc1": order.TotalAmtAcc1,
			"related_normal_docno": order.RelatedNormalNo, "items_json": order.ItemsJSON,
			"pay_items_json": order.PayItemsJSON, "raw_content_json": order.RawContentJSON,
			"updated_at": time.Now().Unix(),
		}).
		Error
}

func (dao *BojunRetailOrderDAO) UpdateOracleBusinessFields(ctx context.Context, order *model.BojunRetailOrder) error {
	if dao == nil || dao.db == nil || ctx == nil || order == nil || strings.TrimSpace(order.DocNo) == "" ||
		order.OracleRetailID == nil || *order.OracleRetailID == 0 {
		return gorm.ErrInvalidData
	}
	result := dao.db.WithContext(ctx).
		Model(&model.BojunRetailOrder{}).
		Where("docno = ? AND (oracle_retail_id = ? OR oracle_retail_id IS NULL)", order.DocNo, *order.OracleRetailID).
		Updates(map[string]interface{}{
			"oracle_retail_id": order.OracleRetailID,
			"billdate":         order.BillDate, "completed_at": order.CompletedAt, "retailbilltype": order.RetailBillType,
			"c_store_code": order.StoreCode, "c_store_name": order.StoreName,
			"retailsaletype": order.RetailSaleType, "order_type_code": order.OrderTypeCode,
			"order_type_name": order.OrderTypeName, "order_phone": order.OrderPhone,
			"paid_amount": order.PaidAmount, "push_amount": order.PushAmount, "is_to_shop": order.IsToShop,
			"tot_lines": order.TotalLines, "tot_qty": order.TotalQty, "tot_amt_list": order.TotalAmtList,
			"tot_amt_actual": order.TotalAmtActual, "tot_amt_acc": order.TotalAmtAcc, "tot_amt_acc1": order.TotalAmtAcc1,
			"items_json": order.ItemsJSON, "pay_items_json": order.PayItemsJSON,
			"raw_content_json": order.RawContentJSON, "updated_at": time.Now().Unix(),
		})
	if result.Error != nil {
		return result.Error
	}
	if result.RowsAffected != 1 && !result.DryRun {
		return gorm.ErrRecordNotFound
	}
	return nil
}

func (dao *BojunRetailOrderDAO) SupplementOracleFieldsIfMissing(
	ctx context.Context,
	localOrderID uint,
	order *model.BojunRetailOrder,
) (bool, error) {
	if dao == nil || dao.db == nil || ctx == nil || localOrderID == 0 || order == nil ||
		order.DocNo == "" || order.OracleRetailID == nil || *order.OracleRetailID == 0 {
		return false, gorm.ErrInvalidData
	}
	result := dao.db.WithContext(ctx).
		Model(&model.BojunRetailOrder{}).
		Where("id = ? AND docno = ? AND oracle_retail_id IS NULL", localOrderID, order.DocNo).
		Updates(map[string]interface{}{
			"oracle_retail_id": order.OracleRetailID,
			"retailbilltype":   order.RetailBillType,
			"c_store_name":     order.StoreName,
			"order_phone":      order.OrderPhone,
			"paid_amount":      order.PaidAmount,
			"push_amount":      order.PushAmount,
			"is_to_shop":       order.IsToShop,
			"tot_amt_list":     order.TotalAmtList,
			"tot_amt_actual":   order.TotalAmtActual,
			"tot_amt_acc":      order.TotalAmtAcc,
			"tot_amt_acc1":     order.TotalAmtAcc1,
			"updated_at":       time.Now().Unix(),
		})
	return result.RowsAffected > 0, result.Error
}

func (dao *BojunRetailOrderDAO) UpdateCompletedAtIfEmpty(
	ctx context.Context,
	docNo string,
	completedAt time.Time,
) (bool, error) {
	if dao == nil || dao.db == nil || ctx == nil || docNo == "" || completedAt.IsZero() {
		return false, gorm.ErrInvalidData
	}
	result := dao.db.WithContext(ctx).
		Model(&model.BojunRetailOrder{}).
		Where("docno = ? AND completed_at IS NULL", docNo).
		Updates(map[string]interface{}{
			"completed_at": completedAt,
			"updated_at":   time.Now().Unix(),
		})
	return result.RowsAffected > 0, result.Error
}

// OpenBojunOrderRow reads the public projection directly. MySQL DECIMAL
// columns arrive as decimal text and never pass through float64.
type OpenBojunOrderRow struct {
	ID              uint
	OtherDocNo      string `gorm:"column:otherdocno"`
	DocNo           string `gorm:"column:docno"`
	OrderPhone      string
	BillDate        int `gorm:"column:billdate"`
	CompletedAt     *time.Time
	UpdatedAt       int
	StoreCode       string `gorm:"column:c_store_code"`
	StoreName       string `gorm:"column:c_store_name"`
	OrderTypeCode   string
	OrderTypeName   string
	TotalLines      int         `gorm:"column:tot_lines"`
	TotalAmtList    json.Number `gorm:"column:tot_amt_list"`
	TotalAmtActual  json.Number `gorm:"column:tot_amt_actual"`
	PaidAmount      json.Number
	PushAmount      json.Number
	AvgDiscount     json.Number
	RelatedNormalNo string `gorm:"column:related_normal_docno"`
	ItemsJSON       string
	PayItemsJSON    string
}

func (dao *BojunRetailOrderDAO) ListOpenOrders(
	ctx context.Context,
	query OpenBojunOrderQuery,
) ([]OpenBojunOrderRow, error) {
	if query.Limit <= 0 {
		return nil, gorm.ErrInvalidData
	}
	dbQuery, err := dao.openOrdersQuery(ctx, query)
	if err != nil {
		return nil, err
	}
	dbQuery = dbQuery.
		Select([]string{
			"id", "otherdocno", "docno", "order_phone", "billdate", "completed_at", "updated_at", "c_store_code", "c_store_name",
			"order_type_code", "order_type_name", "tot_lines", "tot_amt_list",
			"tot_amt_actual", "paid_amount", "push_amount", "avg_discount", "related_normal_docno", "items_json", "pay_items_json",
		})
	completedAtMode := !query.StartCompletedAt.IsZero()
	updatedAtMode := query.StartUpdatedAt > 0
	if completedAtMode && query.BeforeCompletedAt != nil && query.BeforeID > 0 {
		dbQuery = dbQuery.Where(
			"completed_at < ? OR (completed_at = ? AND id < ?)",
			*query.BeforeCompletedAt,
			*query.BeforeCompletedAt,
			query.BeforeID,
		)
	} else if updatedAtMode && query.BeforeUpdatedAt > 0 && query.BeforeID > 0 {
		dbQuery = dbQuery.Where(
			"updated_at < ? OR (updated_at = ? AND id < ?)",
			query.BeforeUpdatedAt,
			query.BeforeUpdatedAt,
			query.BeforeID,
		)
	} else if !completedAtMode && !updatedAtMode && query.BeforeBillDate > 0 && query.BeforeID > 0 {
		dbQuery = dbQuery.Where(
			"billdate < ? OR (billdate = ? AND id < ?)",
			query.BeforeBillDate,
			query.BeforeBillDate,
			query.BeforeID,
		)
	}

	orders := make([]OpenBojunOrderRow, 0)
	if completedAtMode {
		dbQuery = dbQuery.Order("completed_at DESC")
	} else if updatedAtMode {
		dbQuery = dbQuery.Order("updated_at DESC")
	} else {
		dbQuery = dbQuery.Order("billdate DESC")
	}
	err = dbQuery.Order("id DESC").Limit(query.Limit).Find(&orders).Error
	return orders, err
}

func (dao *BojunRetailOrderDAO) FindOpenOrderDetails(
	ctx context.Context,
	docNo string,
	storeCodes []string,
) (*model.BojunRetailOrder, error) {
	if dao == nil || dao.db == nil || ctx == nil || strings.TrimSpace(docNo) == "" {
		return nil, gorm.ErrInvalidData
	}
	var order model.BojunRetailOrder
	query := dao.db.WithContext(ctx).
		Select("docno", "c_store_code", "items_json", "pay_items_json").
		Where("docno = ?", strings.TrimSpace(docNo))
	if len(storeCodes) > 0 {
		query = query.Where("c_store_code IN ?", storeCodes)
	}
	err := query.First(&order).Error
	if err != nil {
		return nil, err
	}
	return &order, nil
}

func (dao *BojunRetailOrderDAO) MaxOpenOrderID(ctx context.Context, query OpenBojunOrderQuery) (uint, error) {
	dbQuery, err := dao.openOrdersQuery(ctx, query)
	if err != nil {
		return 0, err
	}
	var result struct {
		MaxID uint `gorm:"column:max_id"`
	}
	if err := dbQuery.Select("COALESCE(MAX(id), 0) AS max_id").Find(&result).Error; err != nil {
		return 0, err
	}
	return result.MaxID, nil
}

func (dao *BojunRetailOrderDAO) CountOpenOrders(ctx context.Context, query OpenBojunOrderQuery) (int64, error) {
	dbQuery, err := dao.openOrdersQuery(ctx, query)
	if err != nil {
		return 0, err
	}
	var total int64
	if err := dbQuery.Count(&total).Error; err != nil {
		return 0, err
	}
	return total, nil
}

func (dao *BojunRetailOrderDAO) openOrdersQuery(ctx context.Context, query OpenBojunOrderQuery) (*gorm.DB, error) {
	if dao == nil || dao.db == nil || ctx == nil {
		return nil, gorm.ErrInvalidData
	}
	completedAtMode := !query.StartCompletedAt.IsZero() || !query.EndCompletedAt.IsZero()
	updatedAtMode := query.StartUpdatedAt > 0 || query.EndUpdatedAt > 0
	billDateMode := query.StartBillDate > 0 || query.EndBillDate > 0
	if (!completedAtMode && !updatedAtMode && !billDateMode) || (completedAtMode && updatedAtMode) || (updatedAtMode && billDateMode) {
		return nil, gorm.ErrInvalidData
	}
	dbQuery := dao.db.WithContext(ctx).Model(&model.BojunRetailOrder{})
	if completedAtMode {
		if query.StartCompletedAt.IsZero() || !query.EndCompletedAt.After(query.StartCompletedAt) {
			return nil, gorm.ErrInvalidData
		}
		dbQuery = dbQuery.Where(
			"completed_at >= ? AND completed_at < ?",
			query.StartCompletedAt,
			query.EndCompletedAt,
		)
	} else if updatedAtMode {
		if query.StartUpdatedAt <= 0 || query.EndUpdatedAt <= query.StartUpdatedAt {
			return nil, gorm.ErrInvalidData
		}
		dbQuery = dbQuery.Where("updated_at >= ? AND updated_at < ?", query.StartUpdatedAt, query.EndUpdatedAt)
	}
	if billDateMode {
		if query.StartBillDate <= 0 || query.EndBillDate < query.StartBillDate {
			return nil, gorm.ErrInvalidData
		}
		dbQuery = dbQuery.Where("billdate BETWEEN ? AND ?", query.StartBillDate, query.EndBillDate)
	}
	if len(query.StoreCodes) > 0 {
		dbQuery = dbQuery.Where("c_store_code IN ?", query.StoreCodes)
	}
	if len(query.OrderTypes) > 0 {
		dbQuery = dbQuery.Where("order_type_code IN ?", query.OrderTypes)
	}
	if query.SnapshotMaxID != nil {
		dbQuery = dbQuery.Where("id <= ?", *query.SnapshotMaxID)
	}
	return dbQuery, nil
}
