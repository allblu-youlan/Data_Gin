package qimaisync

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"regexp"
	"strconv"
	"strings"
)

type oracleSchemaColumn struct {
	name, ddl, comment string
	notNull            bool
	identity           bool
	defaultSQL         string
}
type oracleSchemaTable struct {
	name, comment string
	columns       []oracleSchemaColumn
	keys          []string
	uniqueKeys    []string
}

// Initialize performs only schema setup. Oracle implicitly commits DDL; it must
// never share the transaction that publishes business rows.
func (s *OracleStore) Initialize(ctx context.Context) error {
	tx, err := s.begin(ctx)
	if err != nil {
		return err
	}
	defer tx.Rollback()
	for _, table := range oracleSchemas() {
		columns, err := oracleReadSchema(ctx, tx, table.name)
		if err != nil {
			return err
		}
		if len(columns) == 0 {
			_, createErr := tx.ExecContext(ctx, oracleCreateTable(table))
			if createErr != nil {
				var coded interface{ Code() int }
				if !errors.As(createErr, &coded) || coded.Code() != 955 {
					return oracleError("create qimai table "+table.name, createErr)
				}
			}
			// Another process may have created the name first; validate its actual
			// shape rather than treating ORA-00955 as proof of compatibility.
			columns, err = oracleReadSchema(ctx, tx, table.name)
			if err != nil {
				return err
			}
			if err := oracleCheckSchema(table, columns); err != nil {
				return err
			}
			if err := oracleCheckPrimaryKey(ctx, tx, table); err != nil {
				return err
			}
			if err := oracleCheckBusinessUnique(ctx, tx, table); err != nil {
				return err
			}
			if createErr == nil {
				if err := oracleWriteComments(ctx, tx, table); err != nil {
					return err
				}
			}
		} else {
			if err := oracleCheckSchema(table, columns); err != nil {
				return err
			}
			if err := oracleCheckPrimaryKey(ctx, tx, table); err != nil {
				return err
			}
			if err := oracleCheckBusinessUnique(ctx, tx, table); err != nil {
				return err
			}
		}
	}
	if err := tx.Commit(); err != nil {
		return oracleError("finish qimai schema initialization", err)
	}
	return nil
}

func oracleSchemas() []oracleSchemaTable {
	schemas := []oracleSchemaTable{{
		name: "QIMAI_SYNC_RUN", comment: "企迈销售及退款同步运行记录", keys: []string{"RUN_ID"},
		columns: []oracleSchemaColumn{
			{name: "RUN_ID", ddl: "NVARCHAR2(36)", notNull: true, comment: "同步运行编号"},
			{name: "STATUS", ddl: "NVARCHAR2(16)", notNull: true, comment: "运行状态"},
			{name: "STARTED_AT", ddl: "TIMESTAMP(9)", notNull: true, comment: "开始时间"},
			{name: "FINISHED_AT", ddl: "TIMESTAMP(9)", comment: "结束时间"},
			{name: "PUBLISHED_AT", ddl: "TIMESTAMP(9)", comment: "发布时间"},
			{name: "SALES_COUNT", ddl: "NUMBER(20,0)", comment: "销售发布行数"},
			{name: "REFUND_COUNT", ddl: "NUMBER(20,0)", comment: "退款发布行数"},
			{name: "ERROR_SUMMARY", ddl: "NVARCHAR2(500)", comment: "脱敏错误摘要"},
		},
	}}
	for _, table := range Tables() {
		business := oracleSchemaTable{name: table.Target, comment: table.Source, keys: []string{"ID"}, uniqueKeys: append([]string(nil), table.Keys...)}
		business.columns = append(business.columns, oracleSchemaColumn{name: "ID", ddl: "NUMBER", identity: true, notNull: true, comment: "Oracle自增主键"})
		stage := oracleSchemaTable{name: table.Stage, comment: table.Source + " 同步暂存", keys: append([]string{"RUN_ID"}, table.Keys...)}
		stage.columns = append(stage.columns, oracleSchemaColumn{name: "RUN_ID", ddl: "NVARCHAR2(36)", notNull: true, comment: "同步运行编号"})
		for _, col := range table.Columns {
			notNull := false
			for _, key := range table.Keys {
				if key == col.Target {
					notNull = true
				}
			}
			spec := oracleSchemaColumn{name: col.Target, ddl: col.DDLType, comment: col.Source, notNull: notNull}
			business.columns = append(business.columns, spec)
			stage.columns = append(stage.columns, spec)
		}
		hash := oracleSchemaColumn{name: "ROW_HASH", ddl: "VARCHAR2(64)", notNull: true, comment: "规范化行内容哈希"}
		business.columns = append(business.columns, hash)
		business.columns = append(business.columns,
			oracleSchemaColumn{name: "CREATED_AT", ddl: "TIMESTAMP(9)", defaultSQL: "SYSTIMESTAMP", notNull: true, comment: "首次写入时间"},
			oracleSchemaColumn{name: "UPDATED_AT", ddl: "TIMESTAMP(9)", defaultSQL: "SYSTIMESTAMP", notNull: true, comment: "最后更新写入时间"},
			oracleSchemaColumn{name: "SYNC_RUN_ID", ddl: "NVARCHAR2(36)", notNull: true, comment: "最后写入的同步运行编号"},
		)
		stage.columns = append(stage.columns, hash)
		schemas = append(schemas, business, stage)
	}
	return schemas
}

func oracleCreateTable(table oracleSchemaTable) string {
	definitions := make([]string, 0, len(table.columns)+1)
	for _, col := range table.columns {
		definition := col.name + " " + col.ddl
		if col.identity {
			definition += " GENERATED ALWAYS AS IDENTITY"
		}
		if col.defaultSQL != "" {
			definition += " DEFAULT " + col.defaultSQL
		}
		if col.notNull {
			definition += " NOT NULL"
		}
		definitions = append(definitions, definition)
	}
	definitions = append(definitions, "PRIMARY KEY ("+strings.Join(table.keys, ", ")+")")
	if len(table.uniqueKeys) > 0 {
		definitions = append(definitions, "UNIQUE ("+strings.Join(table.uniqueKeys, ", ")+")")
	}
	return "CREATE TABLE " + table.name + " (" + strings.Join(definitions, ", ") + ")"
}

type oracleColumnMetadata struct {
	name, kind, nullable string
	identity             string
	defaultSQL           sql.NullString
	length               int64
	precision, scale     sql.NullInt64
}

func oracleReadSchema(ctx context.Context, tx *sql.Tx, name string) ([]oracleColumnMetadata, error) {
	rows, err := tx.QueryContext(ctx, `SELECT c.column_name, c.data_type, c.char_length, c.data_precision, c.data_scale, c.nullable, c.identity_column, c.data_default FROM user_tab_columns c JOIN user_tables t ON t.table_name = c.table_name WHERE c.table_name = :1 ORDER BY c.column_id`, name)
	if err != nil {
		return nil, oracleError("inspect qimai table "+name, err)
	}
	defer rows.Close()
	var columns []oracleColumnMetadata
	for rows.Next() {
		var col oracleColumnMetadata
		if err := rows.Scan(&col.name, &col.kind, &col.length, &col.precision, &col.scale, &col.nullable, &col.identity, &col.defaultSQL); err != nil {
			return nil, oracleError("read qimai column metadata", err)
		}
		columns = append(columns, col)
	}
	if err := rows.Err(); err != nil {
		return nil, oracleError("iterate qimai column metadata", err)
	}
	return columns, nil
}

var oracleDDLPattern = regexp.MustCompile(`^(NVARCHAR2|VARCHAR2|NUMBER)(?:\(([0-9]+)(?:,([0-9]+))?\))?$`)

func oracleCheckSchema(table oracleSchemaTable, actual []oracleColumnMetadata) error {
	conflict := func() error {
		return fmt.Errorf("qimai oracle schema conflict for %s; existing table was preserved", table.name)
	}
	if len(actual) != len(table.columns) {
		return conflict()
	}
	for i, col := range table.columns {
		got := actual[i]
		if got.name != col.name || (col.notNull && got.nullable != "N") || (!col.notNull && got.nullable != "Y") {
			return conflict()
		}
		if col.identity != (got.identity == "YES") {
			return conflict()
		}
		if col.defaultSQL != "" && strings.ToUpper(strings.TrimSpace(got.defaultSQL.String)) != col.defaultSQL {
			return conflict()
		}
		switch col.ddl {
		case "NCLOB", "CLOB":
			if got.kind != col.ddl {
				return conflict()
			}
		case "TIMESTAMP(9)":
			if got.kind != "TIMESTAMP(9)" {
				return conflict()
			}
		default:
			parts := oracleDDLPattern.FindStringSubmatch(col.ddl)
			if len(parts) == 0 || got.kind != parts[1] {
				return conflict()
			}
			if parts[1] == "NUMBER" {
				if parts[2] == "" {
					if got.precision.Valid || got.scale.Valid {
						return conflict()
					}
					continue
				}
				precision, _ := strconv.ParseInt(parts[2], 10, 64)
				scale := int64(0)
				if parts[3] != "" {
					scale, _ = strconv.ParseInt(parts[3], 10, 64)
				}
				if !got.precision.Valid || got.precision.Int64 != precision || !got.scale.Valid || got.scale.Int64 != scale {
					return conflict()
				}
			} else {
				length, _ := strconv.ParseInt(parts[2], 10, 64)
				if got.length != length {
					return conflict()
				}
			}
		}
	}
	return nil
}

func oracleCheckPrimaryKey(ctx context.Context, tx *sql.Tx, table oracleSchemaTable) error {
	rows, err := tx.QueryContext(ctx, `SELECT cc.column_name FROM user_constraints c JOIN user_cons_columns cc ON cc.constraint_name = c.constraint_name AND cc.table_name = c.table_name WHERE c.table_name = :1 AND c.constraint_type = 'P' AND c.status = 'ENABLED' AND c.validated = 'VALIDATED' ORDER BY cc.position`, table.name)
	if err != nil {
		return oracleError("inspect qimai primary key", err)
	}
	defer rows.Close()
	var keys []string
	for rows.Next() {
		var key string
		if err := rows.Scan(&key); err != nil {
			return oracleError("read qimai primary key", err)
		}
		keys = append(keys, key)
	}
	if err := rows.Err(); err != nil {
		return oracleError("iterate qimai primary key", err)
	}
	if strings.Join(keys, ",") != strings.Join(table.keys, ",") {
		return fmt.Errorf("qimai oracle primary key conflict for %s; existing table was preserved", table.name)
	}
	return nil
}

func oracleCheckBusinessUnique(ctx context.Context, tx *sql.Tx, table oracleSchemaTable) error {
	if len(table.uniqueKeys) == 0 {
		return nil
	}
	rows, err := tx.QueryContext(ctx, `SELECT c.constraint_name, cc.column_name FROM user_constraints c JOIN user_cons_columns cc ON cc.constraint_name = c.constraint_name AND cc.table_name = c.table_name WHERE c.table_name = :1 AND c.constraint_type = 'U' AND c.status = 'ENABLED' AND c.validated = 'VALIDATED' ORDER BY c.constraint_name, cc.position`, table.name)
	if err != nil {
		return oracleError("inspect qimai business unique key", err)
	}
	defer rows.Close()
	constraints := make(map[string][]string)
	for rows.Next() {
		var name, column string
		if err := rows.Scan(&name, &column); err != nil {
			return oracleError("read qimai business unique key", err)
		}
		constraints[name] = append(constraints[name], column)
	}
	if err := rows.Err(); err != nil {
		return oracleError("iterate qimai business unique key", err)
	}
	for _, columns := range constraints {
		if strings.Join(columns, ",") == strings.Join(table.uniqueKeys, ",") {
			return nil
		}
	}
	return fmt.Errorf("qimai oracle business unique key conflict for %s; existing table was preserved", table.name)
}

func oracleWriteComments(ctx context.Context, tx *sql.Tx, table oracleSchemaTable) error {
	// Oracle COMMENT DDL cannot bind the literal. These labels come exclusively
	// from the static source mapping; quote defensively for future label edits.
	quote := func(value string) string { return "'" + strings.ReplaceAll(value, "'", "''") + "'" }
	if _, err := tx.ExecContext(ctx, "COMMENT ON TABLE "+table.name+" IS "+quote(table.comment)); err != nil {
		return oracleError("comment qimai table", err)
	}
	for _, col := range table.columns {
		if _, err := tx.ExecContext(ctx, "COMMENT ON COLUMN "+table.name+"."+col.name+" IS "+quote(col.comment)); err != nil {
			return oracleError("comment qimai column", err)
		}
	}
	return nil
}
