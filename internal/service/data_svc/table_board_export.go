package data_svc

import (
	"fmt"
	"regexp"
	"strconv"
	"unicode/utf8"

	"gin-biz-web-api/internal/tableboard"

	"github.com/xuri/excelize/v2"
)

type boardPalette struct {
	Foreground string `json:"foreground"`
	Background string `json:"background"`
}
type BoardExportSheet struct {
	HiddenRows []int                   `json:"hiddenRows,omitempty"`
	Colors     map[string]boardPalette `json:"colors,omitempty"`
	Title      string                  `json:"title"`
	Rows       [][]string              `json:"rows"`
	Numbers    map[string]boardNumber  `json:"numbers,omitempty"`
}
type BoardExport struct {
	Foreground string             `json:"foreground"`
	Background string             `json:"background"`
	Sections   []BoardExportSheet `json:"sections"`
}

var boardExportColor = regexp.MustCompile("^#[0-9a-fA-F]{6}$")

func (input BoardExport) Validate() error {
	if len(input.Sections) < 1 || len(input.Sections) > tableboard.MaxSections || !boardExportColor.MatchString(input.Foreground) || !boardExportColor.MatchString(input.Background) {
		return fmt.Errorf("区块数或看板配色无效")
	}
	count := 0
	for _, section := range input.Sections {
		if len(section.Rows) < 1 || len(section.Rows) > tableboard.MaxRows || utf8.RuneCountInString(section.Title) > 100 {
			return fmt.Errorf("区块名称或行数超出限制")
		}
		if err := tableboard.ValidateHiddenRows(section.HiddenRows, len(section.Rows)); err != nil {
			return err
		}
		for address, colors := range section.Colors {
			col, row, err := excelize.CellNameToCoordinates(address)
			if err != nil || row < 1 || row > len(section.Rows) || col < 1 || col > len(section.Rows[row-1]) || !boardExportColor.MatchString(colors.Foreground) || !boardExportColor.MatchString(colors.Background) {
				return fmt.Errorf("单元格 %s 的导出配色无效", address)
			}
		}
		for _, row := range section.Rows {
			count += len(row)
			if len(row) < 1 || len(row) > tableboard.MaxColumns || count > tableboard.MaxCells {
				return fmt.Errorf("看板单元格数量超出限制")
			}
			for _, v := range row {
				if utf8.RuneCountInString(v) > 32767 {
					return fmt.Errorf("单元格超过 Excel 字数限制")
				}
			}
		}
	}
	return nil
}

func RenderBoardXLSX(input BoardExport) ([]byte, error) {
	if err := input.Validate(); err != nil {
		return nil, err
	}
	book := excelize.NewFile()
	defer book.Close()
	type styleKey struct {
		palette      boardPalette
		numberFormat string
	}
	styles := map[styleKey]int{}
	numberFormats := map[string]string{"money_2": "#,##0.00", "integer": "#,##0", "percent_2": "0.00%"}
	getStyle := func(palette boardPalette, format string) (int, error) {
		key := styleKey{palette, numberFormats[format]}
		if id, ok := styles[key]; ok {
			return id, nil
		}
		style := excelize.Style{
			Font:      &excelize.Font{Color: palette.Foreground[1:]},
			Fill:      excelize.Fill{Type: "pattern", Pattern: 1, Color: []string{palette.Background[1:]}},
			Alignment: &excelize.Alignment{WrapText: true},
		}
		if key.numberFormat != "" {
			style.CustomNumFmt = &key.numberFormat
		}
		id, err := book.NewStyle(&style)
		if err == nil {
			styles[key] = id
		}
		return id, err
	}
	defaults := boardPalette{input.Foreground, input.Background}
	baseID, err := getStyle(defaults, "")
	if err != nil {
		return nil, err
	}
	for i, section := range input.Sections {
		// The numeric prefix disambiguates repeated titles even after sanitizing.
		name := truncateMallWeatherExportRunes(strconv.Itoa(i+1)+" "+sanitizeMallWeatherExportSheetName(section.Title), 31)
		if i == 0 {
			err = book.SetSheetName("Sheet1", name)
		} else {
			_, err = book.NewSheet(name)
		}
		if err != nil {
			return nil, err
		}
		width := 1
		for _, row := range section.Rows {
			width = max(width, len(row))
		}
		end, _ := excelize.CoordinatesToCellName(width, len(section.Rows))
		last, _ := excelize.ColumnNumberToName(width)
		if err := book.SetColWidth(name, "A", last, 20); err != nil {
			return nil, err
		}
		if err := book.SetCellStyle(name, "A1", end, baseID); err != nil {
			return nil, err
		}
		for _, row := range section.HiddenRows {
			if err := book.SetRowVisible(name, row, false); err != nil {
				return nil, err
			}
		}
		for r, row := range section.Rows {
			for c, display := range row {
				pos, _ := excelize.CoordinatesToCellName(c+1, r+1)
				number, numeric := section.Numbers[pos]
				if numeric {
					err = book.SetCellDefault(name, pos, number.Raw)
				} else {
					err = book.SetCellStr(name, pos, display)
				}
				if err != nil {
					return nil, err
				}
				palette, custom := section.Colors[pos]
				if !custom {
					palette = defaults
				}
				if !custom && numberFormats[number.Format] == "" {
					continue
				}
				id, err := getStyle(palette, number.Format)
				if err != nil {
					return nil, err
				}
				if err = book.SetCellStyle(name, pos, pos, id); err != nil {
					return nil, err
				}
			}
		}
	}
	buf, err := book.WriteToBuffer()
	if err != nil {
		return nil, err
	}
	return buf.Bytes(), nil
}
