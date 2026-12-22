package data_svc

import (
	"context"
	"errors"
	"fmt"
	"sort"
	"time"

	"gin-biz-web-api/internal/openapiadapter"
	"gin-biz-web-api/internal/reportoracle"
	"gin-biz-web-api/internal/requestbody"
	"gin-biz-web-api/model"
	"gin-biz-web-api/pkg/database"
)

var (
	ErrOpenTmallForbidden    = errors.New("open tmall: forbidden")
	ErrOpenTmallInvalidQuery = errors.New("open tmall: invalid query")
	ErrOpenTmallUnavailable  = errors.New("open tmall: unavailable")
)

const openTmallQueryTimeout = 10 * time.Second

type openTmallQuery func(context.Context, reportoracle.TmallDataset, reportoracle.TmallQuery) ([]reportoracle.TmallRow, error)

type OpenTmallQueryService struct {
	query       openTmallQuery
	permissions openBojunQueryPermissionReader
	now         func() time.Time
}

type OpenTmallQueryDTO struct {
	Items      []reportoracle.TmallRow  `json:"items"`
	Pagination OpenBojunQueryPagination `json:"pagination"`
}

func NewOpenTmallQueryService() *OpenTmallQueryService {
	return newOpenTmallQueryService(func(ctx context.Context, dataset reportoracle.TmallDataset, query reportoracle.TmallQuery) ([]reportoracle.TmallRow, error) {
		var rows []reportoracle.TmallRow
		// Reuse the environment Oracle pool, configuration rotation and release lifecycle.
		err := withOracleOperationConnection(ctx, openTmallQueryTimeout, func(queryCtx context.Context, adapter *reportoracle.Adapter) error {
			var err error
			rows, err = adapter.QueryTmall(queryCtx, dataset, query)
			return err
		})
		return rows, err
	}, newAccountPermissionChecker(database.DB), time.Now)
}

func newOpenTmallQueryService(query openTmallQuery, permissions openBojunQueryPermissionReader, now func() time.Time) *OpenTmallQueryService {
	if query == nil || permissions == nil || now == nil {
		panic("open tmall service: nil dependency")
	}
	return &OpenTmallQueryService{query: query, permissions: permissions, now: now}
}

func (service *OpenTmallQueryService) Query(ctx context.Context, actor uint, dataset reportoracle.TmallDataset, request requestbody.OpenTmallQueryRequest) (*OpenTmallQueryDTO, error) {
	if ctx == nil {
		return nil, ErrOpenTmallInvalidQuery
	}
	permission := ""
	switch dataset {
	case reportoracle.TmallSycm, reportoracle.TmallSycmHourly, reportoracle.TmallSycmOverviewHourly:
		permission = model.PermissionTmallSycmRead
	case reportoracle.TmallQztg, reportoracle.TmallQztgHourly:
		permission = model.PermissionTmallQztgRead
	case reportoracle.TmallRqtg, reportoracle.TmallRqtgHourly:
		permission = model.PermissionTmallRqtgRead
	case reportoracle.TmallOrders:
		permission = model.PermissionTmallOrdersRead
	case reportoracle.TmallTot:
		permission = model.PermissionTmallTotRead
	default:
		return nil, ErrOpenTmallInvalidQuery
	}
	if actor == 0 {
		return nil, ErrOpenTmallForbidden
	}
	allowed, err := service.permissions.HasPermission(ctx, actor, permission, service.now().UTC())
	if err != nil {
		return nil, fmt.Errorf("%w: authorize: %w", ErrOpenTmallUnavailable, err)
	}
	if !allowed {
		return nil, ErrOpenTmallForbidden
	}
	pagination, err := normalizeOpenBojunQueryPagination(request.Page, request.PageSize)
	if err != nil {
		return nil, fmt.Errorf("%w: %w", ErrOpenTmallInvalidQuery, err)
	}
	query, err := reportoracle.NormalizeTmallQuery(dataset, reportoracle.TmallQuery{
		StartDate: request.StartDate, EndDate: request.EndDate, BatchNo: request.BatchNo, Filters: request.Filters,
		StartTime: request.StartTime, EndTime: request.EndTime, TimeField: request.TimeField,
		Offset: (pagination.Page - 1) * pagination.PageSize, PageSize: pagination.PageSize,
	})
	if err != nil {
		return nil, fmt.Errorf("%w: %w", ErrOpenTmallInvalidQuery, err)
	}
	queryCtx, cancel := context.WithTimeout(ctx, openTmallQueryTimeout)
	defer cancel()
	started := time.Now()
	rows, err := service.query(queryCtx, dataset, query)
	if err != nil {
		return nil, openTmallQueryFailure(queryCtx, dataset, query, started, err)
	}
	pagination.HasMore = len(rows) > pagination.PageSize
	if pagination.HasMore {
		rows = rows[:pagination.PageSize]
	}
	if rows == nil {
		rows = []reportoracle.TmallRow{}
	}
	for _, row := range rows {
		delete(row, "ITEM_NO")
		if dataset == reportoracle.TmallOrders && !openapiadapter.IsSourceResponse(ctx) {
			for name := range row {
				if reportoracle.TmallOrderDefaultHidden(name) {
					delete(row, name)
				}
			}
		}
	}
	return &OpenTmallQueryDTO{Items: rows, Pagination: pagination}, nil
}

// Only normalized query shape is diagnostic. Filter values can contain order
// identifiers or other business data and must not be copied into error mail.
func openTmallQueryFailure(ctx context.Context, dataset reportoracle.TmallDataset, query reportoracle.TmallQuery, started time.Time, err error) error {
	names := make([]string, 0, len(query.Filters))
	for name := range query.Filters {
		names = append(names, name)
	}
	sort.Strings(names)
	start, end := query.StartDate, query.EndDate
	if query.TimeField != "" {
		start, end = query.StartTime, query.EndTime
	}
	return fmt.Errorf("%w: query: %w (dataset=%s time_field=%q start=%q end=%q batch_no=%q page=%d page_size=%d offset=%d filter_fields=%v service_elapsed_ms=%d query_budget_ms=%d query_context_error=%v)",
		ErrOpenTmallUnavailable, err, dataset, query.TimeField, start, end, query.BatchNo,
		query.Offset/query.PageSize+1, query.PageSize, query.Offset, names,
		time.Since(started).Milliseconds(), openTmallQueryTimeout.Milliseconds(), ctx.Err())
}
