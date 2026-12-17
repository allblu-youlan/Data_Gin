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
	addIfMissing       bool
	inlineConstraint   string
}
type oracleSchemaTable struct {
	name, comment string
	columns       []oracleSchemaColumn
	keys          []string
	uniqueKeys    []string
	pushCheckName string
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
		created := false
		if len(columns) == 0 {
			_, createErr := tx.ExecContext(ctx, oracleCreateTable(table))
			if createErr != nil && !oracleHasCode(createErr, 955) {
				return oracleError("create qimai table "+table.name, createErr)
			}
			created = createErr == nil
			columns, err = oracleReadSchema(ctx, tx, table.name)
			if err != nil {
				return err
			}
		}
		if err := oracleEnsureTable(ctx, tx, table, columns); err != nil {
			return err
		}
		if s.deliveryEnabled && table.pushCheckName != "" {
			if err := ensureDeliveryIndex(ctx, tx, table.name); err != nil {
				return err
			}
		}
		if created {
			if err := oracleWriteComments(ctx, tx, table); err != nil {
				return err
			}
		}
	}
	if err := tx.Commit(); err != nil {
		return oracleError("finish qimai schema initialization", err)
	}
	return nil
}

func oracleHasCode(err error, code int) bool {
	var coded interface{ Code() int }
	return errors.As(err, &coded) && coded.Code() == code
}

// Validate the existing schema before adding local push metadata. Reinspect
// after DDL because another initializer can add a column between our reads.
func oracleEnsureTable(ctx context.Context, tx *sql.Tx, table oracleSchemaTable, columns map[string]oracleColumnMetadata) error {
	existing := table
	existing.columns = nil
	var missing []oracleSchemaColumn
	for _, col := range table.columns {
		if _, found := columns[col.name]; !found && col.addIfMissing {
			missing = append(missing, col)
		} else {
			existing.columns = append(existing.columns, col)
		}
	}
	if err := oracleCheckSchema(existing, columns); err != nil {
		return err
	}
	if err := oracleCheckPrimaryKey(ctx, tx, table); err != nil {
		return err
	}
	if err := oracleCheckBusinessUnique(ctx, tx, table); err != nil {
		return err
	}
	for _, col := range missing {
		_, err := tx.ExecContext(ctx, "ALTER TABLE "+table.name+" ADD ("+oracleColumnDDL(col)+")")
		if err != nil && !oracleHasCode(err, 1430) && !(col.inlineConstraint != "" && oracleHasCode(err, 2264)) {
			return oracleError("add qimai column "+table.name+"."+col.name, err)
		}
	}
	if len(missing) > 0 {
		actual, err := oracleReadSchema(ctx, tx, table.name)
		if err != nil {
			return err
		}
		if err := oracleCheckSchema(table, actual); err != nil {
			return err
		}
		for _, col := range missing {
			if err := oracleCommentColumn(ctx, tx, table.name, col); err != nil {
				return err
			}
		}
	}
	if table.pushCheckName != "" {
		return oracleEnsurePushCheck(ctx, tx, table)
	}
	return nil
}

const oraclePushCheckSQL = "CHECK (IS_PUSHED IN (0, 1, 2))"

func oraclePushCondition(ctx context.Context, tx *sql.Tx, table, name string) (string, error) {
	var status, validated, condition string
	err := tx.QueryRowContext(ctx, `SELECT status, validated, search_condition FROM user_constraints WHERE table_name = :1 AND constraint_name = :2 AND constraint_type = 'C'`, table, name).Scan(&status, &validated, &condition)
	if errors.Is(err, sql.ErrNoRows) {
		return "", nil
	}
	if err != nil {
		return "", oracleError("inspect qimai push flag constraint "+table, err)
	}
	if status != "ENABLED" || validated != "VALIDATED" {
		return "", fmt.Errorf("qimai oracle push flag constraint conflict for %s", table)
	}
	return strings.ToUpper(strings.Join(strings.Fields(strings.ReplaceAll(condition, `"`, "")), "")), nil
}

func oracleEnsurePushCheck(ctx context.Context, tx *sql.Tx, table oracleSchemaTable) error {
	legacyName := table.name + "_PUSH_CK"
	legacy, err := oraclePushCondition(ctx, tx, table.name, legacyName)
	if err != nil {
		return err
	}
	if legacy != "" && legacy != "IS_PUSHEDIN(0,1)" {
		return fmt.Errorf("qimai oracle push flag constraint conflict for %s", table.name)
	}
	condition, err := oraclePushCondition(ctx, tx, table.name, table.pushCheckName)
	if err != nil {
		return err
	}
	if condition == "" {
		_, err = tx.ExecContext(ctx, "ALTER TABLE "+table.name+" ADD CONSTRAINT "+table.pushCheckName+" "+oraclePushCheckSQL)
		if err != nil && !oracleHasCode(err, 2264) {
			return oracleError("add qimai push flag constraint "+table.name, err)
		}
		condition, err = oraclePushCondition(ctx, tx, table.name, table.pushCheckName)
		if err != nil {
			return err
		}
	}
	if condition != "IS_PUSHEDIN(0,1,2)" {
		return fmt.Errorf("qimai oracle push flag constraint conflict for %s", table.name)
	}
	// Oracle commits each DDL statement. Keep the legacy constraint in force
	// until the new constraint has been created and verified.
	if legacy != "" {
		for _, col := range table.columns {
			if col.name == "IS_PUSHED" {
				if err := oracleCommentColumn(ctx, tx, table.name, col); err != nil {
					return err
				}
			}
		}
		if _, err := tx.ExecContext(ctx, "ALTER TABLE "+table.name+" DROP CONSTRAINT "+legacyName); err != nil && !oracleHasCode(err, 2443) {
			return oracleError("remove legacy qimai push flag constraint "+table.name, err)
		}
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
		business := oracleSchemaTable{name: table.Target, comment: table.Source, pushCheckName: table.Target + "_PUSH_CK2", keys: []string{"ID"}, uniqueKeys: append([]string(nil), table.Keys...)}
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
			oracleSchemaColumn{name: "IS_PUSHED", ddl: "NUMBER(1,0)", defaultSQL: "0", notNull: true, inlineConstraint: "CONSTRAINT " + business.pushCheckName + " " + oraclePushCheckSQL, addIfMissing: true, comment: "推送状态（0待推送，1已处理，2切换前历史封存）"},
			oracleSchemaColumn{name: "PUSH_LOG_ID", ddl: "NUMBER(20,0)", addIfMissing: true, comment: "推送日志编号"},
		)
		stage.columns = append(stage.columns, hash)
		schemas = append(schemas, business, stage)
	}
	return schemas
}

func oracleCreateTable(table oracleSchemaTable) string {
	definitions := make([]string, 0, len(table.columns)+1)
	for _, col := range table.columns {
		definitions = append(definitions, oracleColumnDDL(col))
	}
	definitions = append(definitions, "PRIMARY KEY ("+strings.Join(table.keys, ", ")+")")
	if len(table.uniqueKeys) > 0 {
		definitions = append(definitions, "UNIQUE ("+strings.Join(table.uniqueKeys, ", ")+")")
	}
	return "CREATE TABLE " + table.name + " (" + strings.Join(definitions, ", ") + ")"
}

func oracleColumnDDL(col oracleSchemaColumn) string {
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
	if col.inlineConstraint != "" {
		definition += " " + col.inlineConstraint
	}
	return definition
}

type oracleColumnMetadata struct {
	name, kind, nullable string
	identity             string
	defaultSQL           sql.NullString
	length               int64
	precision, scale     sql.NullInt64
	position             int
}

func oracleReadSchema(ctx context.Context, tx *sql.Tx, name string) (map[string]oracleColumnMetadata, error) {
	rows, err := tx.QueryContext(ctx, `SELECT c.column_name, c.data_type, c.char_length, c.data_precision, c.data_scale, c.nullable, c.identity_column, c.data_default FROM user_tab_columns c JOIN user_tables t ON t.table_name = c.table_name WHERE c.table_name = :1 ORDER BY c.column_id`, name)
	if err != nil {
		return nil, oracleError("inspect qimai table "+name, err)
	}
	defer rows.Close()
	columns := make(map[string]oracleColumnMetadata)
	for rows.Next() {
		var col oracleColumnMetadata
		if err := rows.Scan(&col.name, &col.kind, &col.length, &col.precision, &col.scale, &col.nullable, &col.identity, &col.defaultSQL); err != nil {
			return nil, oracleError("read qimai column metadata", err)
		}
		col.position = len(columns)
		columns[col.name] = col
	}
	if err := rows.Err(); err != nil {
		return nil, oracleError("iterate qimai column metadata", err)
	}
	return columns, nil
}

var oracleDDLPattern = regexp.MustCompile(`^(NVARCHAR2|VARCHAR2|NUMBER)(?:\(([0-9]+)(?:,([0-9]+))?\))?$`)

func oracleCheckSchema(table oracleSchemaTable, actual map[string]oracleColumnMetadata) error {
	conflict := func() error {
		return fmt.Errorf("qimai oracle schema conflict for %s; existing table was preserved", table.name)
	}
	if len(actual) != len(table.columns) {
		return conflict()
	}
	for i, col := range table.columns {
		got := actual[col.name]
		// Older installations can acquire the two push columns separately.
		// The pre-existing column order remains part of the base schema.
		if !col.addIfMissing && got.position != i {
			return conflict()
		}
		if got.name != col.name || (col.notNull && got.nullable != "N") || (!col.notNull && got.nullable != "Y") {
			return conflict()
		}
		if col.identity != (got.identity == "YES") {
			return conflict()
		}
		gotDefault := strings.ToUpper(strings.TrimSpace(got.defaultSQL.String))
		if col.defaultSQL != "" && gotDefault != col.defaultSQL {
			return conflict()
		}
		if col.name == "PUSH_LOG_ID" && gotDefault != "" && gotDefault != "NULL" {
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
		if err := oracleCommentColumn(ctx, tx, table.name, col); err != nil {
			return err
		}
	}
	return nil
}

func oracleCommentColumn(ctx context.Context, tx *sql.Tx, table string, col oracleSchemaColumn) error {
	_, err := tx.ExecContext(ctx, "COMMENT ON COLUMN "+table+"."+col.name+" IS '"+strings.ReplaceAll(col.comment, "'", "''")+"'")
	if err != nil {
		return oracleError("comment qimai column", err)
	}
	return nil
}
