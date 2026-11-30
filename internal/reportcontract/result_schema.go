package reportcontract

import "gin-biz-web-api/internal/reportoracle"

// resultColumnSpec freezes the publication format independently of the adapter.
// Field order and null values are part of existing publication hashes. Optional
// pointers preserve both older absent fields and newer explicitly false fields.
type resultColumnSpec struct {
	Name             string
	Position         int
	DataType         string
	DataLength       int64
	DataPrecision    *int64
	DataScale        *int64
	Nullable         bool
	HasDefault       *bool `json:"hasDefault,omitempty"`
	Identity         *bool `json:"identity,omitempty"`
	DefaultOnNull    *bool `json:"defaultOnNull,omitempty"`
	HasInsertTrigger *bool `json:"hasInsertTrigger,omitempty"`
}

func contractResultColumns(columns []reportoracle.ResultColumn) []resultColumnSpec {
	if columns == nil {
		return nil
	}
	result := make([]resultColumnSpec, len(columns))
	for index, column := range columns {
		result[index] = resultColumnSpec{
			Name: column.Name, Position: column.Position, DataType: column.DataType,
			DataLength: column.DataLength, DataPrecision: column.DataPrecision,
			DataScale: column.DataScale, Nullable: column.Nullable,
			HasDefault: &column.HasDefault, Identity: &column.Identity,
			DefaultOnNull: &column.DefaultOnNull, HasInsertTrigger: &column.HasInsertTrigger,
		}
	}
	return result
}

// Only compare metadata captured by the verified publication. All live columns
// and their original schema fields remain in the hash, so schema drift still fails.
func (column *resultColumnSpec) retainPublishedMetadata(published resultColumnSpec) {
	if published.HasDefault == nil {
		column.HasDefault = nil
	}
	if published.Identity == nil {
		column.Identity = nil
	}
	if published.DefaultOnNull == nil {
		column.DefaultOnNull = nil
	}
	if published.HasInsertTrigger == nil {
		column.HasInsertTrigger = nil
	}
}
