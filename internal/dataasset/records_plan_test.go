package dataasset

import (
	"slices"
	"strings"
	"testing"
)

func sampleRecTable() recTable {
	return recTable{recMember: recMember{ID: "7", Keys: []string{"1", "2"}, Display: []string{"1", "2", "3", "4"}, Version: 1}, owner: "S", table: "Orders", objectID: "44", path: "DIRECT", system: "8", cols: map[string]recColumn{
		"1": {ID: "1", Name: "ORG", Type: "VARCHAR2"}, "2": {ID: "2", Name: "CUSTOMER_ID", Type: "VARCHAR2"},
		"3": {ID: "3", Name: "Amount", Type: "NUMBER"}, "4": {ID: "4", Name: "REGION", Type: "VARCHAR2"}},
		policies: []recPolicy{{Columns: []string{"1", "2", "3"}, Filters: []recFilter{{"1", "orgA"}}}, {Columns: []string{"1", "2", "4"}, Relations: []string{"9"}, Filters: []recFilter{{"1", "orgB"}}}}}
}
func TestRecPlanPerRoleProjectionAndCompositeCursor(t *testing.T) {
	tab := sampleRecTable()
	order, e := recOrder(tab, nil)
	if e != nil {
		t.Fatal(e)
	}
	org, id := "orgB", "01"
	p, e := buildRecPlan(tab, nil, "", order, []*string{&org, &id}, 21)
	if e != nil {
		t.Fatal(e)
	}
	for _, frag := range []string{`"ORG" > :`, `"CUSTOMER_ID" > :`, `ORDER BY src."ORG" ASC NULLS LAST,src."CUSTOMER_ID" ASC NULLS LAST`, `"ORG" = :v1)) THEN TO_CHAR("Amount"`, `"ORG" = :v2)) THEN "REGION"`} {
		if !strings.Contains(p.statement, frag) {
			t.Errorf("missing %v in %v", frag, p.statement)
		}
	}
	if strings.Contains(p.statement, "orgA") || strings.Contains(p.statement, "orgB") {
		t.Fatal("inlined values")
	}
	p, e = buildRecPlan(tab, []recFilter{{"3", "10"}}, "9", order, nil, 2)
	if e != recDenied {
		t.Fatalf("combined grants: %v %v", p, e)
	}
	tab.policies = nil
	if _, e = buildRecPlan(tab, nil, "", order, nil, 2); e != recDenied {
		t.Fatal("revocation ignored")
	}
}
func TestRecRefsBoundToActorMemberAndVersion(t *testing.T) {
	t.Setenv("DATA_ASSET_ROW_KEY", strings.Repeat("x", 32))
	tab := sampleRecTable()
	want := tab.token("11", "row", "", []string{"orgA", "01"})
	encoded, e := recSeal(want)
	if e != nil {
		t.Fatal(e)
	}
	got, e := recOpen(encoded, want)
	if e != nil || !slices.Equal(got.Keys, want.Keys) {
		t.Fatal(got, e)
	}
	for _, bad := range []recToken{tab.token("12", "row", "", nil), tab.token("11", "cursor", "", nil), {Actor: "11", Member: "9"}} {
		if _, e := recOpen(encoded, bad); e == nil {
			t.Fatal("foreign reference accepted")
		}
	}
	tab.Version++
	if _, e = recOpen(encoded, tab.token("11", "row", "", nil)); e == nil {
		t.Fatal("stale ref")
	}
}
func TestRecMappingAndLinks(t *testing.T) {
	tab := sampleRecTable()
	r := recRelation{ID: "9", From: "7", To: "7", Name: "父记录", Reverse: "下级", Status: "ACTIVE", Pairs: []recPair{{"1", "1"}, {"4", "2"}}}
	if e := recValidateMapping(r, tab, tab); e != nil {
		t.Fatal(e)
	}
	str := "orgB"
	row := recRow{Values: map[string]*string{"1": &str, "2": &str, "4": &str}, grants: tab.policies[1:]}
	links := recRowLinks(row, "7", []recRelation{r})
	if len(links) != 2 || links[0].Column != "4" || links[1].Column != "2" {
		t.Fatal(links)
	}
	row.Values["4"] = nil
	if l := recRowLinks(row, "7", []recRelation{r}); len(l) != 1 || l[0].Direction != "reverse" {
		t.Fatal(l)
	}
	r.Pairs = r.Pairs[1:]
	if recValidateMapping(r, tab, tab) == nil {
		t.Fatal("partial composite key")
	}
}
