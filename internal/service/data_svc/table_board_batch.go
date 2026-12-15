package data_svc

import (
	"context"
	"database/sql"
	"slices"
	"strings"
	"time"

	"gin-biz-web-api/internal/reportdataset"
	"gin-biz-web-api/internal/reportoracle"
	"gin-biz-web-api/internal/tableboard"
	"github.com/godror/godror"
)

const maxBoardBatchMetrics = 32

func boardAggregateBatchShape(r aggregateRequest) (string, bool) {
	m := r.metric
	if r.period != tableboard.PeriodFilterOnly || r.yearOffset != 0 || m.BojunTableID != 0 ||
		!slices.Contains([]string{"SUM", "AVG", "COUNT", "COUNT_DISTINCT"}, m.Aggregate) {
		return "", false
	}
	if (r.groupField == "") != (len(r.groupValues) == 0) || len(r.groupValues) > 500 ||
		(r.groupField != "" && !slices.Contains(m.Dimensions, r.groupField)) {
		return "", false
	}
	// Preserve the exact dimension strings, including VARCHAR2 trailing spaces.
	values := append([]string(nil), r.groupValues...)
	slices.Sort(values)
	return reportdataset.Hash([]any{m.DatasourceID, m.Owner, m.TableName, r.groupField, slices.Compact(values)}), true
}

func compileBoardAggregateBatch(requests []aggregateRequest, rel boardRelation) (string, []any, error) {
	if len(requests) < 2 || len(requests) > maxBoardBatchMetrics || rel.scopeField != "" || len(rel.args) != 0 {
		return "", nil, boardInvalid("指标不适合同批汇总")
	}
	first := requests[0]
	shape, ok := boardAggregateBatchShape(first)
	if !ok {
		return "", nil, boardInvalid("指标不适合同批汇总")
	}
	conditions := make([][]tableboard.Filter, len(requests))
	for i, r := range requests {
		if current, eligible := boardAggregateBatchShape(r); !eligible || current != shape {
			return "", nil, boardInvalid("指标来源或分组不一致")
		}
		if err := validateMetricFields(r.metric, rel); err != nil {
			return "", nil, err
		}
		for _, f := range r.filters {
			if !slices.Contains(r.metric.Dimensions, f.Field) {
				return "", nil, boardInvalid("单元格筛选字段不是已选维度")
			}
		}
		conditions[i] = append(slices.Clone(r.metric.Filters), r.filters...)
	}
	// Shared conditions belong in WHERE so the database can restrict the input
	// before computing multiple aggregates, including scalar IS NULL selections.
	common := slices.Clone(conditions[0])
	for _, filters := range conditions[1:] {
		common = slices.DeleteFunc(common, func(f tableboard.Filter) bool { return !slices.Contains(filters, f) })
	}
	where, err := boardFilters(rel, common)
	if err != nil {
		return "", nil, err
	}
	columns := make([]string, 0, 2*len(requests)+1)
	grouping := ""
	if first.groupField != "" {
		field := quotedBoardField(first.groupField)
		binds := make([]string, 0, len(first.groupValues))
		for _, value := range first.groupValues {
			v, e := reportoracle.OperationValue(rel.fieldType(first.groupField), value)
			if e != nil || v == nil {
				return "", nil, boardInvalid("维度值格式无效")
			}
			binds = append(binds, where.bind(v))
		}
		where.parts = append(where.parts, field+" IN ("+strings.Join(binds, ", ")+")")
		columns = append(columns, field)
		grouping = " GROUP BY " + field
	}
	for i, r := range requests {
		filters := slices.DeleteFunc(conditions[i], func(f tableboard.Filter) bool { return slices.Contains(common, f) })
		// Continue numbering named parameters across WHERE and every CASE.
		rel.args = where.args
		p, err := boardFilters(rel, filters)
		if err != nil {
			return "", nil, err
		}
		where.args = p.args
		conditional := func(value string) string {
			if len(p.parts) == 0 {
				return value
			}
			return "CASE WHEN " + strings.Join(p.parts, " AND ") + " THEN " + value + " END"
		}
		matched := "COUNT(" + conditional("1") + ")"
		value := matched
		switch r.metric.Aggregate {
		case "SUM", "AVG":
			value = r.metric.Aggregate + "(" + conditional(quotedBoardField(r.metric.ValueField)) + ")"
		case "COUNT_DISTINCT":
			value = "COUNT(DISTINCT " + conditional(quotedBoardField(r.metric.ValueField)) + ")"
		}
		columns = append(columns, matched, value)
	}
	return "SELECT " + strings.Join(columns, ", ") + " FROM " + rel.from + where.where() + grouping, where.args, nil
}

func executeBoardAggregateBatch(ctx context.Context, actor uint, requests []aggregateRequest, asOf time.Time, relations *boardRequestRelations) ([]map[string]BoardCellResult, error) {
	if len(requests) < 2 || len(requests) > maxBoardBatchMetrics {
		return nil, boardInvalid("指标不适合同批汇总")
	}
	first := requests[0]
	if _, ok := boardAggregateBatchShape(first); !ok {
		return nil, boardInvalid("指标不适合同批汇总")
	}
	for _, r := range requests {
		if _, _, err := r.metric.ReportBounds(r.period, asOf, r.reportDate, r.yearOffset); err != nil {
			return nil, err
		}
	}
	var out []map[string]BoardCellResult
	err := withBoardConnection(ctx, first.metric.DatasourceID, func(ctx context.Context, conn *reportoracle.Adapter) error {
		rel, err := relations.get(first, func(r aggregateRequest) (boardRelation, error) { return r.relation(ctx, conn, actor) })
		if err != nil {
			return err
		}
		query, args, err := compileBoardAggregateBatch(requests, rel)
		if err != nil {
			return err
		}
		rows, err := conn.QuerySelect(ctx, query, append(args, godror.NumberAsString())...)
		if err != nil {
			return err
		}
		defer rows.Close()
		out, err = readBoardAggregateBatch(rows, requests, rel)
		return err
	})
	return out, err
}

func readBoardAggregateBatch(rows *sql.Rows, requests []aggregateRequest, rel boardRelation) ([]map[string]BoardCellResult, error) {
	first := requests[0]
	keys := first.groupValues
	if first.groupField == "" {
		keys = []string{""}
	}
	fieldType := rel.fieldType(first.groupField)
	originals := make(map[string][]string, len(keys))
	for _, k := range keys {
		canonical := boardGroupKey(k, fieldType)
		originals[canonical] = append(originals[canonical], k)
	}
	out := make([]map[string]BoardCellResult, len(requests))
	matched := make([]int64, len(requests))
	amounts := make([]sql.NullString, len(requests))
	var group string
	dest := make([]any, 0, len(requests)*2+1)
	if first.groupField != "" {
		dest = append(dest, &group)
	}
	zero := boardAggregateResult(0, sql.NullString{})
	for i := range requests {
		out[i] = make(map[string]BoardCellResult, len(keys))
		for _, key := range keys {
			out[i][key] = zero
		}
		dest = append(dest, &matched[i], &amounts[i])
	}
	for rows.Next() {
		if err := rows.Scan(dest...); err != nil {
			return nil, err
		}
		keys := originals[boardGroupKey(group, fieldType)]
		for i := range requests {
			result := boardAggregateResult(matched[i], amounts[i])
			for _, k := range keys {
				out[i][k] = result
			}
		}
	}
	if err := rows.Err(); err != nil {
		return nil, err
	}
	return out, nil
}
