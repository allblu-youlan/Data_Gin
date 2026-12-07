package dataasset

import (
	"os"
	"regexp"
	"strings"
	"testing"
)

func TestOracleAssetMigrations(t *testing.T) {
	read := func(name string) string {
		t.Helper()
		data, err := os.ReadFile("../../scripts/oracle-assets/" + name + ".sql")
		if err != nil {
			t.Fatal(err)
		}
		return strings.ToLower(string(data))
	}
	versions := []string{read("v001"), read("v002")}
	seen := map[string]bool{}
	for step, sql := range versions {
		matches := regexp.MustCompile("(?s)create table (asset_[a-z_]+) [(](.*?)\x5cn[)]~").FindAllStringSubmatch(sql, -1)
		want := []int{17, 4}[step]
		if len(matches) != want {
			t.Fatalf("v%d: %d tables; want %d", step+1, len(matches), want)
		}
		for _, m := range matches {
			if seen[m[1]] {
				t.Fatal("duplicate table", m[1])
			}
			for _, fk := range regexp.MustCompile("references (asset_[a-z_]+)").FindAllStringSubmatch(m[2], -1) {
				if !seen[fk[1]] {
					t.Fatalf("%s references missing parent %s", m[1], fk[1])
				}
			}
			if !strings.Contains(m[2], "primary key") {
				t.Fatal("no primary key", m[1])
			}
			if !strings.Contains(read("verify"), "table_name='"+m[1]+"'") {
				t.Fatal("table omitted from verification", m[1])
			}
			seen[m[1]] = true
		}
	}
	if !strings.Contains(versions[1], "alter table asset_scope_roles add (record_policy_json") {
		t.Fatal("missing upgrade for existing role grants")
	}
	if !strings.Contains(read("install"), "@@v001.sql\n@@v002.sql\n@@v003.sql\n@@v004.sql\n@@verify.sql") {
		t.Fatal("incomplete migration entry point")
	}
}
