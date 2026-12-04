package reportoracle

import (
	"database/sql"
	"fmt"
)

// The driver provides the original Oracle type even with NumberAsString enabled.
// Formatted date projections carry an explicit alias and are returned as text.
func readOpenQueryRows[R ~map[string]any](rows *sql.Rows, capacity int) ([]R, error) {
	defer rows.Close()
	columns, err := rows.ColumnTypes()
	if err != nil {
		return nil, err
	}
	values := make([]sql.NullString, len(columns))
	targets := make([]any, len(columns))
	for i := range values {
		targets[i] = &values[i]
	}

	result := make([]R, 0, capacity)
	for rows.Next() {
		if err := rows.Scan(targets...); err != nil {
			return nil, err
		}
		row := make(R, len(columns))
		for i, column := range columns {
			value, err := OracleJSONValue(column.DatabaseTypeName(), values[i])
			if err != nil {
				return nil, fmt.Errorf("column %s: %w", column.Name(), err)
			}
			row[column.Name()] = value
		}
		result = append(result, row)
	}
	if err := rows.Err(); err != nil {
		return nil, err
	}
	return result, rows.Close()
}
