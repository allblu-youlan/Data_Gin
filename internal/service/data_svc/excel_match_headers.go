package data_svc

import (
	"context"
	"errors"
	"strings"

	"github.com/xuri/excelize/v2"
)

func (s *ExcelMatchJobService) UploadedMatchHeaders(ctx context.Context, uploadID, sheet string) ([]string, error) {
	_, path, err := s.requireCompletedUpload(uploadID)
	if err != nil {
		return nil, err
	}
	sheet = strings.TrimSpace(sheet)
	if sheet == "" {
		sheet = defaultExcelSheetName
	}
	var headers []string
	err = withExcelizeTempDir(excelizeTempDirForPath(path), func() error {
		if err := ctx.Err(); err != nil {
			return err
		}
		file, err := excelize.OpenFile(path)
		if err != nil {
			return err
		}
		defer file.Close()
		rows, err := file.Rows(sheet)
		if err != nil {
			return err
		}
		defer rows.Close()
		if !rows.Next() {
			if err := rows.Error(); err != nil {
				return err
			}
			return errors.New("Excel 表头不能为空")
		}
		first, err := rows.Columns()
		if err != nil {
			return err
		}
		headers = normalizeHeaders(first)
		if len(headers) == 0 {
			return errors.New("Excel 表头不能为空")
		}
		return nil
	})
	return headers, err
}
