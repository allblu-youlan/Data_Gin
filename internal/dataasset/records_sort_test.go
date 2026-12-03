package dataasset

import (
	"context"
	"encoding/json"
	"errors"
	"slices"
	"testing"
)

func TestMemberSortPagingAndCapabilities(t *testing.T) {
	s, src, grants := retailEnvironment(t)
	ctx := context.Background()
	retailExec(t, src, "CREATE TABLE all_constraints(owner,constraint_name,table_name,constraint_type,status,validated)")
	retailExec(t, src, "CREATE TABLE all_cons_columns(owner,constraint_name,table_name,column_name)")
	retailExec(t, src, "ALTER TABLE all_tab_cols ADD nullable")
	retailExec(t, src, "INSERT INTO orders VALUES('A','O103',NULL),('B','O104',NULL),('A','O105','X')")
	order := []recSort{{"13", "DESC"}, {"11", "DESC"}}
	m := recMember{TableID: "1", Name: "订单", Enabled: true, Keys: []string{"11", "12"}, Display: []string{"11", "12", "13"}, Sort: order, Version: 1}
	if _, e := recSaveMember(ctx, s, "1", "1", m); e != nil {
		t.Fatal(e)
	}
	load := func() recTable {
		t.Helper()
		tab, e := recLoad(ctx, s, "1", "1", true)
		if e != nil {
			t.Fatal(e)
		}
		return tab
	}
	page := func(q recQuery) (recPage, error) { return recQueryRows(ctx, s, load(), nil, q, "", "list") }
	verify := func(sort []recSort, want []string) {
		t.Helper()
		q := recQuery{Limit: 1, Sort: sort}
		got := []string{}
		for {
			p, e := page(q)
			if e != nil {
				t.Fatal(e)
			}
			for _, r := range p.Items {
				got = append(got, *r.Values["12"])
			}
			if p.Next == "" {
				break
			}
			if len(got) > len(want) {
				t.Fatal("分页游标重复", got)
			}
			q.Cursor = p.Next
		}
		if !slices.Equal(got, want) {
			t.Fatalf("sort %v: %v != %v", sort, got, want)
		}
	}
	verify(nil, []string{"O105", "O200", "O100", "O101", "O102", "O104", "O103"})
	verify([]recSort{{"13", "ASC"}}, []string{"O100", "O101", "O102", "O200", "O105", "O103", "O104"})
	first, e := page(recQuery{Limit: 1})
	if e != nil {
		t.Fatal(e)
	}
	if _, e = page(recQuery{Limit: 1, Sort: []recSort{{"12", "ASC"}}, Cursor: first.Next}); !errors.Is(e, recStale) {
		t.Fatal("cursor accepted on another sort", e)
	}
	m.Version = 2
	m.Sort = nil // Old clients omit sort. Preserve the configured order.
	if _, e = recSaveMember(ctx, s, "1", "1", m); e != nil {
		t.Fatal(e)
	}
	if got := load().Sort; !slices.Equal(got, order) {
		t.Fatal("lost sort", got)
	}
	if _, e = page(recQuery{Limit: 1, Cursor: first.Next}); !errors.Is(e, recStale) {
		t.Fatal("cursor survived member reconfiguration", e)
	}
	capability := func(want bool) {
		t.Helper()
		ms, e := recMemberList(ctx, s, "1")
		if e != nil || len(ms) == 0 || ms[0].CanBrowse != want {
			t.Fatalf("canBrowse %v, error %v", ms, e)
		}
	}
	capability(false)
	s.RecordsRead = true
	capability(true)
	// Role A sees the key, role B sees the sort column. They cannot combine their grants.
	p := grants["1"]
	p.Columns = []string{"11", "12"}
	p.Filters = []recFilter{{"11", "A"}}
	grants["1"] = p
	raw, _ := json.Marshal(map[string]any{"members": grants})
	retailExec(t, s.DB, "UPDATE asset_scope_roles SET record_policy_json=:1 WHERE role_id='10'", string(raw))
	retailExec(t, s.DB, `INSERT INTO asset_scope_roles VALUES('1','11','{"members":{"1":{"columns":["13"],"filters":[{"columnId":"11","value":"B"}]}}}')`)
	s.Roles = append(s.Roles, "11")
	capability(false)
	if _, e = page(recQuery{}); !errors.Is(e, recDenied) {
		t.Fatal("cross-role sort", e)
	}
	// Only B now has both key and sort grants. The default ordering may only return B's rows.
	retailExec(t, s.DB, `UPDATE asset_scope_roles SET record_policy_json='{"members":{"1":{"columns":["11","12","13"],"filters":[{"columnId":"11","value":"B"}]}}}' WHERE role_id='11'`)
	capability(true)
	verify(nil, []string{"O200", "O104"})
}

func TestSystemListRespectsEnabledStateAndVisibility(t *testing.T) {
	s, _, _ := retailEnvironment(t)
	ctx := context.Background()
	retailExec(t, s.DB, "UPDATE asset_systems SET enabled=0")
	count := func(want int) {
		t.Helper()
		v, e := recReadSystems(ctx, s)
		if e != nil {
			t.Fatal(e)
		}
		if got := len(v.(map[string]any)["items"].([]recSystem)); got != want {
			t.Fatalf("systems %d want %d", got, want)
		}
	}
	count(0)
	s.Admin = true
	count(1)
	s.Roles = nil
	count(0)
}

func TestRejectInvalidSort(t *testing.T) {
	tab := sampleRecTable()
	for _, items := range [][]recSort{{{"3", "ASC"}, {"3", "DESC"}}, {{"3", "desc nulls first"}}, {{"5", "ASC"}}} {
		if _, e := recOrder(tab, items); e == nil {
			t.Fatal(items)
		}
	}
	col := tab.cols["3"]
	col.Type = "CLOB"
	tab.cols["3"] = col
	if _, e := recOrder(tab, []recSort{{"3", "ASC"}}); e == nil {
		t.Fatal("CLOB sort")
	}
}
