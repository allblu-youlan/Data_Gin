package data_svc

import (
	"database/sql"
	"encoding/json"
	"slices"
	"testing"

	"gin-biz-web-api/internal/tableboard"
	"gin-biz-web-api/model"

	"gorm.io/driver/mysql"
	"gorm.io/gorm"
)

func TestBoardAccessStampBindsEachReferencedSourceOnce(t *testing.T) {
	db, err := gorm.Open(mysql.New(mysql.Config{Conn: &sql.DB{}, SkipInitializeWithVersion: true}), &gorm.Config{
		DryRun: true, DisableAutomaticPing: true,
	})
	if err != nil {
		t.Fatal(err)
	}
	queries := map[string][]any{}
	err = db.Callback().Query().After("gorm:query").Register("test:record_stamp_bindings", func(tx *gorm.DB) {
		queries[tx.Statement.Table] = slices.Clone(tx.Statement.Vars)
	})
	if err != nil {
		t.Fatal(err)
	}
	layout := tableboard.Layout{
		Sources:  []tableboard.Source{{DatasourceID: 3, Owner: "OPS", TableName: "DETAIL"}},
		Metrics:  []tableboard.Metric{{ID: "sales", DatasourceID: 5, Owner: "MAIN", TableName: "ORDERS", BojunTableID: 28}},
		Sections: []tableboard.Section{{}},
	}
	bindings := map[string]json.RawMessage{
		"datasourceId": json.RawMessage("7"), "owner": json.RawMessage(`"ARCHIVE"`),
		"tableName": json.RawMessage(`"HISTORY"`), "bojunTableId": json.RawMessage("19"),
	}
	for _, count := range []int{1, 1000} {
		cells := make([]tableboard.Cell, count)
		for i := range cells {
			cells[i] = tableboard.Cell{Kind: "formula", MetricID: "sales"}
			if i%2 == 0 {
				cells[i].Overrides = bindings
			}
		}
		layout.Sections[0].Cells = slices.Collect(slices.Chunk(cells, 20))
		if _, err = BoardAccessStamp(t.Context(), db, layout); err != nil {
			t.Fatal(err)
		}
		if got, want := queries[(model.ReportDatasource{}).TableName()], []any{uint(3), uint(5), uint(7)}; !slices.Equal(got, want) {
			t.Errorf("%d formula cells: source bindings = %v, want %v", count, got, want)
		}
		want := []any{uint(3), uint(5), uint(7), "ARCHIVE", "MAIN", "OPS", "DETAIL", "HISTORY", "ORDERS", "DETAIL", "HISTORY", "ORDERS", uint(19), uint(28)}
		got := queries[(model.ReportBojunTable{}).TableName()]
		if !slices.Equal(got, want) {
			t.Errorf("%d formula cells: catalog bindings = %d, first bindings = %v, want %v", count, len(got), got[:min(len(got), len(want))], want)
		}
	}
}
