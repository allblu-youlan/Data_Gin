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
						columns[len(columns)-3][7] = nil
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
				if strings.Contains(query, "IDENTITY") || strings.Contains(query, "CREATED_AT") {
					t.Fatalf("stage has business audit fields: %s", query)
				}
			} else if name != "QIMAI_SYNC_RUN" {
				for _, fragment := range []string{"ID NUMBER GENERATED ALWAYS AS IDENTITY", "PRIMARY KEY (ID)", "UNIQUE (STORE_ID,", "CREATED_AT TIMESTAMP(9) DEFAULT SYSTIMESTAMP NOT NULL", "UPDATED_AT TIMESTAMP(9) DEFAULT SYSTIMESTAMP NOT NULL", "SYNC_RUN_ID NVARCHAR2(36) NOT NULL"} {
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

func TestOracleCleanupOnlyDeletesCompletedInternalData(t *testing.T) {
	state := &oracleTestDB{}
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
