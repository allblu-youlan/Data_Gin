package dataasset

import (
	"context"
	"database/sql"
	"encoding/json"
	"fmt"
	"io"
	"slices"
	"strconv"
	"strings"
)

// Use separate placeholders so role IDs never become SQL identifiers.
func recRoleClause(s *Session, alias string, args *[]any) string {
	slots := []string{}
	for i, id := range s.Roles {
		name := "role" + strconv.Itoa(i+1)
		slots = append(slots, ":"+name)
		*args = append(*args, sql.Named(name, id))
	}
	if len(slots) == 0 {
		return "1=0"
	}
	return "EXISTS (SELECT 1 FROM asset_scope_roles ar WHERE ar.scope_id=" + alias + ".scope_id AND ar.role_id IN (" + strings.Join(slots, ",") + "))"
}
func recReadSystems(ctx context.Context, s *Session) (any, error) {
	args := []any{sql.Named("actor", s.Actor), sql.Named("admin", recBit(s.Admin))}
	roles := recRoleClause(s, "t", &args)
	rows, e := s.DB.QueryContext(ctx, `SELECT y.id,y.system_code,y.name,y.enabled,y.version FROM asset_systems y WHERE (:admin=1 OR y.enabled=1) AND ((y.updated_by=:actor AND :admin=1 AND NOT EXISTS (SELECT 1 FROM asset_system_tables m WHERE m.system_id=y.id)) OR (EXISTS (SELECT 1 FROM asset_system_tables m JOIN asset_tables t ON t.id=m.table_id JOIN asset_scopes sc ON sc.id=t.scope_id WHERE m.system_id=y.id AND sc.enabled=1 AND `+roles+"))) ORDER BY y.name,y.id", args...)
	if e != nil {
		return nil, e
	}
	defer rows.Close()
	items := []recSystem{}
	for rows.Next() {
		var sys recSystem
		var enabled int
		if e = rows.Scan(&sys.ID, &sys.Code, &sys.Name, &enabled, &sys.Version); e != nil {
			return nil, e
		}
		sys.Enabled = enabled == 1
		items = append(items, sys)
	}
	return map[string]any{"items": items}, rows.Err()
}

const recMemberSelect = `SELECT m.id,m.table_id,NVL(m.display_name,t.table_name),m.browse_enabled,m.row_key_json,m.display_columns_json,m.version,t.table_name,t.object_id,t.scope_id,sc.owner,sc.read_ds_id,sc.access_path,sc.target_fingerprint
 FROM asset_system_tables m JOIN asset_tables t ON t.id=m.table_id JOIN asset_scopes sc ON sc.id=t.scope_id JOIN asset_systems y ON y.id=m.system_id WHERE y.enabled=1 AND sc.enabled=1 AND t.presence='PRESENT' AND m.system_id=:system_id AND `

func recMembers(ctx context.Context, s *Session, sys, member string) ([]recTable, error) {
	args := []any{sql.Named("system_id", sys)}
	q := recMemberSelect + recRoleClause(s, "t", &args)
	if member != "" {
		q += " AND m.id=:member_id"
		args = append(args, sql.Named("member_id", member))
	}
	rows, e := s.DB.QueryContext(ctx, q+" ORDER BY m.id", args...)
	if e != nil {
		return nil, e
	}
	defer rows.Close()
	out := []recTable{}
	for rows.Next() {
		t := recTable{system: sys}
		var keys, disp sql.NullString
		var enabled int
		if e = rows.Scan(&t.ID, &t.TableID, &t.Name, &enabled, &keys, &disp, &t.Version, &t.table, &t.objectID, &t.scope, &t.owner, &t.datasource, &t.path, &t.fingerprint); e != nil {
			return nil, e
		}
		t.Enabled = enabled == 1
		if keys.Valid && json.Unmarshal([]byte(keys.String), &t.Keys) != nil {
			return nil, recStale
		}
		if disp.Valid && json.Unmarshal([]byte(disp.String), &t.Display) != nil {
			return nil, recStale
		}
		out = append(out, t)
	}
	return out, rows.Err()
}
func recColumns(ctx context.Context, s *Session, t *recTable) error {
	rows, e := s.DB.QueryContext(ctx, `SELECT id,column_name,data_type,internal_column_id,version,source_comment,CASE meaning_mode WHEN 'CUSTOM' THEN local_text ELSE source_comment END FROM asset_columns WHERE table_id=:1 AND presence='PRESENT' AND (hidden_column=0 OR user_generated=1) ORDER BY column_id,internal_column_id`, t.TableID)
	if e != nil {
		return e
	}
	defer rows.Close()
	t.cols = map[string]recColumn{}
	for rows.Next() {
		var c recColumn
		var label sql.NullString
		if e = rows.Scan(&c.ID, &c.Name, &c.Type, &c.internalID, &c.Version, &c.Source, &label); e != nil {
			return e
		}
		c.Key = slices.Contains(t.Keys, c.ID)
		c.Meaning = label.String
		t.cols[c.ID] = c
	}
	return rows.Err()
}
func recLoad(ctx context.Context, s *Session, sys, member string, browse bool) (recTable, error) {
	var t recTable
	ms, e := recMembers(ctx, s, sys, member)
	if e != nil {
		return t, e
	}
	if len(ms) != 1 {
		return t, recDenied
	}
	t = ms[0]
	if browse && !t.Enabled {
		return t, recDenied
	}
	if e = recColumns(ctx, s, &t); e != nil || !browse {
		return t, e
	}
	rows, e := s.DB.QueryContext(ctx, `SELECT role_id,record_policy_json FROM asset_scope_roles WHERE scope_id=:1 ORDER BY role_id`, t.scope)
	if e != nil {
		return t, e
	}
	defer rows.Close()
	for rows.Next() {
		var id string
		var blob sql.NullString
		if e = rows.Scan(&id, &blob); e != nil {
			return t, e
		}
		if !slices.Contains(s.Roles, id) || !blob.Valid {
			continue
		}
		var policies struct {
			Members map[string]recPolicy `json:"members"`
		}
		decoder := json.NewDecoder(strings.NewReader(blob.String))
		decoder.DisallowUnknownFields()
		if decoder.Decode(&policies) != nil || decoder.Decode(new(any)) != io.EOF {
			return t, recDenied
		}
		if p, ok := policies.Members[member]; ok && len(p.Columns) > 0 {
			t.policies = append(t.policies, p)
		}
	}
	if e = rows.Err(); e != nil {
		return t, e
	}
	if len(t.policies) == 0 {
		return t, recDenied
	}
	return t, nil
}
func recRelations(ctx context.Context, s *Session, sys string) ([]recRelation, error) {
	// Resolve both memberships through the scope grant before exposing edges.
	ms, e := recMembers(ctx, s, sys, "")
	if e != nil {
		return nil, e
	}
	members := map[string]bool{}
	for _, m := range ms {
		members[m.ID] = true
	}
	rows, e := s.DB.QueryContext(ctx, `SELECT r.id,r.from_member_id,r.to_member_id,r.name,r.reverse_name,r.origin,r.constraint_id,r.status,r.version,c.from_column_id,c.to_column_id FROM asset_relations r JOIN asset_relation_columns c ON c.relation_id=r.id WHERE r.system_id=:1 ORDER BY r.id,c.position`, sys)
	if e != nil {
		return nil, e
	}
	defer rows.Close()
	out := []recRelation{}
	for rows.Next() {
		var r recRelation
		var p recPair
		var reverse, con sql.NullString
		if e = rows.Scan(&r.ID, &r.From, &r.To, &r.Name, &reverse, &r.Origin, &con, &r.Status, &r.Version, &p.From, &p.To); e != nil {
			return nil, e
		}
		if !members[r.From] || !members[r.To] {
			continue
		}
		r.Reverse = reverse.String
		r.ConstraintID = con.String
		if len(out) == 0 || out[len(out)-1].ID != r.ID {
			out = append(out, r)
		}
		last := &out[len(out)-1]
		last.Pairs = append(last.Pairs, p)
	}
	return out, rows.Err()
}
func recCandidates(ctx context.Context, s *Session, sys string) ([]recRelation, error) {
	ms, e := recMembers(ctx, s, sys, "")
	if e != nil {
		return nil, e
	}
	members := map[string]bool{}
	for _, m := range ms {
		members[m.ID] = true
	}
	rows, e := s.DB.QueryContext(ctx, `SELECT fk.id,fm.id,tm.id,fk.constraint_name,fc.column_id,pc.column_id FROM asset_constraints fk
 JOIN asset_constraints pk ON pk.owner=fk.r_owner AND pk.constraint_name=fk.r_constraint_name
 JOIN asset_scopes fs ON fs.id=fk.scope_id JOIN asset_scopes ts ON ts.id=pk.scope_id AND ts.target_fingerprint=fs.target_fingerprint
 JOIN asset_system_tables fm ON fm.table_id=fk.table_id JOIN asset_system_tables tm ON tm.table_id=pk.table_id AND tm.system_id=fm.system_id
 JOIN asset_constraint_columns fc ON fc.constraint_id=fk.id JOIN asset_constraint_columns pc ON pc.constraint_id=pk.id AND pc.position=fc.position
 WHERE fm.system_id=:1 AND fk.constraint_type='R' AND fk.status='ENABLED' AND fk.validated='VALIDATED' AND pk.status='ENABLED' AND pk.validated='VALIDATED'
 ORDER BY fk.id,tm.id,fc.position`, sys)
	if e != nil {
		return nil, e
	}
	defer rows.Close()
	out := []recRelation{}
	for rows.Next() {
		r := recRelation{Status: "PENDING", Origin: "ORACLE_FK"}
		var p recPair
		if e = rows.Scan(&r.ConstraintID, &r.From, &r.To, &r.Name, &p.From, &p.To); e != nil {
			return nil, e
		}
		if !members[r.From] || !members[r.To] {
			continue
		}
		if len(out) == 0 || out[len(out)-1].ConstraintID != r.ConstraintID || out[len(out)-1].To != r.To {
			out = append(out, r)
		}
		last := &out[len(out)-1]
		last.Pairs = append(last.Pairs, p)
	}
	return out, rows.Err()
}

// Compare the live dictionary before projecting any values so stale names cannot address replacement objects.
func recSource(ctx context.Context, s *Session, t recTable) (*sql.DB, func(), error) {
	db, release, e := s.Acquire(ctx, t.datasource)
	if e != nil {
		return nil, nil, e
	}
	var ok bool
	defer func() {
		if !ok {
			release()
		}
	}()
	fp, e := ReadFingerprint(ctx, db, t.path)
	if e != nil {
		return nil, nil, e
	}
	if fp != t.fingerprint {
		return nil, nil, recStale
	}
	suffix, e := dictionarySuffix(t.path)
	if e != nil {
		return nil, nil, e
	}
	q := fmt.Sprintf(`SELECT c.column_name,c.internal_column_id,c.data_type FROM all_tab_cols%s c JOIN all_objects%s o ON o.owner=c.owner AND o.object_name=c.table_name AND o.object_type='TABLE' AND o.subobject_name IS NULL WHERE c.owner=:1 AND c.table_name=:2 AND o.object_id=:3`, suffix, suffix)
	rows, e := db.QueryContext(ctx, q, t.owner, t.table, t.objectID)
	if e != nil {
		return nil, nil, e
	}
	defer rows.Close()
	type physical struct{ id, typ string }
	observed := map[string]physical{}
	for rows.Next() {
		var name string
		var p physical
		if e = rows.Scan(&name, &p.id, &p.typ); e != nil {
			return nil, nil, e
		}
		observed[name] = p
	}
	if e = rows.Err(); e != nil {
		return nil, nil, e
	}
	if len(observed) == 0 {
		return nil, nil, recStale
	}
	for _, c := range t.cols {
		if observed[c.Name] != (physical{c.internalID, c.Type}) {
			return nil, nil, recStale
		}
	}
	ok = true
	return db, release, nil
}
