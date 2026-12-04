package reportoracle

import (
	"database/sql/driver"
	"encoding/json"
)

// Model the database type metadata exposed by godror separately from the fetched
// text. A TO_CHAR projection has the Oracle type VARCHAR2.
type openQueryTestRows struct {
	bojunQueryTestRows
	types map[string]string
}

func (r *openQueryTestRows) ColumnTypeDatabaseTypeName(i int) string {
	return r.types[r.columns[i]]
}

func (r *openQueryTestRows) addColumn(name, databaseType string) {
	if databaseType == "DATE" {
		databaseType = "VARCHAR2"
	}
	r.columns = append(r.columns, name)
	r.types[name] = databaseType
}

func tmallTestRows(dataset TmallDataset, values ...[]driver.Value) *openQueryTestRows {
	rows := &openQueryTestRows{types: make(map[string]string)}
	rows.values = values
	for _, c := range TmallColumns(dataset) {
		rows.addColumn(c.Name, c.DataType)
	}
	return rows
}

func wantOpenColumnValue(databaseType string, value driver.Value) any {
	if databaseType == "NUMBER" {
		if value == nil {
			return (*json.Number)(nil)
		}
		return json.Number(value.(string))
	}
	if value == nil {
		return (*string)(nil)
	}
	return value
}
