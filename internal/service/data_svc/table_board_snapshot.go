package data_svc

import (
	"bytes"
	"encoding/csv"
	"errors"
	"math/big"
	"slices"
	"strconv"
	"strings"

	"gin-biz-web-api/internal/tableboard"
)

type BoardCellResult struct {
	SectionID string  `json:"sectionId"`
	Address   string  `json:"address"`
	Status    string  `json:"status"`
	Value     *string `json:"value"`
	Display   string  `json:"display"`
	Message   string  `json:"message,omitempty"`
	Start     string  `json:"start,omitempty"`
	End       string  `json:"end,omitempty"`
	Matched   int64   `json:"matched"`
}

type boardNumber struct {
	Raw    string
	Format string
}

// Format from the Oracle decimal string, preserving precision through rounding.
func boardDisplay(result BoardCellResult, format string) string {
	if result.Status == "error" {
		return "读取失败"
	}
	if result.Status == "null" || result.Value == nil {
		return "—"
	}
	value := *result.Value
	if format != "money_2" && format != "integer" && format != "percent_2" {
		return value
	}
	number, ok := new(big.Rat).SetString(value)
	if !ok {
		return value
	}
	if format == "percent_2" {
		return number.Mul(number, big.NewRat(100, 1)).FloatString(2) + "%"
	}
	digits := 0
	if format == "money_2" {
		digits = 2
	}
	whole, part, _ := strings.Cut(number.FloatString(digits), ".")
	sign := ""
	if strings.HasPrefix(whole, "-") {
		sign = "-"
		whole = whole[1:]
	}
	var display strings.Builder
	display.WriteString(sign)
	for i := range len(whole) {
		if i > 0 && (len(whole)-i)%3 == 0 {
			display.WriteByte(',')
		}
		display.WriteByte(whole[i])
	}
	if part != "" {
		display.WriteByte('.')
		display.WriteString(part)
	}
	return display.String()
}

// Preserve the relative order of roots and of each root's children, even
// when a saved layout places a child before its parent in the JSON array.
func orderedBoardSections(sections []tableboard.Section) ([]tableboard.Section, error) {
	children := map[string][]tableboard.Section{}
	for _, s := range sections {
		if s.ParentID != "" {
			children[s.ParentID] = append(children[s.ParentID], s)
		}
	}
	ordered := make([]tableboard.Section, 0, len(sections))
	for _, s := range sections {
		if s.ParentID == "" {
			ordered = append(ordered, s)
			ordered = append(ordered, children[s.ID]...)
		}
	}
	if len(ordered) != len(sections) {
		return nil, errors.New("看板区块缺少有效的一级上级")
	}
	return ordered, nil
}

// Assemble the downloadable rows and the API display values together. Legacy
// text and field cells retain their string type, including leading zeroes.
func BuildBoardSnapshot(layout tableboard.Layout, results []BoardCellResult) (BoardExport, error) {
	bindings, err := layout.Bindings()
	if err != nil {
		return BoardExport{}, err
	}
	metrics := map[string]tableboard.Metric{}
	for _, metric := range layout.Metrics {
		metrics[metric.ID] = metric
	}
	indices := make(map[[2]string]int, len(results))
	for i, r := range results {
		indices[[2]string{r.SectionID, r.Address}] = i
	}
	out := BoardExport{Foreground: layout.Foreground, Background: layout.Background}
	sections, err := orderedBoardSections(layout.Sections)
	if err != nil {
		return BoardExport{}, err
	}
	for _, section := range sections {
		sheet := BoardExportSheet{
			Title: section.Title, Numbers: map[string]boardNumber{},
			HiddenRows: slices.Clone(section.HiddenRows),
		}
		for row, cells := range section.Cells {
			values := make([]string, len(cells))
			for col, cell := range cells {
				address := tableboard.Address(row, col)
				if cell.Style != nil {
					if err := cell.Style.Validate(); err != nil {
						return BoardExport{}, err
					}
					palette := boardPalette{Foreground: layout.Foreground, Background: layout.Background}
					if cell.Style.Foreground != nil {
						palette.Foreground = *cell.Style.Foreground
					}
					if cell.Style.Background != nil {
						palette.Background = *cell.Style.Background
					}
					if sheet.Colors == nil {
						sheet.Colors = map[string]boardPalette{}
					}
					sheet.Colors[address] = palette
				}
				i, ok := indices[[2]string{section.ID, address}]
				if cell.Kind == "text" {
					if ok {
						values[col] = boardDisplay(results[i], "")
						results[i].Display = values[col]
					} else {
						text, _, err := bindings.ResolveText(cell.Text)
						if err != nil {
							return BoardExport{}, err
						}
						values[col] = text
					}
					continue
				}
				if !ok {
					return BoardExport{}, errors.New("单元格计算结果缺失")
				}
				result := &results[i]
				format := cell.Format
				if cell.Kind == "formula" {
					format = metrics[cell.MetricID].DisplayFormat(cell)
				}
				result.Display = boardDisplay(*result, format)
				values[col] = result.Display
				if (cell.Kind == "formula" || cell.Kind == "expression") && result.Status == "ok" && result.Value != nil {
					raw := *result.Value
					// Excel numbers have at most 15 significant decimal digits. Use the
					// displayed text for larger values so reopening the workbook stays exact.
					mantissa, _, _ := strings.Cut(strings.ToUpper(raw), "E")
					significant := strings.Trim(strings.ReplaceAll(strings.TrimLeft(mantissa, "+-"), ".", ""), "0")
					value, err := strconv.ParseFloat(raw, 64)
					if err != nil {
						continue
					}
					if len(significant) > 15 {
						if format != "percent_2" {
							continue
						}
						// Keep recurring ratios numeric when Excel's 15 digits reproduce the
						// exact displayed percentage, including its rounding at the boundary.
						raw = strconv.FormatFloat(value, 'g', 15, 64)
						rounded := *result
						rounded.Value = &raw
						if boardDisplay(rounded, format) != result.Display {
							continue
						}
					}
					sheet.Numbers[address] = boardNumber{Raw: raw, Format: format}
				}
			}
			sheet.Rows = append(sheet.Rows, values)
		}
		out.Sections = append(out.Sections, sheet)
	}
	return out, out.Validate()
}

func RenderBoardCSV(input BoardExport) ([]byte, error) {
	if err := input.Validate(); err != nil {
		return nil, err
	}
	var buf bytes.Buffer
	buf.WriteString("\xef\xbb\xbf")
	writer := csv.NewWriter(&buf)
	for _, section := range input.Sections {
		if err := writer.Write([]string{section.Title}); err != nil {
			return nil, err
		}
		for i, row := range section.Rows {
			if slices.Contains(section.HiddenRows, i+1) {
				continue
			}
			if err := writer.Write(row); err != nil {
				return nil, err
			}
		}
	}
	writer.Flush()
	return buf.Bytes(), writer.Error()
}
