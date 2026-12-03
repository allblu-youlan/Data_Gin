package dataasset

import (
	"database/sql"
	"fmt"
	"regexp"
	"slices"
	"strconv"
	"strings"

	"github.com/godror/godror"
)

type recPlan struct {
	statement string
	args      []any
	columns   []recColumn
	policies  []recPolicy
}

var recNumber = regexp.MustCompile(`^[+-]?(?:[0-9]+(?:\.[0-9]*)?|\.[0-9]+)(?:[eE][+-]?[0-9]+)?$`)

func (p *recPlan) bind(v any) string {
	name := "v" + strconv.Itoa(len(p.args)+1)
	p.args = append(p.args, sql.Named(name, v))
	return ":" + name
}
func (p *recPlan) operand(c recColumn, v string) (string, error) {
	if len(v) > 32767 {
		return "", recBad("筛选值过长")
	}
	switch recDataKind(c.Type) {
	case "number":
		if !recNumber.MatchString(v) {
			return "", recBad("数值条件格式不正确")
		}
		return p.bind(godror.Number(v)), nil
	case "string":
		return p.bind(v), nil
	case "date":
		return "TO_DATE(" + p.bind(v) + ",'YYYY-MM-DD HH24:MI:SS')", nil
	case "timestamp":
		return "TO_TIMESTAMP(" + p.bind(v) + ",'YYYY-MM-DD HH24:MI:SS.FF9')", nil
	case "timestampTZ":
		return "TO_TIMESTAMP_TZ(" + p.bind(v) + ",'YYYY-MM-DD HH24:MI:SS.FF9 TZH:TZM')", nil
	default:
		return "", recBad("此字段类型不支持筛选或定位")
	}
}
func recProjection(c recColumn) string {
	n := recIdent(c.Name)
	switch recDataKind(c.Type) {
	case "lob":
		return "DBMS_LOB.SUBSTR(" + n + ",1000,1)"
	case "number":
		return "TO_CHAR(" + n + ",'TM9','NLS_NUMERIC_CHARACTERS=''.,''')"
	case "date":
		return "TO_CHAR(" + n + ",'YYYY-MM-DD HH24:MI:SS')"
	case "timestamp":
		return "TO_CHAR(" + n + ",'YYYY-MM-DD HH24:MI:SS.FF9')"
	case "timestampTZ":
		return "TO_CHAR(" + n + ",'YYYY-MM-DD HH24:MI:SS.FF9 TZH:TZM')"
	default:
		return n
	}
}
func (p *recPlan) equal(t recTable, filters []recFilter) (string, error) {
	terms := []string{}
	for _, f := range filters {
		col, ok := t.cols[f.Column]
		if !ok {
			return "", recStale
		}
		operand, e := p.operand(col, f.Value)
		if e != nil {
			return "", e
		}
		terms = append(terms, recIdent(col.Name)+" = "+operand)
	}
	if len(terms) == 0 {
		return "1=1", nil
	}
	return "(" + strings.Join(terms, " AND ") + ")", nil
}
func recOrder(t recTable, requested []recSort) ([]recSort, error) {
	if requested == nil {
		requested = t.Sort
	}
	if len(requested) > 16 {
		return nil, recBad("最多可选 16 个排序字段")
	}
	order := slices.Clone(requested)
	seen := map[string]bool{}
	for _, item := range order {
		c, ok := t.cols[item.Column]
		if !ok || !slices.Contains(t.Display, item.Column) || !recKeyable(c) || seen[item.Column] || (item.Direction != "ASC" && item.Direction != "DESC") {
			return nil, recBad("排序字段、类型或方向无效")
		}
		seen[item.Column] = true
	}
	for _, id := range t.Keys {
		if !seen[id] {
			if !recKeyable(t.cols[id]) || !slices.Contains(t.Display, id) {
				return nil, recStale
			}
			order = append(order, recSort{id, "ASC"})
		}
	}
	return order, nil
}

// NULL is always last, independently of the direction. If the cursor column
// is already NULL, only subsequent tie-breakers can advance inside that group.
func (p *recPlan) afterKeys(t recTable, order []recSort, position []*string) (string, error) {
	if len(position) != len(order) || len(order) == 0 {
		return "", recStale
	}
	equals, terms := []string{}, []string{}
	for i, item := range order {
		col := t.cols[item.Column]
		name := recIdent(col.Name)
		if position[i] == nil {
			equals = append(equals, name+" IS NULL")
			continue
		}
		operand, e := p.operand(col, *position[i])
		if e != nil {
			return "", e
		}
		op := " > "
		if item.Direction == "DESC" {
			op = " < "
		}
		next := "(" + name + op + operand + " OR " + name + " IS NULL)"
		terms = append(terms, "("+strings.Join(append(slices.Clone(equals), next), " AND ")+")")
		equals = append(equals, name+" = "+operand)
	}
	if len(terms) == 0 {
		return "1=0", nil
	}
	return "(" + strings.Join(terms, " OR ") + ")", nil
}

// Each role grants a projection only on rows that match that role's own conditions.
func buildRecPlan(t recTable, filters []recFilter, relation string, order []recSort, after []*string, take int) (recPlan, error) {
	var p recPlan
	if take < 1 || take > 101 || len(filters) > 32 {
		return p, recBad("分页大小或筛选项数量超出限制")
	}
	required := slices.Clone(t.Keys)
	for _, o := range order {
		required = append(required, o.Column)
	}
	for _, f := range filters {
		if !slices.Contains(t.Display, f.Column) {
			return p, recDenied
		}
		required = append(required, f.Column)
	}
	conds := []string{}
	for _, policy := range t.policies {
		if !recContains(policy.Columns, required) || (relation != "" && !slices.Contains(policy.Relations, relation)) {
			continue
		}
		cond, e := p.equal(t, policy.Filters)
		if e != nil {
			return p, e
		}
		p.policies = append(p.policies, policy)
		conds = append(conds, cond)
	}
	if len(p.policies) == 0 {
		return p, recDenied
	}
	fields := []string{}
	for _, id := range t.Display {
		var allowed []string
		for i, role := range p.policies {
			if slices.Contains(role.Columns, id) {
				allowed = append(allowed, conds[i])
			}
		}
		col, ok := t.cols[id]
		if !ok {
			return p, recStale
		}
		if len(allowed) == 0 || recDataKind(col.Type) == "" {
			continue
		}
		fields = append(fields, "CASE WHEN ("+strings.Join(allowed, " OR ")+") THEN "+recProjection(col)+" END")
		p.columns = append(p.columns, col)
	}
	if len(p.columns) == 0 {
		return p, recDenied
	}
	for _, cond := range conds {
		fields = append(fields, "CASE WHEN "+cond+" THEN 1 ELSE 0 END")
	}
	for i := range fields {
		fields[i] += " AS v" + strconv.Itoa(i+1)
	}
	where := []string{"(" + strings.Join(conds, " OR ") + ")"}
	filterSQL, e := p.equal(t, filters)
	if e != nil {
		return p, e
	}
	where = append(where, filterSQL)
	if after != nil {
		af, e := p.afterKeys(t, order, after)
		if e != nil {
			return p, e
		}
		where = append(where, af)
	}
	terms := make([]string, len(order))
	for i, item := range order {
		terms[i] = "src." + recIdent(t.cols[item.Column].Name) + " " + item.Direction + " NULLS LAST"
	}
	suffix, e := dictionarySuffix(t.path)
	if e != nil {
		return p, e
	}
	p.statement = "SELECT " + strings.Join(fields, ",") + " FROM " + recIdent(t.owner) + "." + recIdent(t.table) + suffix + " src WHERE " + strings.Join(where, " AND ")
	if len(terms) > 0 {
		p.statement += " ORDER BY " + strings.Join(terms, ",")
	}
	p.statement += fmt.Sprintf(" FETCH FIRST %d ROWS ONLY", take)
	return p, nil
}
func (t recTable) rowKeys(values map[string]*string) ([]string, bool) {
	keys := []string{}
	for _, id := range t.Keys {
		if values[id] == nil {
			return nil, false
		}
		keys = append(keys, *values[id])
	}
	return keys, len(keys) > 0
}
func recRowLinks(row recRow, member string, relations []recRelation) []recLink {
	out := []recLink{}
	for _, r := range relations {
		if r.Status != "ACTIVE" {
			continue
		}
		for _, direction := range []string{"forward", "reverse"} {
			reverse := direction == "reverse"
			from, _, ids, _ := r.sides(reverse)
			if member != from || len(ids) == 0 {
				continue
			}
			name := r.Name
			if reverse {
				name = r.Reverse
			}
			if name == "" {
				continue
			}
			granted := false
			for _, p := range row.grants {
				if slices.Contains(p.Relations, r.ID) && recContains(p.Columns, ids) {
					granted = true
					break
				}
			}
			if !granted {
				continue
			}
			complete := true
			for _, id := range ids {
				if row.Values[id] == nil {
					complete = false
					break
				}
			}
			if complete {
				out = append(out, recLink{r.ID, ids[len(ids)-1], name, direction})
			}
		}
	}
	return out
}
