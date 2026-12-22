// Package tableboard defines the persisted layout and binding contract for personal boards.
package tableboard

import (
	"encoding/json"
	"errors"
	"fmt"
	"regexp"
	"slices"
	"strings"
	"unicode/utf8"

	"gin-biz-web-api/internal/reportdataset"
)

const (
	MaxSections    = 20
	MaxRows        = 100
	MaxColumns     = 32
	MaxCells       = 40_000
	MaxConfigBytes = 8 << 20
)

type Layout struct {
	Parameters []Parameter `json:"parameters,omitempty"`
	ReportDate string      `json:"reportDate,omitempty"`
	Metrics    []Metric    `json:"metrics,omitempty"`
	Sources    []Source    `json:"sources"`
	Sections   []Section   `json:"sections"`
	Foreground string      `json:"foreground"`
	Background string      `json:"background"`
}

type Source struct {
	ID           string   `json:"id"`
	Name         string   `json:"name"`
	DatasourceID uint     `json:"datasourceId"`
	Owner        string   `json:"owner"`
	TableName    string   `json:"tableName"`
	Fields       []string `json:"fields"`
	OrderBy      string   `json:"orderBy"`
	Limit        int      `json:"limit"`
}

type Section struct {
	RowGroups  []RowGroup `json:"rowGroups,omitempty"`
	HiddenRows []int      `json:"hiddenRows,omitempty"`
	ParentID   string     `json:"parentId,omitempty"`
	ID         string     `json:"id"`
	Title      string     `json:"title"`
	Cells      [][]Cell   `json:"cells"`
}

// RowGroup remembers physical rows even while they are visible. Without Rows,
// the group contains the entire inclusive, one-based range from First to Last.
type RowGroup struct {
	First int    `json:"first"`
	Last  int    `json:"last"`
	Name  string `json:"name,omitempty"`
	Rows  []int  `json:"rows,omitempty"`
}

type CellStyle struct {
	Foreground *string `json:"foreground,omitempty"`
	Background *string `json:"background,omitempty"`
}

func (s CellStyle) Validate() error {
	if (s.Foreground != nil && !color.MatchString(*s.Foreground)) || (s.Background != nil && !color.MatchString(*s.Background)) {
		return errors.New("单元格颜色需要使用六位十六进制色值")
	}
	return nil
}

type Cell struct {
	Style      *CellStyle                 `json:"style,omitempty"`
	Expression string                     `json:"expression,omitempty"`
	YearOffset int                        `json:"yearOffset,omitempty"`
	MetricID   string                     `json:"metricId,omitempty"`
	Period     string                     `json:"period,omitempty"`
	Filters    []Filter                   `json:"filters,omitempty"`
	Format     string                     `json:"format,omitempty"`
	Overrides  map[string]json.RawMessage `json:"overrides,omitempty"`
	Kind       string                     `json:"kind"`
	Text       string                     `json:"text"`
	SourceID   string                     `json:"sourceId,omitempty"`
	Field      string                     `json:"field,omitempty"`
	Row        int                        `json:"row"`
}

var (
	color = regexp.MustCompile(`^#[0-9a-fA-F]{6}$`)
	id    = regexp.MustCompile(`^[A-Za-z0-9][A-Za-z0-9_-]{0,79}$`)
)

func validName(value string) bool {
	return strings.TrimSpace(value) != "" && utf8.RuneCountInString(value) <= 100
}

func (s Source) Validate() error {
	if !id.MatchString(s.ID) || !validName(s.Name) || s.DatasourceID == 0 {
		return errors.New("请选择数据库连接并填写有效的数据源名称和标识")
	}
	if len(s.Fields) < 1 || len(s.Fields) > 32 || s.Limit < 1 || s.Limit > 100 {
		return errors.New("每个数据源需要选择 1 至 32 个字段，读取 1 至 100 行")
	}
	if _, err := reportdataset.Identifier(s.Owner); err != nil {
		return errors.New("表所属用户无效")
	}
	if _, err := reportdataset.Identifier(s.TableName); err != nil {
		return errors.New("表名无效")
	}
	seen := make(map[string]bool, len(s.Fields))
	for _, field := range s.Fields {
		normalized, err := reportdataset.Identifier(field)
		if err != nil || seen[normalized] {
			return errors.New("字段名无效或重复")
		}
		seen[normalized] = true
	}
	if !slices.Contains(s.Fields, s.OrderBy) {
		return errors.New("请从已选字段中选择排序字段")
	}
	return nil
}

func (l Layout) Validate() error {
	if err := ValidateReportDate(l.ReportDate); err != nil {
		return err
	}
	if !color.MatchString(l.Foreground) || !color.MatchString(l.Background) {
		return errors.New("颜色需要使用六位十六进制色值")
	}
	if len(l.Sections) < 1 || len(l.Sections) > MaxSections || l.Sources == nil || len(l.Sources) > 16 {
		return errors.New("看板需要 1 至 20 个区块和最多 16 个数据源")
	}
	sources := make(map[string]Source, len(l.Sources))
	for _, source := range l.Sources {
		if err := source.Validate(); err != nil {
			return err
		}
		if _, exists := sources[source.ID]; exists {
			return errors.New("数据源标识重复")
		}
		sources[source.ID] = source
	}
	metrics := make(map[string]Metric, len(l.Metrics))
	if len(l.Metrics) > 128 {
		return errors.New("每个看板最多支持128个指标")
	}
	bindings, err := l.Bindings()
	if err != nil {
		return err
	}
	for _, m := range l.Metrics {
		if _, exists := metrics[m.ID]; exists {
			return errors.New("指标标识重复")
		}
		resolved, err := bindings.ResolveMetric(m)
		if err != nil {
			return err
		}
		if err := resolved.Validate(); err != nil {
			return err
		}
		metrics[m.ID] = m
	}
	parents := make(map[string]string, len(l.Sections))
	total := 0
	for _, section := range l.Sections {
		if _, exists := parents[section.ID]; exists || !id.MatchString(section.ID) || !validName(section.Title) {
			return errors.New("区块标识重复或区块名称无效")
		}
		parents[section.ID] = section.ParentID
		if err := section.validateGrid(sources, metrics, bindings); err != nil {
			return fmt.Errorf("%s：%w", section.Title, err)
		}
		total += len(section.Cells) * len(section.Cells[0])
	}
	for _, section := range l.Sections {
		if section.ParentID != "" {
			if parent, exists := parents[section.ParentID]; !exists || parent != "" {
				return fmt.Errorf("%s：上级必须是已有的一级区块", section.Title)
			}
		}
	}
	if total > MaxCells {
		return fmt.Errorf("每个看板最多容纳 %d 个单元格", MaxCells)
	}
	return nil
}

// ValidateHiddenRows checks the one-based row numbers used by layouts and export snapshots.
func ValidateHiddenRows(hidden []int, rowCount int) error {
	seen := make(map[int]bool)
	for _, row := range hidden {
		if row < 1 || row > rowCount {
			return fmt.Errorf("隐藏行号 %d 超出区块行数范围", row)
		}
		if seen[row] {
			return fmt.Errorf("隐藏行号 %d 重复", row)
		}
		seen[row] = true
	}
	return nil
}

func (s Section) validateRowGroups() error {
	grouped := make(map[int]bool)
	for _, group := range s.RowGroups {
		if group.First < 1 || group.Last < group.First || group.Last > len(s.Cells) {
			return fmt.Errorf("行分组 %d 至 %d 的范围无效", group.First, group.Last)
		}
		if group.Name != "" && !validName(group.Name) {
			return errors.New("分组名称需要 1 至 100 个字符")
		}
		rows := group.Rows
		if rows == nil {
			rows = make([]int, group.Last-group.First+1)
			for i := range rows {
				rows[i] = group.First + i
			}
		} else if len(rows) == 0 || slices.Min(rows) != group.First || slices.Max(rows) != group.Last {
			return fmt.Errorf("行分组的成员与范围 %d 至 %d 不符", group.First, group.Last)
		}
		for _, row := range rows {
			if grouped[row] {
				return fmt.Errorf("第 %d 行属于多个行分组", row)
			}
			grouped[row] = true
		}
	}
	return nil
}

func (s Section) validateGrid(sources map[string]Source, metrics map[string]Metric, bindings Bindings) error {
	if len(s.Cells) < 1 || len(s.Cells) > MaxRows || len(s.Cells[0]) < 1 || len(s.Cells[0]) > MaxColumns {
		return errors.New("区块需要 1 至 100 行、1 至 32 列")
	}
	if err := ValidateHiddenRows(s.HiddenRows, len(s.Cells)); err != nil {
		return err
	}
	if err := s.validateRowGroups(); err != nil {
		return err
	}
	for r, row := range s.Cells {
		if len(row) != len(s.Cells[0]) {
			return errors.New("同一区块各行的列数需要一致")
		}
		for c, cell := range row {
			if cell.Style != nil {
				if err := cell.Style.Validate(); err != nil {
					return fmt.Errorf("%s：%w", Address(r, c), err)
				}
			}
			switch cell.Kind {
			case "text":
				if _, _, err := bindings.ResolveText(cell.Text); err != nil {
					return fmt.Errorf("%s：%w", Address(r, c), err)
				}
				if utf8.RuneCountInString(cell.Text) > 2000 {
					return fmt.Errorf("第 %d 行第 %d 列的文本超过 2000 字", r+1, c+1)
				}
			case "expression":
				if !validDisplayFormat(cell.Format) {
					return fmt.Errorf("%s 的展示格式无效", Address(r, c))
				}
			case "formula":
				if _, _, err := bindings.ForCell(metrics[cell.MetricID], cell); err != nil {
					return fmt.Errorf("%s：%w", Address(r, c), err)
				}
			case "field":
				source, exists := sources[cell.SourceID]
				if !exists || !slices.Contains(source.Fields, cell.Field) || cell.Row < 0 || cell.Row >= source.Limit {
					return fmt.Errorf("第 %d 行第 %d 列的绑定字段或数据行无效", r+1, c+1)
				}
			default:
				return errors.New("单元格类型无效")
			}
		}
	}
	_, err := CompileExpressions(s)
	return err
}
