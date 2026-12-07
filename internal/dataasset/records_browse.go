package dataasset

import (
	"context"
	"database/sql"
	"slices"
	"time"
)

type recQuery struct {
	Sort            []recSort `json:"sort"`
	relationVersion int
	Limit           int         `json:"limit"`
	Cursor          string      `json:"cursor"`
	Filters         []recFilter `json:"filters"`
	Ref             string      `json:"rowRef"`
	Direction       string      `json:"direction"`
}

func recFilterKeys(ids, keys []string) ([]recFilter, error) {
	if len(ids) == 0 || len(ids) != len(keys) {
		return nil, recStale
	}
	out := make([]recFilter, len(ids))
	for i := range ids {
		out[i] = recFilter{ids[i], keys[i]}
	}
	return out, nil
}
func recScanRow(rows *sql.Rows, p recPlan) (recRow, error) {
	row := recRow{Values: map[string]*string{}, Links: []recLink{}}
	dest := []any{}
	values := make([]*string, len(p.columns))
	flags := make([]int, len(p.policies))
	for i := range values {
		dest = append(dest, &values[i])
	}
	for i := range flags {
		dest = append(dest, &flags[i])
	}
	if e := rows.Scan(dest...); e != nil {
		return row, e
	}
	for i, n := range flags {
		if n == 1 {
			row.grants = append(row.grants, p.policies[i])
		}
	}
	for i, col := range p.columns {
		for _, g := range row.grants {
			if slices.Contains(g.Columns, col.ID) {
				row.Values[col.ID] = values[i]
				break
			}
		}
	}
	return row, nil
}
func recQueryRows(ctx context.Context, s *Session, t recTable, relations []recRelation, q recQuery, relation, kind string) (recPage, error) {
	page := recPage{Kind: kind, Member: t.ID, TableID: t.TableID, Owner: t.owner, Table: t.table, Items: []recRow{}}
	if q.Limit == 0 {
		q.Limit = 25
	}
	if q.Limit < 1 || q.Limit > 100 {
		return page, recBad("每页记录数须为 1–100")
	}
	take := q.Limit + 1
	if kind == "record" {
		take = 2
		// A point lookup does not require a grant for the list sort.
		q.Sort = []recSort{}
	}
	order, e := recOrder(t, q.Sort)
	if e != nil {
		return page, e
	}
	page.Sort = order
	criteria := recStamp([]any{q.Filters, relation, q.Direction, q.relationVersion, t.policies, order})
	var after []*string
	if q.Cursor != "" {
		tok, e := recOpen(q.Cursor, t.token(s.Actor, "cursor", criteria, nil))
		if e != nil {
			return page, e
		}
		after = tok.Position
		if after == nil {
			return page, recStale
		}
	}
	plan, e := buildRecPlan(t, q.Filters, relation, order, after, take)
	if e != nil {
		return page, e
	}
	page.Columns = plan.columns
	db, release, e := recSource(ctx, s, t)
	if e != nil {
		return page, e
	}
	defer release()
	rows, e := db.QueryContext(ctx, plan.statement, plan.args...)
	if e != nil {
		return page, e
	}
	defer rows.Close()
	for rows.Next() {
		row, e := recScanRow(rows, plan)
		if e != nil {
			return page, e
		}
		if keys, ok := t.rowKeys(row.Values); ok {
			row.Ref, e = recSeal(t.token(s.Actor, "row", "", keys))
			if e != nil {
				return page, e
			}
			row.Links = recRowLinks(row, t.ID, relations)
		}
		page.Items = append(page.Items, row)
	}
	if e = rows.Err(); e != nil {
		return page, e
	}
	if kind == "record" {
		switch len(page.Items) {
		case 0:
			return page, recGone
		case 1:
		default:
			return page, recAmbiguous
		}
	} else if len(page.Items) > q.Limit {
		page.Items = page.Items[:q.Limit]
		last := page.Items[q.Limit-1]
		if _, ok := t.rowKeys(last.Values); ok {
			token := t.token(s.Actor, "cursor", criteria, nil)
			for _, item := range order {
				token.Position = append(token.Position, last.Values[item.Column])
			}
			page.Next, e = recSeal(token)
			if e != nil {
				return page, e
			}
		}
	}
	return page, nil
}
func recResolve(ctx context.Context, s *Session, t recTable, r []recRelation, ref, relID string) (recPage, error) {
	tok, e := recOpen(ref, t.token(s.Actor, "row", "", nil))
	if e != nil {
		return recPage{}, e
	}
	f, e := recFilterKeys(t.Keys, tok.Keys)
	if e != nil {
		return recPage{}, e
	}
	return recQueryRows(ctx, s, t, r, recQuery{Filters: f}, relID, "record")
}
func recFollow(ctx context.Context, s *Session, sys, id string, q recQuery, relations []recRelation) (recPage, error) {
	startTime := time.Now()
	reverse := q.Direction == "reverse"
	if !reverse && q.Direction != "forward" {
		return recPage{}, recBad("请选择正向或反向关联")
	}
	var relation recRelation
	for _, r := range relations {
		if r.ID == id {
			relation = r
			break
		}
	}
	if relation.Status != "ACTIVE" || reverse && relation.Reverse == "" {
		return recPage{}, recStale
	}
	from, to, cols, match := relation.sides(reverse)
	origin, e := recLoad(ctx, s, sys, from, true)
	if e != nil {
		return recPage{}, e
	}
	target, e := recLoad(ctx, s, sys, to, true)
	if e != nil {
		return recPage{}, e
	}
	left, right := origin, target
	if reverse {
		left, right = target, origin
	}
	if recValidateMapping(relation, left, right) != nil {
		return recPage{}, recStale
	}
	if relation.Origin == "ORACLE_FK" {
		candidates, e := recCandidates(ctx, s, sys)
		if e != nil {
			return recPage{}, e
		}
		if !recCandidateMatch(candidates, relation) {
			return recPage{}, recStale
		}
	}
	start, e := recResolve(ctx, s, origin, relations, q.Ref, id)
	if e != nil {
		return recPage{}, e
	}
	row := start.Items[0]
	granted := false
	for _, grant := range row.grants {
		if slices.Contains(grant.Relations, id) && recContains(grant.Columns, cols) {
			granted = true
			break
		}
	}
	if !granted {
		return recPage{}, recDenied
	}
	q.relationVersion = relation.Version
	q.Filters = nil
	for i, col := range cols {
		v, ok := row.Values[col]
		if !ok {
			return recPage{}, recDenied
		}
		if v == nil {
			return recPage{}, recBad("关联键为空，无法跳转")
		}
		q.Filters = append(q.Filters, recFilter{match[i], *v})
	}
	kind := "record"
	if reverse {
		kind = "list"
	}
	page, e := recQueryRows(ctx, s, target, relations, q, id, kind)
	if ae := recAuditBrowse(ctx, s, target, "FOLLOW_RELATION", startTime, e); ae != nil && e == nil {
		return recPage{}, ae
	}
	return page, e
}
func recCandidateMatch(candidates []recRelation, r recRelation) bool {
	for _, c := range candidates {
		if c.ConstraintID == r.ConstraintID && c.From == r.From && c.To == r.To && slices.Equal(c.Pairs, r.Pairs) {
			return true
		}
	}
	return false
}
func recAuditBrowse(ctx context.Context, s *Session, t recTable, action string, start time.Time, readErr error) error {
	result := "SUCCESS"
	if readErr != nil {
		result = "FAILED"
	}
	// Audit object identity, elapsed time and outcome only. Row keys and values stay in the source database.
	_, err := s.DB.ExecContext(ctx, `INSERT INTO asset_audit_events(scope_id,target_type,target_id,actor_id,action,after_json,result) VALUES(:1,'MEMBER',:2,:3,:4,JSON_OBJECT('elapsedMs' VALUE :5),:6)`, t.scope, t.ID, s.Actor, action, time.Since(start).Milliseconds(), result)
	return err
}
