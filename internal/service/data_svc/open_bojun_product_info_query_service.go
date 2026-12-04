package data_svc

import (
	"context"
	"errors"
	"fmt"
	"time"

	"gin-biz-web-api/internal/reportoracle"
	"gin-biz-web-api/internal/requestbody"
	"gin-biz-web-api/model"
	"gin-biz-web-api/pkg/database"
)

var (
	ErrOpenBojunProductInfoForbidden    = errors.New("open bojun product info: forbidden")
	ErrOpenBojunProductInfoInvalidQuery = errors.New("open bojun product info: invalid query")
	ErrOpenBojunProductInfoUnavailable  = errors.New("open bojun product info: unavailable")
)

type OpenBojunProductInfoQueryService struct {
	provider    *OpenBojunOracleProvider
	permissions openBojunQueryPermissionReader
	now         func() time.Time
}

// OpenBojunProductInfoDTO 的字段含义以 DIM_PRODUCT_INFO_INTERFACE 的列备注为准。
// 字段类型取自 Oracle 查询元数据，日期时间不附加数据库未提供的时区。
type OpenBojunProductInfoDTO = reportoracle.BojunProductInfoRow

type OpenBojunProductInfoQueryDTO struct {
	Items      []OpenBojunProductInfoDTO `json:"items"`
	Pagination OpenBojunQueryPagination  `json:"pagination"`
}

func NewOpenBojunProductInfoQueryService(provider *OpenBojunOracleProvider) *OpenBojunProductInfoQueryService {
	return newOpenBojunProductInfoQueryService(provider, newAccountPermissionChecker(database.DB), time.Now)
}

func newOpenBojunProductInfoQueryService(provider *OpenBojunOracleProvider, permissions openBojunQueryPermissionReader, now func() time.Time) *OpenBojunProductInfoQueryService {
	if provider == nil || permissions == nil || now == nil {
		panic("open bojun product info query service: nil dependency")
	}
	return &OpenBojunProductInfoQueryService{provider: provider, permissions: permissions, now: now}
}

func (service *OpenBojunProductInfoQueryService) Query(ctx context.Context, actorUserID uint, request requestbody.OpenBojunProductInfoQueryRequest) (*OpenBojunProductInfoQueryDTO, error) {
	if ctx == nil {
		return nil, ErrOpenBojunProductInfoInvalidQuery
	}
	if actorUserID == 0 {
		return nil, ErrOpenBojunProductInfoForbidden
	}
	// 与现有商品查询保持相同权限。
	allowed, err := service.permissions.HasPermission(ctx, actorUserID, model.PermissionBojunOrderRead, service.now().UTC())
	if err != nil {
		return nil, fmt.Errorf("%w: authorize: %w", ErrOpenBojunProductInfoUnavailable, err)
	}
	if !allowed {
		return nil, ErrOpenBojunProductInfoForbidden
	}
	query := reportoracle.BojunProductInfoQuery{ProductCode: request.ProductCode, ProductColor: request.ProductColor, ProductName: request.ProductName}
	if len(query.ProductColor) > 20 || len(query.ProductName) > 20 {
		return nil, ErrOpenBojunProductInfoInvalidQuery
	}
	productFilters := 0
	for _, values := range []*[]string{&query.ProductCode, &query.ProductColor, &query.ProductName} {
		normalized, err := normalizeOpenBojunStockProductValues(*values)
		if err != nil {
			return nil, ErrOpenBojunProductInfoInvalidQuery
		}
		*values = normalized
		if len(normalized) > 0 {
			productFilters++
		}
	}
	if productFilters > 1 {
		return nil, ErrOpenBojunProductInfoInvalidQuery
	}
	// 全量商品可继续翻页，不受库存查询的第 1000 页上限限制。
	pagination, err := normalizeOpenBojunQueryPaginationWithMaxPage(request.Page, request.PageSize, int(^uint(0)>>1)/100)
	if err != nil {
		return nil, fmt.Errorf("%w: %v", ErrOpenBojunProductInfoInvalidQuery, err)
	}
	query.Offset, query.PageSize = (pagination.Page-1)*pagination.PageSize, pagination.PageSize
	queryCtx, cancel := context.WithTimeout(ctx, service.provider.queryTimeout(10*time.Second))
	defer cancel()
	connection, err := service.provider.connection(queryCtx)
	if err != nil {
		return nil, fmt.Errorf("%w: %w", ErrOpenBojunProductInfoUnavailable, err)
	}
	rows, err := connection.QueryBojunProductInfos(queryCtx, query)
	if err != nil {
		return nil, fmt.Errorf("%w: query: %w", ErrOpenBojunProductInfoUnavailable, err)
	}
	pagination.HasMore = len(rows) > pagination.PageSize
	if pagination.HasMore {
		rows = rows[:pagination.PageSize]
	}
	if rows == nil {
		rows = []OpenBojunProductInfoDTO{}
	}
	return &OpenBojunProductInfoQueryDTO{Items: rows, Pagination: pagination}, nil
}
