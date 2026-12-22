package tableboard

import (
	"strings"
	"testing"
)

func TestExpressionPlan(t *testing.T) {
	expr := func(f string) Cell { return Cell{Kind: "expression", Expression: f} }
	s := Section{Cells: [][]Cell{{{}, {}, expr("=SUM(A1:$B$1,A1*2)")}, {expr("=IFERROR(C1/(B1-4),\"-\")"), expr("=-($C$1+A1)*2/4"), expr("=SUM(A2,B2)")}}}
	plan, e := CompileExpressions(s)
	if e != nil {
		t.Fatal(e)
	}
	external := map[Position]ExpressionValue{{0, 0}: {Status: "ok", Value: "1.25"}, {0, 1}: {Status: "ok", Value: "4"}}
	compute := func() map[Position]ExpressionValue {
		return plan.Evaluate(func(p Position) ExpressionValue { return external[p] })
	}
	out := compute()
	for p, want := range map[Position]string{{0, 2}: "7.75", {1, 0}: "-", {1, 1}: "-4.5", {1, 2}: "-4.5"} {
		if v := out[p]; v.Status != "ok" || v.Value != want {
			t.Fatal(p, v, want)
		}
	}
	external[Position{0, 1}] = ExpressionValue{Status: "error", Message: "权限已撤销"}
	out = compute()
	if out[Position{1, 0}].Status != "error" || out[Position{1, 0}].Message != "权限已撤销" {
		t.Fatal(out)
	}
	external[Position{0, 1}] = ExpressionValue{Status: "null", Message: "全部为空"}
	if v := compute()[Position{1, 0}]; v.Status != "null" {
		t.Fatal(v)
	}
}
func TestExpressionRejectsInvalidReferencesAndUnsupportedSyntax(t *testing.T) {
	for _, f := range []string{"=A1+1", "=B1*2", "=C1", "=SUM(B1:A1)", "=exec(B1)", "=SUM(B1);x", "=OTHER!B1", "=IFERROR(1/0,B1)", "=IFERROR(1/0,1+2)", "=IFERROR(1/0,-)", "=A0", strings.Repeat("1", 2049)} {
		s := Section{Cells: [][]Cell{{{Kind: "expression", Expression: f}, {Kind: "expression", Expression: "=A1"}}}}
		if _, e := CompileExpressions(s); e == nil {
			t.Fatal("accepted", f)
		}
	}
}

func TestCrossCellIFErrorCatchesArithmeticButPreservesSourceFailure(t *testing.T) {
	s := Section{Cells: [][]Cell{{{Kind: "expression", Expression: "=C1/0"}, {Kind: "expression", Expression: `=IFERROR(A1,"-")`}, {Kind: "field"}}}}
	plan, err := CompileExpressions(s)
	if err != nil {
		t.Fatal(err)
	}
	run := func(source ExpressionValue) map[Position]ExpressionValue {
		return plan.Evaluate(func(Position) ExpressionValue { return source })
	}
	cells := run(ExpressionValue{Status: "ok", Value: "1"})
	if cells[Position{0, 0}].Status != "error" || cells[Position{0, 1}] != (ExpressionValue{Status: "ok", Value: "-"}) {
		t.Fatal(cells)
	}
	for _, source := range []ExpressionValue{{Status: "error", Message: "读取失败"}, {Status: "error", Message: "权限撤销"}, {Status: "null", Message: "金额缺失"}} {
		cells = run(source)
		if cells[Position{0, 0}] != source || cells[Position{0, 1}] != source {
			t.Fatal(cells)
		}
	}
}

func TestIFErrorNumericFallback(t *testing.T) {
	formulas := []string{"=IFERROR(1/A1,0)", "=IFERROR(1/A1,-9007199254740993.125)", "=SUM(C1,0.125)", "=IFERROR(A1,+.25)"}
	row := []Cell{{Kind: "field"}}
	for _, f := range formulas {
		row = append(row, Cell{Kind: "expression", Expression: f})
	}
	plan, err := CompileExpressions(Section{Cells: [][]Cell{row}})
	if err != nil {
		t.Fatal(err)
	}
	for _, tc := range []struct {
		value string
		want  []string
	}{
		{"0", []string{"0", "-9007199254740993.125", "-9007199254740993", "0"}},
		{"2", []string{"0.5", "0.5", "0.625", "2"}},
	} {
		result := plan.Evaluate(func(Position) ExpressionValue { return ExpressionValue{Status: "ok", Value: tc.value} })
		for i, w := range tc.want {
			if got := result[Position{0, i + 1}]; got != (ExpressionValue{Status: "ok", Value: w}) {
				t.Fatalf("%s with %s = %+v, want %s", formulas[i], tc.value, got, w)
			}
		}
	}
	for _, source := range []ExpressionValue{{Status: "error", Message: "无权访问"}, {Status: "null", Message: "数据为空"}} {
		result := plan.Evaluate(func(Position) ExpressionValue { return source })
		for _, got := range result {
			if got != source {
				t.Fatalf("source %+v became %+v", source, got)
			}
		}
	}
}
