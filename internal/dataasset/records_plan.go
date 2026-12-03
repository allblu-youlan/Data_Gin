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
func (p *recPlan) afterKeys(t recTable, keys []string) (string, error) {
	if len(keys) != len(t.Keys) || len(keys) == 0 {
		return "", recStale
	}
	equals, terms := []string{}, []string{}
	for i, id := range t.Keys {
		col := t.cols[id]
		operand, e := p.operand(col, keys[i])
		if e != nil {
			return "", e
		}
		n := recIdent(col.Name)
		terms = append(terms, "("+strings.Join(append(slices.Clone(equals), n+" > "+operand), " AND ")+")")
		equals = append(equals, n+" = "+operand)
	}
	return "(" + strings.Join(terms, " OR ") + ")", nil
}

// Each role grants a projection only on rows that match that role's own conditions.
func buildRecPlan(t recTable, filters []recFilter, relation string, after []string, take int) (recPlan, error) {
	var p recPlan
	if take < 1 || take > 101 || len(filters) > 32 {
		return p, recBad("分页大小或筛选项数量超出限制")
	}
	required := slices.Clone(t.Keys)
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
		af, e := p.afterKeys(t, after)
		if e != nil {
			return p, e
		}
		where = append(where, af)
	}
	order := []string{}
	for _, id := range t.Keys {
		col, ok := t.cols[id]
		if !ok || !recKeyable(col) || !slices.Contains(t.Display, id) {
			return p, recStale
		}
		order = append(order, recIdent(col.Name))
	}
	suffix, e := dictionarySuffix(t.path)
	if e != nil {
		return p, e
	}
	p.statement = "SELECT " + strings.Join(fields, ",") + " FROM " + recIdent(t.owner) + "." + recIdent(t.table) + suffix + " WHERE " + strings.Join(where, " AND ")
	if len(order) > 0 {
		p.statement += " ORDER BY " + strings.Join(order, ",")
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
