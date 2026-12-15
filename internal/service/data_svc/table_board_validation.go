package data_svc

import (
	"context"
	"slices"
	"strings"
	"time"

	"gin-biz-web-api/internal/reportdataset"
	"gin-biz-web-api/internal/reportoracle"
	"gin-biz-web-api/internal/tableboard"
	"github.com/godror/godror"
)

type metricValidation struct {
	metric  tableboard.Metric
	period  string
	filters [][]tableboard.Filter
}

func (v metricValidation) check(rel boardRelation) ([]boardPredicate, error) {
	m := v.metric
	if err := validateMetricFields(m, rel); err != nil {
		return nil, err
	}
	var samples []boardPredicate
	for _, conditions := range v.filters {
		p, err := boardFilters(rel, append(slices.Clone(m.Filters), conditions...))
		if err != nil {
			return nil, err
		}
		if m.TimeFormat != "" && v.period != tableboard.PeriodFilterOnly {
			samples = append(samples, p)
		}
	}
	return samples, nil
}

func (v metricValidation) validate(ctx context.Context, rel boardRelation) error {
	samples, err := v.check(rel)
	if err != nil {
		return err
	}
	m := v.metric
	if len(samples) == 0 {
		return nil
	}
	return withBoardConnection(ctx, m.DatasourceID, func(ctx context.Context, conn *reportoracle.Adapter) error {
		for _, p := range samples {
			if err := checkBoardDaySamples(ctx, conn, m, rel, p); err != nil {
				return err
			}
		}
		return nil
	})
}

func ValidateBoardMappings(ctx context.Context, actor uint, layout tableboard.Layout) error {
	ctx, cancel := context.WithTimeout(ctx, 45*time.Second)
	defer cancel()
	for _, source := range layout.Sources {
		if err := withBoardConnection(ctx, source.DatasourceID, func(ctx context.Context, conn *reportoracle.Adapter) error {
			_, _, err := detailPlan(ctx, conn, actor, source)
			return err
		}); err != nil {
			return err
		}
	}
	return validateBoardMetricMappings(ctx, layout, func(r aggregateRequest) (boardRelation, error) {
		var rel boardRelation
		err := withBoardConnection(ctx, r.metric.DatasourceID, func(ctx context.Context, conn *reportoracle.Adapter) error {
			var err error
			rel, err = r.relation(ctx, conn, actor)
			return err
		})
		return rel, err
	})
}

func validateBoardMetricMappings(ctx context.Context, layout tableboard.Layout, lookup func(aggregateRequest) (boardRelation, error)) error {
	// Keep the concrete filter values and the period mode for sample validation.
	groups := map[string]*metricValidation{}
	seen := map[string]bool{}
	queue := func(m tableboard.Metric, filters []tableboard.Filter, period string) {
		// All calendar periods impose a predicate on the same time field.
		if period != tableboard.PeriodFilterOnly {
			period = ""
		}
		key := reportdataset.Hash([]any{m, filters, period})
		if seen[key] {
			return
		}
		seen[key] = true
		r := aggregateRequest{metric: m, filters: filters, period: period}
		group := reportdataset.Hash([]any{m, r.restrictionFields(), period})
		if groups[group] == nil {
			groups[group] = &metricValidation{metric: m, period: period}
		}
		groups[group].filters = append(groups[group].filters, filters)
	}
	bindings, err := layout.Bindings()
	if err != nil {
		return boardInvalid("%s", err)
	}
	// Check title-only and unused parameters against the same live field and scope policy.
	parameterFields := map[string][]tableboard.Filter{}
	for _, p := range layout.Parameters {
		parameterFields[p.MetricID] = append(parameterFields[p.MetricID], tableboard.Filter{Field: p.Field, Op: "EQ", Value: p.Value})
	}
	metrics := map[string]tableboard.Metric{}
	for _, m := range layout.Metrics {
		metrics[m.ID] = m
		resolved, err := bindings.ResolveMetric(m)
		if err != nil {
			return boardInvalid("%s", err)
		}
		queue(resolved, nil, "")
		if fields := parameterFields[m.ID]; len(fields) > 0 {
			resolved.Filters = append(slices.Clone(resolved.Filters), fields...)
			queue(resolved, nil, tableboard.PeriodFilterOnly)
		}
	}
	for _, s := range layout.Sections {
		for _, row := range s.Cells {
			for _, c := range row {
				if c.Kind != "formula" {
					continue
				}
				m, c, err := bindings.ForCell(metrics[c.MetricID], c)
				if err != nil {
					return err
				}
				queue(m, c.Filters, c.Period)
			}
		}
	}
	var relations boardRequestRelations
	for _, group := range groups {
		if err := ctx.Err(); err != nil {
			return err
		}
		r := aggregateRequest{metric: group.metric, period: group.period, filters: group.filters[0]}
		rel, err := relations.get(r, lookup)
		if err != nil {
			return err
		}
		if err := group.validate(ctx, rel); err != nil {
			return err
		}
	}
	return nil
}

// Date candidates use an explicit representation that the filter binder can read back.
func compileBoardCandidateQuery(m tableboard.Metric, field, search string, rel boardRelation) (string, []any, error) {
	col := quotedBoardField(field)
	expr := col
	typ := rel.fieldType(field)
	if typ == "DATE" || strings.HasPrefix(typ, "TIMESTAMP") {
		format := "YYYY-MM-DD HH24:MI:SS"
		if typ != "DATE" {
			format = `YYYY-MM-DD"T"HH24:MI:SS.FF9`
		}
		if strings.Contains(typ, "TIME ZONE") {
			format += "TZH:TZM"
		}
		expr = "TO_CHAR(" + col + ", '" + format + "')"
		// This field is listed for selection. It is not used to group an aggregate.
		m.Dimensions = slices.DeleteFunc(slices.Clone(m.Dimensions), func(d string) bool { return d == field })
	}
	if err := validateMetricFields(m, rel); err != nil {
		return "", nil, err
	}
	p, err := boardFilters(rel, m.Filters)
	if err != nil {
		return "", nil, err
	}
	p.parts = append(p.parts, col+" IS NOT NULL")
	if search != "" {
		p.parts = append(p.parts, "INSTR("+expr+", "+p.bind(search)+") > 0")
	}
	return "SELECT * FROM (SELECT DISTINCT " + expr + " FROM " + rel.from + p.where() + " ORDER BY 1) WHERE ROWNUM <= 200", p.args, nil
}

func BoardDimensionValues(ctx context.Context, actor uint, m tableboard.Metric, field, search string) ([]string, error) {
	return BoardDimensionValuesForLayout(ctx, actor, m, field, search, tableboard.Layout{})
}

func BoardDimensionValuesForLayout(ctx context.Context, actor uint, m tableboard.Metric, field, search string, layout tableboard.Layout) ([]string, error) {
	layout.Metrics = append(slices.Clone(layout.Metrics), m)
	bindings, err := layout.Bindings()
	if err != nil {
		return nil, boardInvalid("%s", err)
	}
	m, err = bindings.ResolveMetric(m)
	if err != nil {
		return nil, boardInvalid("%s", err)
	}
	if err := m.Validate(); err != nil {
		return nil, boardInvalid("%s", err)
	}
	if !slices.Contains(m.Dimensions, field) {
		return nil, boardInvalid("请选择指标维度")
	}
	values := []string{}
	err = withBoardConnection(ctx, m.DatasourceID, func(ctx context.Context, conn *reportoracle.Adapter) error {
		restricted := (aggregateRequest{metric: m, period: tableboard.PeriodFilterOnly}).restrictionFields()
		rel, err := NewReportBojunCatalogService().boardRelation(ctx, conn, actor, m, m.Fields(), restricted, false)
		if err != nil {
			return err
		}
		query, args, err := compileBoardCandidateQuery(m, field, search, rel)
		if err != nil {
			return err
		}
		rows, err := conn.QuerySelect(ctx, query, append(args, godror.NumberAsString())...)
		if err != nil {
			return err
		}
		defer rows.Close()
		for rows.Next() {
			var v string
			if err = rows.Scan(&v); err != nil {
				return err
			}
			values = append(values, v)
		}
		return rows.Err()
	})
	return values, err
}
