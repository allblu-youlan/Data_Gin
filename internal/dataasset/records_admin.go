package dataasset

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"strconv"
	"strings"
	"unicode/utf8"
)

func recBit(v bool) int {
	if v {
		return 1
	}
	return 0
}
func recUpdated(r sql.Result, err error) error {
	if err != nil {
		return err
	}
	n, e := r.RowsAffected()
	if e != nil {
		return e
	}
	if n != 1 {
		return recConflict
	}
	return nil
}
func recAdminSystem(ctx context.Context, s *Session, sys string) error {
	args := []any{sql.Named("system_id", sys), sql.Named("actor", s.Actor)}
	cond := recRoleClause(s, "t", &args)
	var check string
	return s.DB.QueryRowContext(ctx, `SELECT y.id FROM asset_systems y WHERE y.id=:system_id AND (y.updated_by=:actor OR EXISTS (SELECT 1 FROM asset_system_tables m WHERE m.system_id=y.id)) AND NOT EXISTS(SELECT 1 FROM asset_system_tables m JOIN asset_tables t ON t.id=m.table_id WHERE m.system_id=y.id AND NOT (`+cond+"))", args...).Scan(&check)
}
func recSaveSystem(ctx context.Context, s *Session, id string, b recSystem) (any, error) {
	b.Name = strings.TrimSpace(b.Name)
	b.Code = strings.TrimSpace(b.Code)
	if b.Name == "" || b.Code == "" || utf8.RuneCountInString(b.Name) > 200 || utf8.RuneCountInString(b.Code) > 128 {
		return nil, recBad("系统名称或编码为空或过长")
	}
	if id == "" {
		var n int64
		_, e := s.DB.ExecContext(ctx, `INSERT INTO asset_systems(system_code,name,enabled,updated_by) VALUES(:1,:2,:3,:4) RETURNING id INTO :5`, b.Code, b.Name, recBit(b.Enabled), s.Actor, sql.Out{Dest: &n})
		b.ID = strconv.FormatInt(n, 10)
		b.Version = 1
		return b, e
	}
	if e := recAdminSystem(ctx, s, id); e != nil {
		return nil, e
	}
	e := recUpdated(s.DB.ExecContext(ctx, `UPDATE asset_systems SET system_code=:1,name=:2,enabled=:3,updated_by=:4,updated_at=SYSTIMESTAMP,version=version+1 WHERE id=:5 AND version=:6`, b.Code, b.Name, recBit(b.Enabled), s.Actor, id, b.Version))
	b.ID = id
	b.Version++
	return b, e
}
func recTableForMember(ctx context.Context, s *Session, m recMember) (recTable, error) {
	t := recTable{recMember: m}
	args := []any{sql.Named("table_id", m.TableID)}
	permission := recRoleClause(s, "t", &args)
	e := s.DB.QueryRowContext(ctx, `SELECT t.scope_id,t.table_name,t.object_id,sc.owner,sc.read_ds_id,sc.access_path,sc.target_fingerprint FROM asset_tables t JOIN asset_scopes sc ON sc.id=t.scope_id WHERE t.id=:table_id AND t.presence='PRESENT' AND sc.enabled=1 AND `+permission, args...).Scan(&t.scope, &t.table, &t.objectID, &t.owner, &t.datasource, &t.path, &t.fingerprint)
	if e != nil {
		return t, e
	}
	e = recColumns(ctx, s, &t)
	return t, e
}

// An enabled and validated primary or non-null unique constraint proves the
// complete key without grouping every row of a large production table.
func recDeclaredKey(ctx context.Context, db *sql.DB, link string, t recTable) (bool, error) {
	q := "SELECT k.constraint_name,c.column_name,v.nullable FROM all_constraints" + link + " k JOIN all_cons_columns" + link + " c ON c.owner=k.owner AND c.constraint_name=k.constraint_name AND c.table_name=k.table_name JOIN all_tab_cols" + link + " v ON v.owner=c.owner AND v.table_name=c.table_name AND v.column_name=c.column_name WHERE k.owner=:1 AND k.table_name=:2 AND k.constraint_type IN ('P','U') AND k.status='ENABLED' AND k.validated='VALIDATED'"
	rows, e := db.QueryContext(ctx, q, t.owner, t.table)
	if e != nil {
		return false, e
	}
	defer rows.Close()
	members := map[string][]string{}
	for rows.Next() {
		var name, col, nullable string
		if e = rows.Scan(&name, &col, &nullable); e != nil {
			return false, e
		}
		if nullable != "N" {
			col = ""
		}
		members[name] = append(members[name], col)
	}
	if e = rows.Err(); e != nil {
		return false, e
	}
	names := make([]string, len(t.Keys))
	for i, id := range t.Keys {
		names[i] = t.cols[id].Name
	}
	for _, cols := range members {
		if len(cols) == len(names) && recContains(cols, names) {
			return true, nil
		}
	}
	return false, nil
}
func recValidateMember(ctx context.Context, s *Session, t recTable) error {
	seen := map[string]bool{}
	for _, id := range t.Display {
		col, ok := t.cols[id]
		if !ok || recDataKind(col.Type) == "" || seen[id] {
			return recBad("浏览列重复、不存在或类型不支持")
		}
		seen[id] = true
	}
	if _, err := recOrder(t, t.Sort); err != nil {
		return err
	}
	if !recContains(t.Display, t.Keys) {
		return recBad("浏览列须包含完整行键")
	}
	if t.Enabled && len(t.Display) == 0 {
		return recBad("请先选择浏览列")
	}
	if len(t.Keys) == 0 || !t.Enabled {
		return nil
	}
	cols, nulls := []string{}, []string{}
	seen = map[string]bool{}
	for _, id := range t.Keys {
		col, ok := t.cols[id]
		if !ok || !recKeyable(col) || seen[id] {
			return recBad("请设置有效的有序行键")
		}
		seen[id] = true
		n := recIdent(col.Name)
		cols = append(cols, n)
		nulls = append(nulls, n+" IS NULL")
	}
	db, release, e := recSource(ctx, s, t)
	if e != nil {
		return e
	}
	defer release()
	link, e := dictionarySuffix(t.path)
	if e != nil {
		return e
	}
	declared, e := recDeclaredKey(ctx, db, link, t)
	if e != nil {
		return e
	}
	if declared {
		return nil
	}
	sqlText := "SELECT 1 FROM " + recIdent(t.owner) + "." + recIdent(t.table) + link + " GROUP BY " + strings.Join(cols, ",") + " HAVING COUNT(*) > 1 OR " + strings.Join(nulls, " OR ") + " FETCH FIRST 1 ROW ONLY"
	var dummy int
	e = db.QueryRowContext(ctx, sqlText).Scan(&dummy)
	if errors.Is(e, sql.ErrNoRows) {
		return nil
	}
	if e != nil {
		return e
	}
	return recBad("行键含空值或重复组合，请复核所有维度")
}
func recArray[T any](a []T) string {
	if a == nil {
		return "[]"
	}
	b, _ := json.Marshal(a)
	return string(b)
}
func recSaveMember(ctx context.Context, s *Session, sys, id string, b recMember) (any, error) {
	if !validAssetID(b.TableID) || utf8.RuneCountInString(b.Name) > 200 {
		return nil, recBad("成员表 ID 或显示名称无效")
	}
	if e := recAdminSystem(ctx, s, sys); e != nil {
		return nil, e
	}
	if id != "" {
		old, e := recMembers(ctx, s, sys, id)
		if e != nil {
			return nil, e
		}
		if len(old) != 1 || old[0].TableID != b.TableID {
			return nil, recDenied
		}
		if b.Sort == nil {
			b.Sort = old[0].Sort
		}
	}
	t, e := recTableForMember(ctx, s, b)
	if e != nil {
		return nil, e
	}
	if e = recValidateMember(ctx, s, t); e != nil {
		return nil, e
	}
	e = inTx(ctx, s.DB, func(tx *sql.Tx) error {
		if id == "" {
			var n int64
			_, err := tx.ExecContext(ctx, `INSERT INTO asset_system_tables(system_id,table_id,display_name,browse_enabled,row_key_json,display_columns_json,sort_json) VALUES(:1,:2,:3,:4,:5,:6,:7) RETURNING id INTO :8`, sys, b.TableID, b.Name, recBit(b.Enabled), recArray(b.Keys), recArray(b.Display), recArray(b.Sort), sql.Out{Dest: &n})
			if err != nil {
				return err
			}
			b.ID = strconv.FormatInt(n, 10)
			b.Version = 1
		} else {
			err := recUpdated(tx.ExecContext(ctx, `UPDATE asset_system_tables SET display_name=:1,browse_enabled=:2,row_key_json=:3,display_columns_json=:4,sort_json=:5,version=version+1 WHERE id=:6 AND system_id=:7 AND table_id=:8 AND version=:9`, b.Name, recBit(b.Enabled), recArray(b.Keys), recArray(b.Display), recArray(b.Sort), id, sys, b.TableID, b.Version))
			if err != nil {
				return err
			}
			b.ID = id
			b.Version++
		}
		return audit(ctx, tx, t.scope, s.Actor, "MEMBER", b.ID, "CONFIGURE_MEMBER", nil, b)
	})
	return b, e
}
func recSaveRelation(ctx context.Context, s *Session, sys, id string, b recRelation) (any, error) {
	if !validAssetID(b.From) || !validAssetID(b.To) || utf8.RuneCountInString(b.Name) > 200 || utf8.RuneCountInString(b.Reverse) > 200 {
		return nil, recBad("成员表 ID 或关系名称无效")
	}
	if e := recAdminSystem(ctx, s, sys); e != nil {
		return nil, e
	}
	left, e := recLoad(ctx, s, sys, b.From, false)
	if e != nil {
		return nil, e
	}
	right, e := recLoad(ctx, s, sys, b.To, false)
	if e != nil {
		return nil, e
	}
	b.Name = strings.TrimSpace(b.Name)
	if b.Origin == "" {
		b.Origin = "MANUAL"
	}
	if b.Status == "" {
		b.Status = "ACTIVE"
	}
	if b.Name == "" || (b.Status != "ACTIVE" && b.Status != "DISABLED") || (b.Origin != "MANUAL" && b.Origin != "ORACLE_FK") {
		return nil, recBad("关系名称、状态或来源不正确")
	}
	if e = recValidateMapping(b, left, right); e != nil {
		return nil, e
	}
	_, _, leftCols, rightCols := b.sides(false)
	if !recContains(left.Display, leftCols) || !recContains(right.Display, rightCols) {
		return nil, recBad("请先将映射列加入两端成员表的浏览列")
	}
	if b.Origin == "ORACLE_FK" {
		candidates, e := recCandidates(ctx, s, sys)
		if e != nil {
			return nil, e
		}
		if !recCandidateMatch(candidates, b) {
			return nil, recBad("外键候选已变更")
		}
	} else {
		b.ConstraintID = ""
	}
	e = inTx(ctx, s.DB, func(tx *sql.Tx) error {
		if id == "" {
			var n int64
			_, err := tx.ExecContext(ctx, `INSERT INTO asset_relations(system_id,from_member_id,to_member_id,name,reverse_name,origin,constraint_id,status) VALUES(:1,:2,:3,:4,:5,:6,:7,:8) RETURNING id INTO :9`, sys, b.From, b.To, b.Name, b.Reverse, b.Origin, b.ConstraintID, b.Status, sql.Out{Dest: &n})
			if err != nil {
				return err
			}
			b.ID = strconv.FormatInt(n, 10)
			b.Version = 1
		} else {
			err := recUpdated(tx.ExecContext(ctx, `UPDATE asset_relations SET from_member_id=:1,to_member_id=:2,name=:3,reverse_name=:4,origin=:5,constraint_id=:6,status=:7,version=version+1 WHERE id=:8 AND system_id=:9 AND version=:10`, b.From, b.To, b.Name, b.Reverse, b.Origin, b.ConstraintID, b.Status, id, sys, b.Version))
			if err != nil {
				return err
			}
			if _, err = tx.ExecContext(ctx, "DELETE FROM asset_relation_columns WHERE relation_id=:1", id); err != nil {
				return err
			}
			b.ID = id
			b.Version++
		}
		for i, p := range b.Pairs {
			if _, err := tx.ExecContext(ctx, `INSERT INTO asset_relation_columns(relation_id,position,from_column_id,to_column_id) VALUES(:1,:2,:3,:4)`, b.ID, i+1, p.From, p.To); err != nil {
				return err
			}
		}
		return audit(ctx, tx, left.scope, s.Actor, "RELATION", b.ID, "CONFIGURE_RELATION", nil, b)
	})
	return b, e
}
