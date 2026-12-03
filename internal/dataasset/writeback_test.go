package dataasset

import (
	"database/sql"
	"testing"
)

func TestExplicitCommentEncodingAndClear(t *testing.T) {
	o := writeObject{kind: "COLUMN", owner: "Retail", table: "Order Details", col: "Region Name", mode: "CUSTOM", local: sql.NullString{String: "销售区's\n名称", Valid: true}}
	target, e := o.desired("WRITE")
	if e != nil {
		t.Fatal(e)
	}
	if got := o.statement(target); got != "COMMENT ON COLUMN \"Retail\".\"Order Details\".\"Region Name\" IS '销售区''s\n名称'" {
		t.Fatal(got)
	}
	o.local = sql.NullString{}
	if _, e := o.desired("WRITE"); e == nil {
		t.Fatal("空输入不能隐式清除源注释")
	}
	if v, e := o.desired("CLEAR"); e != nil || v.Valid {
		t.Fatal(v, e)
	}
}
func TestScopePolicyRejectsUnrecognizedPredicates(t *testing.T) {
	for _, v := range []string{`{"members":{"3":{"columns":["9"],"filter":[{"columnId":"9","value":"A"}]}}}`, `{"members":{"3":{"columns":["9"],"filters":[{"column":"9","value":"A"}]}}}`, `{"members":{"3":{"columns":["9"],"filters":[{"columnId":"9"}]}}}`} {
		if validPolicy([]byte(v)) == nil {
			t.Fatal(v)
		}
	}
	if e := validPolicy([]byte(`{"members":{"3":{"columns":["9"],"relations":[],"filters":[{"columnId":"9","value":"A"}]}}}`)); e != nil {
		t.Fatal(e)
	}
}
