package reportoracle

import (
	"context"
	"database/sql"
	"fmt"
	"sort"
	"strconv"
	"strings"
	"time"
	"unicode/utf8"

	"github.com/godror/godror"
)

type TmallDataset string

const (
	TmallOrders             TmallDataset = "orders"
	TmallSycm               TmallDataset = "sycm"
	TmallQztg               TmallDataset = "qztg"
	TmallRqtg               TmallDataset = "rqtg"
	TmallTot                TmallDataset = "tot"
	TmallQztgHourly         TmallDataset = "qztg_hourly"
	TmallRqtgHourly         TmallDataset = "rqtg_hourly"
	TmallSycmHourly         TmallDataset = "sycm_hourly"
	TmallSycmOverviewHourly TmallDataset = "sycm_overview_hourly"
)

type TmallQuery struct {
	StartTime string
	EndTime   string
	TimeField string
	BatchNo   string
	StartDate string
	EndDate   string
	Filters   map[string]string
	Offset    int
	PageSize  int
}

// TmallRow preserves Oracle column names, NULLs and exact decimal values.
type TmallRow map[string]any

type TmallColumn struct {
	Name       string `json:"name"`
	Comment    string `json:"comment"`
	DataType   string `json:"dataType"`
	Length     int    `json:"length"`
	Nullable   bool   `json:"nullable"`
	Filterable bool   `json:"filterable"`
	// CharacterLength enforces Oracle CHAR semantics in addition to the byte limit.
	CharacterLength int `json:"-"`
}

type tmallTable struct {
	name          string
	payDateLayout string // For a daily dataset, empty means PAY_DATE is an Oracle DATE.
	columns       []TmallColumn
}

func TmallColumns(dataset TmallDataset) []TmallColumn {
	return append([]TmallColumn(nil), tmallTables[dataset].columns...)
}

// NormalizeTmallQuery validates the fixed dataset, date range or hourly batch and
// documented dimensions before a pool is acquired or a query is executed.
func NormalizeTmallQuery(dataset TmallDataset, query TmallQuery) (TmallQuery, error) {
	table, ok := tmallTables[dataset]
	if !ok {
		return TmallQuery{}, fmt.Errorf("unknown tmall dataset")
	}
	query.StartDate, query.EndDate = strings.TrimSpace(query.StartDate), strings.TrimSpace(query.EndDate)
	query.BatchNo = strings.TrimSpace(query.BatchNo)
	if dataset == TmallOrders {
		var err error
		query, err = normalizeTmallOrdersTime(query)
		if err != nil {
			return TmallQuery{}, err
		}
	} else if query.StartTime != "" || query.EndTime != "" || query.TimeField != "" {
		return TmallQuery{}, fmt.Errorf("time range is only supported for realtime orders")
	} else if dataset == TmallRqtgHourly || dataset == TmallQztgHourly || dataset == TmallSycmHourly || dataset == TmallSycmOverviewHourly {
		if query.StartDate != "" || query.EndDate != "" {
			return TmallQuery{}, fmt.Errorf("startDate and endDate are not supported for hourly tmall datasets")
		}
		batch, err := time.Parse("200601021504", query.BatchNo)
		if err != nil || batch.Year() < 1 || batch.Minute() != 0 || batch.Format("200601021504") != query.BatchNo {
			return TmallQuery{}, fmt.Errorf("batchNo must identify the data hour in yyyyMMddHHmm format with minutes 00")
		}
	} else {
		if query.BatchNo != "" {
			return TmallQuery{}, fmt.Errorf("batchNo is only supported for hourly tmall datasets")
		}
		start, startErr := time.Parse("2006-01-02", query.StartDate)
		end, endErr := time.Parse("2006-01-02", query.EndDate)
		if startErr != nil || endErr != nil || start.Year() < 1 || end.Year() < 1 || end.Before(start) || end.Sub(start) > 30*24*time.Hour {
			return TmallQuery{}, fmt.Errorf("startDate and endDate must define at most 31 days in YYYY-MM-DD format")
		}
	}
	if query.PageSize < 1 || query.PageSize > 100 || query.Offset < 0 || query.Offset > 999*query.PageSize {
		return TmallQuery{}, fmt.Errorf("invalid tmall pagination")
	}
	filters := make(map[string]string, len(query.Filters))
	for name, value := range query.Filters {
		maxLength := 0
		maxCharacters := 0
		for _, column := range table.columns {
			if column.Name == name && column.Filterable {
				maxLength = column.Length
				maxCharacters = column.CharacterLength
				break
			}
		}
		value = strings.TrimSpace(value)
		if maxLength == 0 || value == "" || len(value) > maxLength || (maxCharacters > 0 && utf8.RuneCountInString(value) > maxCharacters) {
			return TmallQuery{}, fmt.Errorf("invalid tmall dimension filter %q", name)
		}
		filters[name] = value
	}
	query.Filters = filters
	return query, nil
}

func (adapter *Adapter) QueryTmall(ctx context.Context, dataset TmallDataset, query TmallQuery) ([]TmallRow, error) {
	if adapter == nil || adapter.db == nil || ctx == nil {
		return nil, fmt.Errorf("query tmall: missing connection or context")
	}
	query, err := NormalizeTmallQuery(dataset, query)
	if err != nil {
		return nil, err
	}
	statement, arguments := buildTmallQuery(dataset, query)
	arguments = append(arguments, godror.NumberAsString())
	started := time.Now()
	poolBefore := adapter.db.Stats()
	rows, err := adapter.db.QueryContext(ctx, statement, arguments...)
	if err != nil {
		return nil, adapter.tmallQueryError(ctx, dataset, "query", started, poolBefore, err)
	}
	result, err := readOpenQueryRows[TmallRow](rows, query.PageSize+1)
	if err != nil {
		return nil, adapter.tmallQueryError(ctx, dataset, "read", started, poolBefore, err)
	}
	return result, nil
}

func (adapter *Adapter) tmallQueryError(ctx context.Context, dataset TmallDataset, phase string, started time.Time, poolBefore sql.DBStats, err error) error {
	poolAfter := adapter.db.Stats()
	remaining := "none"
	if deadline, ok := ctx.Deadline(); ok {
		remaining = strconv.FormatInt(time.Until(deadline).Milliseconds(), 10)
	}
	// Elapsed covers execution and, for read failures, row consumption. Pool
	// deltas include all concurrent users of this Oracle pool, not just this call.
	return fmt.Errorf("%s tmall %s: %w; phase=%s elapsed_ms=%d deadline_remaining_ms=%s "+
		"oracle_pool_metrics_scope=pool_global oracle_pool_max_open=%d oracle_pool_open=%d oracle_pool_in_use=%d oracle_pool_idle=%d "+
		"oracle_pool_wait_count_delta=%d oracle_pool_wait_duration_delta_ms=%d",
		phase, dataset, err, phase, time.Since(started).Milliseconds(), remaining,
		poolAfter.MaxOpenConnections, poolAfter.OpenConnections, poolAfter.InUse, poolAfter.Idle,
		poolAfter.WaitCount-poolBefore.WaitCount, (poolAfter.WaitDuration - poolBefore.WaitDuration).Milliseconds())
}

func buildTmallQuery(dataset TmallDataset, query TmallQuery) (string, []any) {
	table := tmallTables[dataset]
	projection := make([]string, 0, len(table.columns))
	for _, column := range table.columns {
		expression := "a." + column.Name
		if column.DataType == "DATE" {
			expression = "TO_CHAR(" + expression + ", 'YYYY-MM-DD HH24:MI:SS') AS " + column.Name
		}
		projection = append(projection, expression)
	}
	source := "\nFROM " + table.name + " a"
	var arguments []any
	orderBy := "a.ID"
	if query.TimeField != "" {
		timeColumn := "a." + strings.ToUpper(query.TimeField)
		source += "\nWHERE " + timeColumn + " >= TO_DATE(:1, 'YYYY-MM-DD HH24:MI:SS') AND " + timeColumn + " < TO_DATE(:2, 'YYYY-MM-DD HH24:MI:SS')"
		arguments = []any{query.StartTime, query.EndTime}
		orderBy = timeColumn + ", a.ID"
	} else if query.BatchNo != "" {
		source += "\nWHERE a.BATCH_NO = :1"
		arguments = []any{query.BatchNo}
	} else {
		start, _ := time.Parse("2006-01-02", query.StartDate)
		end, _ := time.Parse("2006-01-02", query.EndDate)
		layout := table.payDateLayout
		if layout == "" {
			source += "\nWHERE a.PAY_DATE >= TO_DATE(:1, 'YYYY-MM-DD') AND a.PAY_DATE < TO_DATE(:2, 'YYYY-MM-DD')"
			layout = time.DateOnly
		} else {
			source += "\nWHERE a.PAY_DATE >= :1 AND a.PAY_DATE < :2"
		}
		arguments = []any{start.Format(layout), end.AddDate(0, 0, 1).Format(layout)}
		orderBy = "a.PAY_DATE, a.ID"
	}
	names := make([]string, 0, len(query.Filters))
	for name := range query.Filters {
		names = append(names, name)
	}
	sort.Strings(names)
	for _, name := range names {
		arguments = append(arguments, query.Filters[name])
		source += fmt.Sprintf("\n  AND a.%s = :%d", name, len(arguments))
	}
	source += fmt.Sprintf("\nORDER BY %s\nOFFSET :%d ROWS FETCH NEXT :%d ROWS ONLY", orderBy, len(arguments)+1, len(arguments)+2)
	arguments = append(arguments, query.Offset, query.PageSize+1)
	columns := strings.Join(projection, ", ")
	if dataset == TmallQztg && query.Offset > 0 {
		// Sort and skip narrow keys, then fetch the wide rows from the same snapshot.
		return "SELECT /*+ LEADING(p a) USE_NL(a) */ " + columns +
			"\nFROM (\nSELECT a.ROWID AS PAGE_ROWID, a.PAY_DATE, a.ID" + source +
			"\n) p\nJOIN " + table.name + " a ON a.ROWID = p.PAGE_ROWID" +
			"\nORDER BY p.PAY_DATE, p.ID", arguments
	}
	return "SELECT " + columns + source, arguments
}
