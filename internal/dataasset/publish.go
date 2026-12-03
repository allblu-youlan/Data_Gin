package dataasset

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"

	"strconv"
	"strings"

	"github.com/godror/godror"
)

type pullTotals struct {
	Tables          int      `json:"tables"`
	SourceBusiness  int      `json:"sourceBusinessCount"`
	StoredBusiness  int      `json:"storedBusinessCount"`
	SourceTechnical int      `json:"sourceTechnicalCount"`
	StoredTechnical int      `json:"storedTechnicalCount"`
	Warnings        []string `json:"warnings,omitempty"`
}

func (j pullJob) publish(ctx context.Context, db *sql.DB, tables map[string]string, columns map[string]map[string]string) error {
	return inTx(ctx, db, func(tx *sql.Tx) error {
		var g int64
		if e := tx.QueryRowContext(ctx, "SELECT generation FROM asset_scopes WHERE id=:1 AND enabled=1 FOR UPDATE", j.scope).Scan(&g); e != nil {
			return e
		}
		if g != j.generation {
			return errCatalogChanged
		}
		headers, e := fetchDictionary(ctx, tx, "SELECT table_name,attributes_json FROM asset_scan_staging WHERE run_id=:1 AND lease_token=:2 AND object_type='TABLE' ORDER BY table_name", j.id, j.token)
		if e != nil {
			return e
		}
		seen := map[string]string{}
		totals := pullTotals{}
		for _, st := range headers {
			var meta discoveredTable
			if err := json.Unmarshal([]byte(st["attributes_json"]), &meta); err != nil {
				return err
			}
			name := meta.Header["table_name"]
			if st["table_name"] != name {
				return errCatalogChanged
			}
			seen[name] = meta.Header["object_id"]
			totals.Tables++
			for _, w := range meta.Warnings {
				totals.Warnings = append(totals.Warnings, name+"："+w)
			}
			id, err := j.mergeAsset(ctx, tx, "TABLE", j.scope, meta.Header)
			if err != nil {
				return err
			}
			staged, err := fetchDictionary(ctx, tx, "SELECT column_name,attributes_json FROM asset_scan_staging WHERE run_id=:1 AND lease_token=:2 AND table_name=:3 AND object_type='COLUMN' ORDER BY column_name", j.id, j.token, name)
			if err != nil {
				return err
			}
			keys, ids := map[string]string{}, map[string]string{}
			business, technical := 0, 0
			for _, item := range staged {
				var col dictionaryRow
				if err := json.Unmarshal([]byte(item["attributes_json"]), &col); err != nil {
					return err
				}
				key := col["column_name"]
				if key != item["column_name"] {
					return errCatalogChanged
				}
				keys[key] = col["internal_column_id"]
				cid, err := j.mergeAsset(ctx, tx, "COLUMN", id, col)
				if err != nil {
					return err
				}
				ids[key] = cid
				if col["hidden_column"] == "1" && col["user_generated"] == "0" {
					technical++
				} else {
					business++
				}
			}
			if err := compareCatalogKeys(name, columns[name], keys); err != nil {
				return err
			}
			if err := j.markMissing(ctx, tx, "asset_columns", "table_id", id); err != nil {
				return err
			}
			stored, err := fetchDictionary(ctx, tx, "SELECT column_name,internal_column_id,hidden_column,user_generated FROM asset_columns WHERE table_id=:1 AND presence='PRESENT'", id)
			if err != nil {
				return err
			}
			storedKeys, err := columnIdentityMap(stored)
			if err != nil {
				return err
			}
			if err := compareCatalogKeys(name, keys, storedKeys); err != nil {
				return err
			}
			totals.SourceBusiness += business
			totals.SourceTechnical += technical
			for _, col := range stored {
				if col["hidden_column"] == "1" && col["user_generated"] == "0" {
					totals.StoredTechnical++
				} else {
					totals.StoredBusiness++
				}
			}
			if err := j.replaceStructure(ctx, tx, id, ids, meta.Structure); err != nil {
				return err
			}
		}
		if err := compareCatalogKeys("", tables, seen); err != nil {
			return err
		}
		if totals.SourceBusiness != totals.StoredBusiness || totals.SourceTechnical != totals.StoredTechnical {
			return errCatalogChanged
		}
		if j.tableID == "" {
			if err := j.markMissing(ctx, tx, "asset_tables", "scope_id", j.scope); err != nil {
				return err
			}
			if _, err := tx.ExecContext(ctx, `UPDATE asset_columns SET presence='MISSING',version=version+1,missing_since=SYSTIMESTAMP
WHERE presence='PRESENT' AND table_id IN (SELECT id FROM asset_tables WHERE scope_id=:1 AND presence='MISSING')`, j.scope); err != nil {
				return err
			}
		}
		if _, err := tx.ExecContext(ctx, "UPDATE asset_scopes SET generation=generation+1,last_success_at=SYSTIMESTAMP WHERE id=:1", j.scope); err != nil {
			return err
		}
		b, e := json.Marshal(totals)
		if e != nil {
			return e
		}
		r, e := tx.ExecContext(ctx, "UPDATE asset_runs SET status='SUCCEEDED',finished_at=SYSTIMESTAMP,counts_json=:1,lease_until=NULL WHERE id=:2 AND lease_token=:3 AND status='RUNNING' AND lease_until>SYSTIMESTAMP", textLob(string(b)), j.id, j.token)
		if e != nil {
			return e
		}
		n, e := r.RowsAffected()
		if e != nil {
			return e
		}
		if n != 1 {
			return errors.New("采集租约已失效")
		}
		_, e = tx.ExecContext(ctx, "DELETE FROM asset_scan_staging WHERE run_id=:1", j.id)
		return e
	})
}
func (j pullJob) markMissing(ctx context.Context, tx *sql.Tx, table, parent, id string) error {
	_, err := tx.ExecContext(ctx, "UPDATE "+table+" SET presence='MISSING',version=version+1,missing_since=SYSTIMESTAMP WHERE "+parent+"=:1 AND presence='PRESENT' AND (last_seen_run_id IS NULL OR last_seen_run_id<>:2)", id, j.id)
	return err
}
func textLob(s string) any {
	if s == "" {
		return nil
	}
	return godror.Lob{Reader: strings.NewReader(s), IsClob: true}
}

// Bind only these known dictionary attributes, independent of names in the source schema.
var physicalAttributes = strings.Fields("column_id internal_column_id segment_column_id qualified_col_name data_type data_type_mod data_type_owner data_length char_length char_col_decl_length data_precision data_scale default_length char_used character_set_name collation nullable hidden_column user_generated virtual_column identity_column default_on_null default_expression virtual_expression identity_generation_type identity_sequence_name identity_options expression_read_state")

func dictBind(key, val string) any {
	switch key {
	case "default_expression", "virtual_expression", "identity_options", "qualified_col_name", "search_condition", "column_expression", "source_comment":
		return textLob(val)
	}
	if val == "" {
		return nil
	}
	return val
}
func (j pullJob) mergeAsset(ctx context.Context, tx *sql.Tx, kind, parent string, row dictionaryRow) (string, error) {
	rel, pk, name, identity := "asset_tables", "scope_id", "table_name", "object_id"
	attrs := []string{"object_id"}
	if kind == "COLUMN" {
		rel, pk, name, identity = "asset_columns", "table_id", "column_name", "internal_column_id"
		attrs = physicalAttributes
	}
	var id, original, presence, mode string
	var old, local sql.NullString
	err := tx.QueryRowContext(ctx, "SELECT id,"+identity+",source_comment,local_text,meaning_mode,presence FROM "+rel+" WHERE "+pk+"=:1 AND "+name+"=:2 AND identity_slot=0 FOR UPDATE", parent, row[name]).Scan(&id, &original, &old, &local, &mode, &presence)
	found := err == nil
	if err != nil && !errors.Is(err, sql.ErrNoRows) {
		return "", err
	}
	if found && original != row[identity] {
		// Keep all references pointing to the retired ID. The replacement starts in FOLLOW.
		if _, err := tx.ExecContext(ctx, "UPDATE "+rel+" SET identity_slot=id,presence='MISSING',missing_since=SYSTIMESTAMP,version=version+1 WHERE id=:1", id); err != nil {
			return "", err
		}
		if kind == "TABLE" {
			if _, err := tx.ExecContext(ctx, "UPDATE asset_columns SET presence='MISSING',missing_since=SYSTIMESTAMP,version=version+1 WHERE table_id=:1 AND presence='PRESENT'", id); err != nil {
				return "", err
			}
		}
		if err := audit(ctx, tx, j.scope, j.actor, kind, id, "IDENTITY_REPLACED", map[string]string{"physicalId": original}, map[string]string{"physicalId": row[identity]}); err != nil {
			return "", err
		}
		found = false
	}
	keys, binds, set := []string{}, []string{}, []string{}
	args := params{}
	add := func(k string, v any) {
		b := args.bind(v)
		keys = append(keys, k)
		binds = append(binds, b)
		set = append(set, k+"="+b)
	}
	for _, attr := range attrs {
		if found && (attr == "default_expression" || attr == "virtual_expression") && row["expression_read_state"] != "READ" {
			continue
		}
		if found && strings.HasPrefix(attr, "identity_") && attr != "identity_column" && row["identity_column"] == "1" && row["identity_generation_type"] == "" {
			continue
		}
		add(attr, dictBind(attr, row[attr]))
	}
	add("source_comment", textLob(row["source_comment"]))
	add("last_seen_run_id", j.id)
	if found {
		if old.String != row["source_comment"] || presence != "PRESENT" {
			set = append(set, "version=version+1")
		}
		if mode == "CUSTOM" && local.String == row["source_comment"] {
			add("base_comment", textLob(local.String))
		}
		set = append(set, "presence='PRESENT'", "missing_since=NULL", "last_seen_at=SYSTIMESTAMP", "source_observed_at=SYSTIMESTAMP")
		where := args.bind(id)
		_, err := tx.ExecContext(ctx, "UPDATE "+rel+" SET "+strings.Join(set, ",")+" WHERE id="+where, args...)
		return id, err
	}
	add(pk, parent)
	add(name, row[name])
	var newID int64
	out := args.bind(sql.Out{Dest: &newID})
	_, err = tx.ExecContext(ctx, "INSERT INTO "+rel+"("+strings.Join(keys, ",")+",source_observed_at) VALUES("+strings.Join(binds, ",")+",SYSTIMESTAMP) RETURNING id INTO "+out, args...)
	return strconv.FormatInt(newID, 10), err
}

type structureGroup struct {
	table, name, parent, children, childFK string
	fields, childFields                    []string
}

var structureGroups = []structureGroup{
	{"constraints", "constraint_name", "constraint_columns", "asset_constraint_columns", "constraint_id", strings.Fields("constraint_type status validated deferrable_state deferred_state delete_rule r_owner r_constraint_name index_owner index_name search_condition"), strings.Fields("column_name position")},
	{"indexes", "index_name", "index_columns", "asset_index_columns", "index_id", strings.Fields("index_type uniqueness visibility status partitioned"), strings.Fields("column_name position descend column_expression")},
}

func (j pullJob) replaceStructure(ctx context.Context, tx *sql.Tx, tid string, ids map[string]string, data map[string][]dictionaryRow) error {
	// A skipped LONG projection must not erase a previously observed expression.
	if err := retainIndexExpressions(ctx, tx, tid, data["index_columns"], ids); err != nil {
		return err
	}
	for _, g := range structureGroups {
		// An unavailable dictionary group retains its last complete snapshot.
		if _, ok := data[g.table]; !ok {
			continue
		}
		if _, ok := data[g.parent]; !ok {
			continue
		}
		table := "asset_" + g.table
		kept := map[[2]string]string{}
		for _, d := range data[g.table] {
			var id string
			err := tx.QueryRowContext(ctx, "SELECT id FROM "+table+" WHERE scope_id=:1 AND owner=:2 AND "+g.name+"=:3", j.scope, d["owner"], d[g.name]).Scan(&id)
			var args params
			names, binds, updates := []string{}, []string{}, []string{}
			add := func(k string, v any) {
				b := args.bind(v)
				names = append(names, k)
				binds = append(binds, b)
				updates = append(updates, k+"="+b)
			}
			add("table_id", tid)
			for _, k := range g.fields {
				if k == "search_condition" {
					if _, ok := d[k]; !ok {
						continue
					}
				}
				add(k, dictBind(k, d[k]))
			}
			switch {
			case errors.Is(err, sql.ErrNoRows):
				add("scope_id", j.scope)
				add("owner", d["owner"])
				add(g.name, d[g.name])
				var n int64
				b := args.bind(sql.Out{Dest: &n})
				_, err = tx.ExecContext(ctx, "INSERT INTO "+table+"("+strings.Join(names, ",")+") VALUES("+strings.Join(binds, ",")+") RETURNING id INTO "+b, args...)
				id = fmt.Sprint(n)
			case err == nil:
				b := args.bind(id)
				_, err = tx.ExecContext(ctx, "UPDATE "+table+" SET "+strings.Join(updates, ",")+" WHERE id="+b, args...)
			}
			if err != nil {
				return err
			}
			kept[[2]string{d["owner"], d[g.name]}] = id
			if _, err = tx.ExecContext(ctx, "DELETE FROM "+g.children+" WHERE "+g.childFK+"=:1", id); err != nil {
				return err
			}
		}
		for _, d := range data[g.parent] {
			pid, ok := kept[[2]string{d["owner"], d[g.name]}]
			if !ok {
				return errCatalogChanged
			}
			args := params{pid, ids[d["column_name"]]}
			binds := []string{":1", ":2"}
			for _, k := range g.childFields {
				binds = append(binds, args.bind(dictBind(k, d[k])))
			}
			_, err := tx.ExecContext(ctx, "INSERT INTO "+g.children+"("+g.childFK+",column_id,"+strings.Join(g.childFields, ",")+") VALUES("+strings.Join(binds, ",")+")", args...)
			if err != nil {
				return err
			}
		}
		previous, err := fetchDictionary(ctx, tx, "SELECT id,owner,"+g.name+" FROM "+table+" WHERE table_id=:1", tid)
		if err != nil {
			return err
		}
		for _, d := range previous {
			if _, exists := kept[[2]string{d["owner"], d[g.name]}]; !exists {
				if _, err = tx.ExecContext(ctx, "DELETE FROM "+table+" WHERE id=:1", d["id"]); err != nil {
					return err
				}
			}
		}
	}
	if _, ok := data["partition_keys"]; !ok {
		return nil
	}
	if _, e := tx.ExecContext(ctx, "DELETE FROM asset_partition_keys WHERE table_id=:1", tid); e != nil {
		return e
	}
	for _, d := range data["partition_keys"] {
		if _, e := tx.ExecContext(ctx, "INSERT INTO asset_partition_keys(table_id,position,key_level,column_name,column_id) VALUES(:1,:2,:3,:4,:5)", tid, d["position"], d["key_level"], d["column_name"], ids[d["column_name"]]); e != nil {
			return e
		}
	}
	return nil
}

func retainIndexExpressions(ctx context.Context, tx *sql.Tx, tableID string, cols []dictionaryRow, ids map[string]string) error {
	if len(cols) == 0 {
		return nil
	}
	// The collector emits this key on every member after a successful query,
	// including a known NULL value on plain indexes.
	if _, read := cols[0]["column_expression"]; read {
		return nil
	}
	rows, e := fetchDictionary(ctx, tx, `SELECT i.owner,i.index_name,c.position,c.column_id,c.column_name,c.column_expression
 FROM asset_indexes i JOIN asset_index_columns c ON c.index_id=i.id WHERE i.table_id=:1 AND c.column_expression IS NOT NULL`, tableID)
	if e != nil {
		return e
	}
	type member struct{ owner, index, position, columnID, columnName string }
	observed := map[member]string{}
	for _, row := range rows {
		observed[member{row["owner"], row["index_name"], row["position"], row["column_id"], row["column_name"]}] = row["column_expression"]
	}
	for _, col := range cols {
		key := member{col["owner"], col["index_name"], col["position"], ids[col["column_name"]], col["column_name"]}
		if expression, found := observed[key]; found {
			col["column_expression"] = expression
		}
	}
	return nil
}
