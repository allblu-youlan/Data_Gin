package dataasset

import (
	"context"
	"crypto/sha256"
	"database/sql"
	"errors"
	"fmt"
	"regexp"
	"strconv"
	"strings"
)

var dbLinkName = regexp.MustCompile("^[A-Za-z][A-Za-z0-9_$#]*(?:[.][A-Za-z0-9_$#]+)*$")

func dictionarySuffix(path string) (string, error) {
	if path == "DIRECT" {
		return "", nil
	}
	if !dbLinkName.MatchString(path) || len(path) > 128 {
		return "", errors.New("DB Link 名称无效")
	}
	return "@" + path, nil
}

// ReadFingerprint uses target-side dictionary views on both direct and linked sessions.
// GLOBAL_NAME identifies the PDB; the database id and unique name distinguish databases.
func ReadFingerprint(ctx context.Context, db *sql.DB, accessPath string) (string, error) {
	link, err := dictionarySuffix(accessPath)
	if err != nil {
		return "", err
	}
	var dbid, uniqueName, globalName string
	err = db.QueryRowContext(ctx, "SELECT TO_CHAR(d.dbid), d.db_unique_name, g.global_name FROM v$database"+link+" d CROSS JOIN global_name"+link+" g").Scan(&dbid, &uniqueName, &globalName)
	if err != nil {
		return "", fmt.Errorf("读取目标数据库及 PDB 身份: %w", err)
	}
	if dbid == "" || uniqueName == "" || globalName == "" {
		return "", errors.New("Oracle 目标身份不完整")
	}
	return fmt.Sprintf("%x", sha256.Sum256([]byte(dbid+"\x00"+uniqueName+"\x00"+globalName))), nil
}

// Oracle NULL is represented by the absence of a key. Numeric dictionary fields
// are integral and kept as decimal strings through staging (including 0 and negative scale).
type dictionaryRow map[string]string
type readQuerier interface {
	QueryContext(context.Context, string, ...any) (*sql.Rows, error)
}

func fetchDictionary(ctx context.Context, q readQuerier, query string, args ...any) ([]dictionaryRow, error) {
	rows, err := q.QueryContext(ctx, query, args...)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	cols, err := rows.Columns()
	if err != nil {
		return nil, err
	}
	for i := range cols {
		cols[i] = strings.ToLower(cols[i])
	}
	out := []dictionaryRow{}
	for rows.Next() {
		values := make([]sql.NullString, len(cols))
		scan := make([]any, len(cols))
		for i := range scan {
			scan[i] = &values[i]
		}
		if err := rows.Scan(scan...); err != nil {
			return nil, err
		}
		row := dictionaryRow{}
		for i, val := range values {
			if val.Valid {
				row[cols[i]] = val.String
			}
		}
		out = append(out, row)
	}
	return out, rows.Err()
}

const discoverTablesSQL = `SELECT t.table_name, o.object_id, c.comments AS source_comment
FROM all_tables# t
JOIN all_objects# o ON o.owner=t.owner AND o.object_name=t.table_name AND o.object_type='TABLE' AND o.subobject_name IS NULL
LEFT JOIN all_tab_comments# c ON c.owner=t.owner AND c.table_name=t.table_name AND c.table_type='TABLE'
WHERE t.owner=:1 AND NVL(t.dropped,'NO')='NO' AND t.nested='NO' AND t.secondary='N'
AND (t.iot_type IS NULL OR t.iot_type='IOT') AND o.generated='N'
AND NOT EXISTS(SELECT 1 FROM all_mviews# m WHERE m.owner=t.owner AND m.mview_name=t.table_name)`
const discoverColumnsSQL = `SELECT c.column_name,c.column_id,c.internal_column_id,c.segment_column_id,c.qualified_col_name,c.data_type,c.data_type_mod,c.data_type_owner,
c.data_length,c.char_length,c.char_col_decl_length,c.char_used,c.character_set_name,c.collation,c.data_precision,c.data_scale,
c.nullable,c.hidden_column,c.user_generated,c.virtual_column,c.identity_column,c.default_on_null,c.default_length,cc.comments AS source_comment
FROM all_tab_cols# c LEFT JOIN all_col_comments# cc ON cc.owner=c.owner AND cc.table_name=c.table_name AND cc.column_name=c.column_name
WHERE c.owner=:1 AND c.table_name=:2 ORDER BY c.column_id NULLS LAST,c.internal_column_id`

type structureSpec struct{ group, sql string }

var structureQueries = []structureSpec{
	{"constraints", `SELECT owner,constraint_name,constraint_type,status,validated,deferrable AS deferrable_state,deferred AS deferred_state,delete_rule,r_owner,r_constraint_name,index_owner,index_name FROM all_constraints# WHERE owner=:1 AND table_name=:2`},
	{"constraint_columns", `SELECT owner,constraint_name,column_name,position FROM all_cons_columns# WHERE owner=:1 AND table_name=:2`},
	{"indexes", `SELECT owner,index_name,index_type,uniqueness,visibility,status,partitioned FROM all_indexes# WHERE table_owner=:1 AND table_name=:2`},
	{"index_columns", `SELECT index_owner AS owner,index_name,column_name,column_position AS position,descend FROM all_ind_columns# WHERE table_owner=:1 AND table_name=:2`},
	{"partition_keys", `SELECT 'PARTITION' AS key_level,column_name,column_position AS position FROM all_part_key_columns# WHERE owner=:1 AND name=:2 AND object_type='TABLE' UNION ALL SELECT 'SUBPARTITION' AS key_level,column_name,column_position AS position FROM all_subpart_key_columns# WHERE owner=:3 AND name=:4 AND object_type='TABLE'`},
}

type discoveredTable struct {
	Header    dictionaryRow              `json:"header"`
	Structure map[string][]dictionaryRow `json:"structure"`
	Warnings  []string                   `json:"warnings,omitempty"`
}
type sourceDirectory struct {
	read               func(context.Context, string, ...any) ([]dictionaryRow, error)
	owner, link, table string
}

func (s sourceDirectory) query(ctx context.Context, query string, args ...any) ([]dictionaryRow, error) {
	return s.read(ctx, strings.ReplaceAll(query, "#", s.link), args...)
}
func (s sourceDirectory) tables(ctx context.Context) ([]dictionaryRow, error) {
	query := discoverTablesSQL
	args := []any{s.owner}
	if s.table != "" {
		query += " AND t.table_name=:2"
		args = append(args, s.table)
	}
	return s.query(ctx, query+" ORDER BY t.table_name", args...)
}
func (s sourceDirectory) scanTable(ctx context.Context, header dictionaryRow) (discoveredTable, []dictionaryRow, error) {
	table := header["table_name"]
	args := []any{s.owner, table}
	meta := discoveredTable{Header: header, Structure: map[string][]dictionaryRow{}}
	cols, err := s.query(ctx, discoverColumnsSQL, args...)
	if err != nil {
		return meta, nil, err
	}
	if len(cols) == 0 {
		return meta, nil, fmt.Errorf("表 %s 未返回字段清单", table)
	}
	byName := map[string]dictionaryRow{}
	for _, col := range cols {
		for _, key := range []string{"nullable", "hidden_column", "user_generated", "virtual_column", "identity_column", "default_on_null"} {
			switch col[key] {
			case "YES", "Y":
				col[key] = "1"
			case "NO", "N":
				col[key] = "0"
			case "":
			default:
				return meta, nil, fmt.Errorf("未知 Oracle 标志 %s", key)
			}
		}
		byName[col["column_name"]] = col
		col["expression_read_state"] = "UNAVAILABLE"
	}
	// LONG cannot be fetched over some DB links. Keep the previous expression on a partial read.
	defaults, err := s.query(ctx, `SELECT column_name,data_default FROM all_tab_cols# WHERE owner=:1 AND table_name=:2`, args...)
	if err != nil {
		meta.Warnings = append(meta.Warnings, "字段表达式不可读取")
	} else {
		for _, d := range defaults {
			col := byName[d["column_name"]]
			if col == nil {
				continue
			}
			if n, _ := strconv.Atoi(col["default_length"]); n > len(d["data_default"]) {
				col["expression_read_state"] = "ERROR"
				meta.Warnings = append(meta.Warnings, col["column_name"]+" 表达式长度不足")
				continue
			}
			col["expression_read_state"] = "READ"
			if d["data_default"] != "" {
				key := "default_expression"
				if col["virtual_column"] == "1" {
					key = "virtual_expression"
				}
				col[key] = d["data_default"]
			}
		}
	}
	identities, err := s.query(ctx, `SELECT column_name,generation_type AS identity_generation_type, sequence_name AS identity_sequence_name,identity_options FROM all_tab_identity_cols# WHERE owner=:1 AND table_name=:2`, args...)
	if err != nil {
		meta.Warnings = append(meta.Warnings, "标识列生成规则不可读取")
	} else {
		for _, row := range identities {
			if col := byName[row["column_name"]]; col != nil {
				for k, v := range row {
					col[k] = v
				}
			}
		}
	}
	for _, spec := range structureQueries {
		binds := args
		if spec.group == "partition_keys" {
			binds = []any{s.owner, table, s.owner, table}
		}
		items, err := s.query(ctx, spec.sql, binds...)
		if err != nil {
			meta.Warnings = append(meta.Warnings, spec.group+" 不可读取")
			continue
		}
		meta.Structure[spec.group] = items
	}
	extra := []struct{ group, statement, identity, field string }{
		{"constraints", `SELECT owner,constraint_name,search_condition FROM all_constraints# WHERE owner=:1 AND table_name=:2 AND constraint_type='C'`, "constraint_name", "search_condition"},
		{"index_columns", `SELECT index_owner AS owner,index_name,column_position AS position,column_expression FROM all_ind_expressions# WHERE table_owner=:1 AND table_name=:2`, "index_name", "column_expression"},
	}
	for _, s1 := range extra {
		expr, err := s.query(ctx, s1.statement, args...)
		if err != nil {
			meta.Warnings = append(meta.Warnings, s1.field+" 不可读取")
			continue
		}
		lookup := map[[3]string]string{}
		for _, r := range expr {
			lookup[[3]string{r["owner"], r[s1.identity], r["position"]}] = r[s1.field]
		}
		for _, r := range meta.Structure[s1.group] {
			r[s1.field] = lookup[[3]string{r["owner"], r[s1.identity], r["position"]}]
		}
	}
	return meta, cols, nil
}
