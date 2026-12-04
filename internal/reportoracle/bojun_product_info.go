package reportoracle

import (
	"context"
	"fmt"
	"strconv"
	"strings"

	"github.com/godror/godror"
)

const BojunProductInfoTable = "YL_DBS.DIM_PRODUCT_INFO_INTERFACE"

const bojunProductInfoSelectSQL = `
SELECT a.ID AS "id",
       a.NO_ISACTIVE AS "noIsActive",
       a.SKU AS "productCode",
       a.NICKNAME_DESCRIPTION AS "nicknameDescription",
       a.PRO_JG_NAME AS "structureName",
       a.PRO_9_NAME AS "productName",
       a.SKC_13 AS "productColor",
       a.COLOR_NAME AS "colorName",
       a.COLOR_CODE AS "colorCode",
       a.SIZE_NAME AS "sizeName",
       a.SIZE__NAME AS "sizeCode",
       a.PRICELIST AS "priceList",
       a.PRO_ATTR AS "productAttribute",
       a.PRO_SERIESNAME_DIM3 AS "productLine",
       a.PRO_SXZ_DIM4 AS "topBottom",
       a.PRO_DA_DIM5 AS "categoryLarge",
       a.PRO_Z_DIM6 AS "categoryMiddle",
       a.PRO_X_DIM7 AS "categorySmall",
       a.PRO_YEAR_DIM2 AS "year",
       a.PRO_SEASON_DC2 AS "season",
       a.PRO_WAVE_DC1 AS "wave",
       a.PRO_MATERIAL_DC3 AS "materialName",
       a.MARKETDATE AS "marketDate",
       a.PRO_GEN_DIM9 AS "productGender",
       a.COLOR_GEN_DC4 AS "colorGender",
       a.PRO_SIZE_RANGE AS "productSizeRange",
       a.COLOR_SIZE_RANGE AS "colorSizeRange",
       a.SERIES_DESCRIPTION AS "seriesDescription",
       a.PERCOST AS "costPrice",
       a.RATE_COST AS "costRate",
       a.SELLING_POINT_DESCRIPTION AS "sellingPointDescription",
       a.SPU_8 AS "spu8",
       a.SKC_12 AS "skc12",
       a.NICKNAME AS "nickname",
       a.PRO_M_DIM11_ID AS "innerOuter",
       a.PRO_M_DIM12_ID AS "analysisCategoryLarge",
       a.PRO_M_DIM13_ID AS "analysisCategoryMiddle",
       a.SUPPLIER_NAME AS "supplierName",
       a.OFFLINE_WAVE AS "offlineWave",
       a.PRO_M_DIM14_ID AS "ageRange",
       a.PRO_M_DIM15_ID AS "productLevel",
       a.PRO_M_DIM16_ID AS "productStyle",
       TO_CHAR(a.CREATED, 'YYYY-MM-DD HH24:MI:SS') AS "created",
       TO_CHAR(a.MODIFIED, 'YYYY-MM-DD HH24:MI:SS') AS "modified",
       a.M_PRODUCT_ID AS "productId",
       a.M_PRODUCT_COLOR_ID AS "productColorId",
       a.M_PRODUCT_ALIAS_ID AS "productAliasId"
FROM ` + BojunProductInfoTable + ` a`

type BojunProductInfoQuery struct {
	ProductCode  []string
	ProductColor []string
	ProductName  []string
	PageSize     int
	Offset       int
}

type BojunProductInfoRow map[string]any

func (adapter *Adapter) QueryBojunProductInfos(ctx context.Context, query BojunProductInfoQuery) ([]BojunProductInfoRow, error) {
	if adapter == nil || adapter.db == nil {
		return nil, fmt.Errorf("query bojun product infos: adapter is closed")
	}
	if ctx == nil {
		return nil, fmt.Errorf("query bojun product infos: invalid context")
	}
	statement, arguments, err := buildBojunProductInfoQuery(query)
	if err != nil {
		return nil, err
	}
	arguments = append(arguments, godror.NumberAsString())
	rows, err := adapter.db.QueryContext(ctx, statement, arguments...)
	if err != nil {
		return nil, fmt.Errorf("query bojun product infos: %w", err)
	}
	result, err := readOpenQueryRows[BojunProductInfoRow](rows, query.PageSize+1)
	if err != nil {
		return nil, fmt.Errorf("read bojun product infos: %w", err)
	}
	// Character columns have historically been trimmed in this API.
	for _, row := range result {
		for key, value := range row {
			if text, ok := value.(string); ok {
				row[key] = strings.TrimSpace(text)
			}
		}
	}
	return result, nil
}

func buildBojunProductInfoQuery(query BojunProductInfoQuery) (string, []any, error) {
	if query.PageSize < 1 || query.PageSize > 100 || query.Offset < 0 {
		return "", nil, fmt.Errorf("query bojun product infos: invalid pagination")
	}
	var productValues []string
	var productColumn string
	productFilters := 0
	for _, filter := range []struct {
		values []string
		column string
		limit  int
	}{
		{query.ProductCode, "a.SKU", 100},
		{query.ProductColor, "a.SKC_13", 20},
		{query.ProductName, "a.PRO_9_NAME", 20},
	} {
		if len(filter.values) > filter.limit {
			return "", nil, fmt.Errorf("query bojun product infos: too many product filters")
		}
		if len(filter.values) > 0 {
			productFilters++
			productValues, productColumn = filter.values, filter.column
		}
	}
	if productFilters > 1 {
		return "", nil, fmt.Errorf("query bojun product infos: conflicting product filters")
	}

	statement := bojunProductInfoSelectSQL
	arguments := make([]any, 0, len(productValues)+2)
	if productFilters == 1 {
		placeholders := make([]string, 0, len(productValues))
		seen := make(map[string]struct{}, len(productValues))
		for _, value := range productValues {
			value = strings.TrimSpace(value)
			if value == "" || len(value) > 80 {
				return "", nil, fmt.Errorf("query bojun product infos: invalid product value")
			}
			if _, exists := seen[value]; exists {
				continue
			}
			seen[value] = struct{}{}
			arguments = append(arguments, value)
			placeholders = append(placeholders, ":"+strconv.Itoa(len(arguments)))
		}
		statement += "\nWHERE " + productColumn + " IN (" + strings.Join(placeholders, ", ") + ")"
	}
	// godror 按 SQL 中的位置绑定匿名参数，分页参数放在全部商品条件之后。
	statement += fmt.Sprintf("\nORDER BY a.ID\nOFFSET :%d ROWS FETCH NEXT :%d ROWS ONLY", len(arguments)+1, len(arguments)+2)
	arguments = append(arguments, query.Offset, query.PageSize+1)
	return statement, arguments, nil
}
