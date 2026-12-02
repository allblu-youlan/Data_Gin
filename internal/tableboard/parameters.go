package tableboard

import (
	"errors"
	"fmt"
	"regexp"
	"slices"
	"strings"
)

type Parameter struct {
	ID       string `json:"id"`
	Label    string `json:"label"`
	Value    string `json:"value"`
	MetricID string `json:"metricId"`
	Field    string `json:"field"`
}

type parameterBinding struct {
	parameter Parameter
	source    Metric
}

// Bindings resolves parameter references against their original source mapping.
type Bindings map[string]parameterBinding

func (l Layout) Bindings() (Bindings, error) {
	if len(l.Parameters) > 128 {
		return nil, errors.New("看板最多支持128个参数")
	}
	if len(l.Parameters) == 0 {
		return nil, nil
	}
	metrics := make(map[string]Metric, len(l.Metrics))
	for _, m := range l.Metrics {
		metrics[m.ID] = m
	}
	out := make(Bindings, len(l.Parameters))
	for _, p := range l.Parameters {
		if !id.MatchString(p.ID) || !validName(p.Label) || p.Value == "" || len(p.Value) > 1024 || !validField(p.Field) {
			return nil, errors.New("参数标识、名称、字段或取值无效")
		}
		if _, exists := out[p.ID]; exists {
			return nil, fmt.Errorf("参数标识 %s 重复", p.ID)
		}
		m, ok := metrics[p.MetricID]
		if !ok {
			return nil, fmt.Errorf("参数 %s 引用的指标不存在", p.ID)
		}
		out[p.ID] = parameterBinding{p, m}
	}
	return out, nil
}

func (b Bindings) filters(m Metric, filters []Filter) ([]Filter, error) {
	out := filters
	cloned := false
	for i, f := range filters {
		if f.ParameterID == "" {
			continue
		}
		ref, ok := b[f.ParameterID]
		if !ok {
			return nil, fmt.Errorf("筛选参数 %s 不存在", f.ParameterID)
		}
		if f.Value != "" || ref.parameter.Field != f.Field || ref.source.DatasourceID != m.DatasourceID ||
			ref.source.Owner != m.Owner || ref.source.TableName != m.TableName || ref.source.BojunTableID != m.BojunTableID {
			return nil, fmt.Errorf("参数 %s 需要绑定同一连接、表及字段，且不能同时指定固定值", f.ParameterID)
		}
		if !cloned {
			out = slices.Clone(filters)
			cloned = true
		}
		out[i].Value = ref.parameter.Value
		out[i].ParameterID = ""
	}
	return out, nil
}

func (b Bindings) ResolveMetric(m Metric) (Metric, error) {
	resolved, err := b.filters(m, m.Filters)
	m.Filters = resolved
	return m, err
}

// Resolve overrides before checking where inherited or custom bindings point.
func (b Bindings) ForCell(m Metric, cell Cell) (Metric, Cell, error) {
	effective, err := m.Effective(cell.Overrides)
	if err != nil {
		return Metric{}, cell, err
	}
	effective, err = b.ResolveMetric(effective)
	if err != nil {
		return Metric{}, cell, err
	}
	cell.Filters, err = b.filters(effective, cell.Filters)
	if err != nil {
		return Metric{}, cell, err
	}
	cell.Overrides = nil
	effective, err = effective.ForCell(cell)
	return effective, cell, err
}

var parameterToken = regexp.MustCompile(`\{\{([A-Za-z0-9][A-Za-z0-9_-]{0,79})\}\}`)

func (b Bindings) ResolveText(template string) (string, bool, error) {
	if !strings.Contains(template, "{{") {
		return template, false, nil
	}
	var err error
	var used bool
	result := parameterToken.ReplaceAllStringFunc(template, func(token string) string {
		used = true
		key := token[2 : len(token)-2]
		if ref, ok := b[key]; ok {
			return ref.parameter.Value
		}
		err = fmt.Errorf("文本引用的参数 %s 不存在", key)
		return token
	})
	return result, used, err
}
