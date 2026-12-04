package reportoracle

import (
	"database/sql"
	"encoding/json"
	"strings"

	"gin-biz-web-api/pkg/dbnumber"
)

// OracleJSONValue uses the projected column type to distinguish an exact
// decimal from text, including character identifiers that contain only digits.
// Typed nils carry the column type to the open API's empty-value formatter.
func OracleJSONValue(databaseType string, value sql.NullString) (any, error) {
	name, _, _ := strings.Cut(databaseType, "(")
	switch strings.ToUpper(strings.TrimSpace(name)) {
	case "NUMBER", "FLOAT", "DOUBLE", "BINARY_FLOAT", "BINARY_DOUBLE", "BINARY_INTEGER",
		"INTEGER", "DECIMAL", "NUMERIC":
		if !value.Valid {
			return (*json.Number)(nil), nil
		}
		return dbnumber.Parse(value.String)
	default:
		if !value.Valid {
			return (*string)(nil), nil
		}
		return value.String, nil
	}
}
