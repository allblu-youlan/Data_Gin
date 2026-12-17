package qimaisync

import (
	"context"
	"database/sql/driver"
	"fmt"
	"strconv"
	"strings"
	"testing"
)

func oracleSchemaFixture(name string) ([][]driver.Value, []string) {
	if name == "QIMAI_SYNC_RUN" {
		return [][]driver.Value{
			{"RUN_ID", "NVARCHAR2", int64(36), nil, nil, "N", "NO", nil},
			{"STATUS", "NVARCHAR2", int64(16), nil, nil, "N", "NO", nil},
			{"STARTED_AT", "TIMESTAMP(9)", int64(0), nil, nil, "N", "NO", nil},
			{"FINISHED_AT", "TIMESTAMP(9)", int64(0), nil, nil, "Y", "NO", nil},
			{"PUBLISHED_AT", "TIMESTAMP(9)", int64(0), nil, nil, "Y", "NO", nil},
			{"SALES_COUNT", "NUMBER", int64(0), int64(20), int64(0), "Y", "NO", nil},
			{"REFUND_COUNT", "NUMBER", int64(0), int64(20), int64(0), "Y", "NO", nil},
			{"ERROR_SUMMARY", "NVARCHAR2", int64(500), nil, nil, "Y", "NO", nil},
		}, []string{"RUN_ID"}
	}
	for _, table := range Tables() {
		if name != table.Target && name != table.Stage {
			continue
		}
		var columns [][]driver.Value
		keys := append([]string(nil), table.Keys...)
		if name == table.Stage {
			columns = append(columns, []driver.Value{"RUN_ID", "NVARCHAR2", int64(36), nil, nil, "N", "NO", nil})
			keys = append([]string{"RUN_ID"}, keys...)
		} else {
			columns = append(columns, []driver.Value{"ID", "NUMBER", int64(0), nil, nil, "N", "YES", nil})
			keys = []string{"ID"}
		}
		for _, col := range table.Columns {
			kind, length := col.DataType, int64(0)
			if kind == "NVARCHAR2" {
				length, _ = strconv.ParseInt(strings.TrimSuffix(strings.TrimPrefix(col.DDLType, "NVARCHAR2("), ")"), 10, 64)
			}
			if kind == "TIMESTAMP" {
				kind = "TIMESTAMP(9)"
			}
			nullable := "Y"
			for _, key := range table.Keys {
				if key == col.Target {
					nullable = "N"
				}
			}
			columns = append(columns, []driver.Value{col.Target, kind, length, nil, nil, nullable, "NO", nil})
		}
		columns = append(columns, []driver.Value{"ROW_HASH", "VARCHAR2", int64(64), nil, nil, "N", "NO", nil})
		if name == table.Target {
			columns = append(columns, []driver.Value{"CREATED_AT", "TIMESTAMP(9)", int64(0), nil, nil, "N", "NO", "SYSTIMESTAMP"}, []driver.Value{"UPDATED_AT", "TIMESTAMP(9)", int64(0), nil, nil, "N", "NO", "SYSTIMESTAMP"}, []driver.Value{"SYNC_RUN_ID", "NVARCHAR2", int64(36), nil, nil, "N", "NO", nil})
			columns = append(columns, []driver.Value{"IS_PUSHED", "NUMBER", int64(0), int64(1), int64(0), "N", "NO", "0"}, []driver.Value{"PUSH_LOG_ID", "NUMBER", int64(0), int64(20), int64(0), "Y", "NO", nil})
		}
		return columns, keys
	}
	return nil, nil
}

func oracleUniqueFixture(name string) [][]driver.Value {
	for _, table := range Tables() {
		if name == table.Target {
			return [][]driver.Value{{"BUSINESS_UK", table.Keys[0]}, {"BUSINESS_UK", table.Keys[1]}}
		}
	}
	return nil
}

func TestOracleInitializeRejectsMissingIdentityOrBusinessUnique(t *testing.T) {
	for _, missing := range []string{"identity", "unique", "creation default"} {
		t.Run(missing, func(t *testing.T) {
			state := &oracleTestDB{}
			state.query = func(query string, args []driver.NamedValue) ([][]driver.Value, error) {
				name := args[0].Value.(string)
				columns, keys := oracleSchemaFixture(name)
				if strings.Contains(query, "user_tab_columns") {
					if missing == "identity" && name == "QIMAI_01_SALES_ORDER" {
						columns[0][6] = "NO"
					}
					if missing == "creation default" && name == "QIMAI_01_SALES_ORDER" {
						columns[len(columns)-5][7] = nil
					}
					return columns, nil
				}
				if strings.Contains(query, "constraint_type = 'U'") {
					if missing == "unique" {
						return nil, nil
					}
					return oracleUniqueFixture(name), nil
				}
				var values [][]driver.Value
				for _, key := range keys {
					values = append(values, []driver.Value{key})
				}
				return values, nil
			}
			if err := newOracleTestStore(t, state).Initialize(context.Background()); err == nil {
				t.Fatal("accepted schema without required " + missing)
			}
			for _, event := range state.events {
				if strings.HasPrefix(event, "CREATE ") || strings.HasPrefix(event, "DROP ") || strings.HasPrefix(event, "ALTER ") {
					t.Fatalf("modified incompatible schema: %s", event)
				}
			}
		})
	}
}

func TestOracleInitializeCreatesFiveTablesAndReusesThem(t *testing.T) {
	exists := map[string]bool{}
	creates := 0
	state := &oracleTestDB{}
	state.query = func(query string, args []driver.NamedValue) ([][]driver.Value, error) {
		name := args[0].Value.(string)
		columns, keys := oracleSchemaFixture(name)
		if strings.Contains(query, "user_tab_columns") {
			if !exists[name] {
				return nil, nil
			}
			return columns, nil
		}
		if strings.Contains(query, "user_constraints") {
			if strings.Contains(query, "search_condition") {
				if strings.HasSuffix(args[1].Value.(string), "_PUSH_CK") {
					return nil, nil
				}
				return [][]driver.Value{{"ENABLED", "VALIDATED", "IS_PUSHED IN (0, 1, 2)"}}, nil
			}
			if strings.Contains(query, "constraint_type = 'U'") {
				return oracleUniqueFixture(name), nil
			}
			var values [][]driver.Value
			for _, key := range keys {
				values = append(values, []driver.Value{key})
			}
			return values, nil
		}
		return nil, fmt.Errorf("unexpected query: %s", query)
	}
	state.exec = func(query string, _ []driver.NamedValue) error {
		if strings.HasPrefix(query, "CREATE TABLE ") {
			name := strings.Fields(query)[2]
			if exists[name] {
				t.Fatalf("table recreated: %s", name)
			}
			if strings.Contains(name, "_STAGE") {
				if strings.Contains(query, "IDENTITY") || strings.Contains(query, "CREATED_AT") || strings.Contains(query, "IS_PUSHED") || strings.Contains(query, "PUSH_LOG_ID") {
					t.Fatalf("stage has business audit fields: %s", query)
				}
			} else if name != "QIMAI_SYNC_RUN" {
				for _, fragment := range []string{"ID NUMBER GENERATED ALWAYS AS IDENTITY", "PRIMARY KEY (ID)", "UNIQUE (STORE_ID,", "CREATED_AT TIMESTAMP(9) DEFAULT SYSTIMESTAMP NOT NULL", "UPDATED_AT TIMESTAMP(9) DEFAULT SYSTIMESTAMP NOT NULL", "SYNC_RUN_ID NVARCHAR2(36) NOT NULL", "IS_PUSHED NUMBER(1,0) DEFAULT 0 NOT NULL", "PUSH_LOG_ID NUMBER(20,0)", "CHECK (IS_PUSHED IN (0, 1, 2))"} {
					if !strings.Contains(query, fragment) {
						t.Fatalf("business DDL omitted %s: %s", fragment, query)
					}
				}
			}
			exists[name] = true
			creates++
		}
		if strings.HasPrefix(query, "DROP ") || strings.HasPrefix(query, "ALTER ") {
			t.Fatalf("existing schema changed: %s", query)
		}
		return nil
	}
	store := newOracleTestStore(t, state)
	for range 2 {
		if err := store.Initialize(context.Background()); err != nil {
			t.Fatal(err)
		}
	}
	if creates != 5 {
		t.Fatalf("created %d tables, wanted 5", creates)
	}
}

type oracleTestCode int

func (e oracleTestCode) Error() string { return fmt.Sprintf("test ORA-%05d", int(e)) }
func (e oracleTestCode) Code() int     { return int(e) }

func TestOracleInitializeUpgradesExistingPushColumns(t *testing.T) {
	for _, setup := range []string{"legacy", "flag only", "log only", "constraint missing", "concurrent"} {
		t.Run(setup, func(t *testing.T) {
			name := Tables()[0].Target
			flag := setup == "flag only" || setup == "constraint missing"
			logID := setup == "log only" || setup == "constraint missing"
			checked := setup == "flag only"
			state := &oracleTestDB{}
			state.query = func(query string, args []driver.NamedValue) ([][]driver.Value, error) {
				table := args[0].Value.(string)
				columns, keys := oracleSchemaFixture(table)
				switch {
				case strings.Contains(query, "user_tab_columns"):
					if table != name {
						return columns, nil
					}
					// A preexisting PUSH_LOG_ID can precede the new flag physically.
					present := append([][]driver.Value(nil), columns[:len(columns)-2]...)
					if logID {
						present = append(present, columns[len(columns)-1])
					}
					if flag {
						present = append(present, columns[len(columns)-2])
					}
					return present, nil
				case strings.Contains(query, "search_condition"):
					if strings.HasSuffix(args[1].Value.(string), "_PUSH_CK") {
						return nil, nil
					}
					if table == name && !checked {
						return nil, nil
					}
					return [][]driver.Value{{"ENABLED", "VALIDATED", `"IS_PUSHED" IN (0, 1, 2)`}}, nil
				case strings.Contains(query, "constraint_type = 'U'"):
					return oracleUniqueFixture(table), nil
				default:
					var rows [][]driver.Value
					for _, key := range keys {
						rows = append(rows, []driver.Value{key})
					}
					return rows, nil
				}
			}
			add := "ALTER TABLE " + name + " ADD "
			state.exec = func(query string, _ []driver.NamedValue) error {
				switch {
				case strings.HasPrefix(query, add+"(IS_PUSHED NUMBER(1,0) DEFAULT 0 NOT NULL CONSTRAINT ") && strings.Contains(query, "CHECK (IS_PUSHED IN (0, 1, 2))") && !flag:
					flag, checked = true, true
					if setup == "concurrent" {
						return oracleTestCode(1430)
					}
				case query == add+"(PUSH_LOG_ID NUMBER(20,0))" && !logID:
					logID = true
				case query == add+"CONSTRAINT "+name+"_PUSH_CK2 CHECK (IS_PUSHED IN (0, 1, 2))" && !checked:
					checked = true
				case strings.HasPrefix(query, "COMMENT ON COLUMN "+name+"."):
				default:
					t.Fatalf("unexpected migration statement: %s", query)
				}
				return nil
			}
			store := newOracleTestStore(t, state)
			if err := store.Initialize(t.Context()); err != nil || !flag || !logID || !checked {
				t.Fatalf("migration did not finish: flag=%v log=%v check=%v err=%v", flag, logID, checked, err)
			}
			state.exec = func(query string, _ []driver.NamedValue) error {
				t.Fatalf("repeated migration statement: %s", query)
				return nil
			}
			if err := store.Initialize(t.Context()); err != nil {
				t.Fatal(err)
			}
		})
	}
}

func TestOracleCleanupOnlyDeletesCompletedInternalData(t *testing.T) {
	state := &oracleTestDB{exec: func(query string, args []driver.NamedValue) error {
		if strings.HasPrefix(query, "DELETE FROM QIMAI_SYNC_RUN") {
			if !strings.Contains(query, "WHERE RUN_ID <> :1 AND ((") || len(args) != 1 || args[0].Value != deliveryMarkerID {
				t.Fatalf("delivery marker exposed to history cleanup: %s", query)
			}
		}
		return nil
	}}
	if err := newOracleTestStore(t, state).Cleanup(context.Background()); err != nil {
		t.Fatal(err)
	}
	deletes := 0
	for _, event := range state.events {
		if strings.HasPrefix(event, "DELETE FROM ") {
			deletes++
			name := strings.Fields(event)[2]
			if name != "QIMAI_SYNC_RUN" && name != "QIMAI_SALES_STAGE" && name != "QIMAI_REFUND_STAGE" {
				t.Fatalf("deleted business data: %s", event)
			}
			if !strings.Contains(event, "'SUCCESS', 'FAILED'") {
				t.Fatalf("missing completed run filter: %s", event)
			}
			if name == "QIMAI_SYNC_RUN" {
				if !strings.Contains(event, "INTERVAL '7' DAY") {
					t.Fatalf("run history retention changed: %s", event)
				}
			} else {
				if strings.Contains(event, "FINISHED_AT") || strings.Contains(event, "INTERVAL '7' DAY") {
					t.Fatalf("completed stage rows were retained: %s", event)
				}
				if !strings.Contains(event, "STATUS = 'RUNNING'") || !strings.Contains(event, "STARTED_AT < SYSTIMESTAMP - INTERVAL '1' DAY") {
					t.Fatalf("abandoned running stage did not expire: %s", event)
				}
			}
		}
	}
	if deletes != 3 || state.events[len(state.events)-1] != "commit" {
		t.Fatalf("cleanup: %v", state.events)
	}
}

func TestOraclePublishResolvesLostCommitResponseFromSuccessMarker(t *testing.T) {
	state := &oracleTestDB{commitErr: fmt.Errorf("lost commit response")}
	state.query = func(query string, args []driver.NamedValue) ([][]driver.Value, error) {
		if strings.Contains(query, "SELECT STATUS") && !strings.Contains(query, "FOR UPDATE") {
			return [][]driver.Value{{"SUCCESS"}}, nil
		}
		return oraclePublishFixture(query, args)
	}
	tables := Tables()
	if err := newOracleTestStore(t, state).Publish(context.Background(), "uncertain", map[string]int64{tables[0].Target: 2, tables[1].Target: 2}); err != nil {
		t.Fatal(err)
	}
	merges := 0
	for _, event := range state.events {
		if strings.HasPrefix(event, "MERGE INTO ") {
			merges++
		}
	}
	if merges != 2 {
		t.Fatalf("replayed publish: %v", state.events)
	}
}

func TestOracleUpgradeKeepsLegacyCheckUntilNewCheckValidated(t *testing.T) {
	table := oracleSchemas()[1]
	legacy, modern := true, false
	state := &oracleTestDB{}
	state.query = func(_ string, args []driver.NamedValue) ([][]driver.Value, error) {
		name := args[1].Value.(string)
		switch {
		case name == table.name+"_PUSH_CK" && legacy:
			return [][]driver.Value{{"ENABLED", "VALIDATED", "IS_PUSHED IN (0, 1)"}}, nil
		case name == table.pushCheckName && modern:
			return [][]driver.Value{{"ENABLED", "VALIDATED", "IS_PUSHED IN (0, 1, 2)"}}, nil
		}
		return nil, nil
	}
	state.exec = func(query string, _ []driver.NamedValue) error {
		switch {
		case strings.Contains(query, "ADD CONSTRAINT") && legacy && !modern:
			modern = true
		case strings.Contains(query, "DROP CONSTRAINT") && modern && legacy:
			legacy = false
		case strings.HasPrefix(query, "COMMENT ON COLUMN"):
		default:
			t.Fatalf("unexpected migration step %s", query)
		}
		return nil
	}
	store := newOracleTestStore(t, state)
	for range 2 {
		tx, err := store.begin(t.Context())
		if err != nil {
			t.Fatal(err)
		}
		if err = oracleEnsurePushCheck(t.Context(), tx, table); err != nil {
			t.Fatal(err)
		}
		if err = tx.Commit(); err != nil {
			t.Fatal(err)
		}
	}
	if legacy || !modern {
		t.Fatal("failed to migrate both push statuses")
	}
}
