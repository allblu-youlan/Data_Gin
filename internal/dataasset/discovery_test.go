package dataasset

import (
	"context"
	"errors"
	"fmt"
	"strings"
	"testing"
)

// Exercise the full dictionary projections and reconciliation with independently
// supplied source keys. All queries must qualify the selected OWNER and DB link.
func TestDiscoveryReconcilesOwnersWideTableAndNullComments(t *testing.T) {
	ctx := context.Background()
	for ownerIndex, owner := range []string{"Retail", "Wholesale"} {
		t.Run(owner, func(t *testing.T) {
			const table = "Order Details"
			header := dictionaryRow{"table_name": table, "object_id": fmt.Sprint(100 + ownerIndex)}
			expected := map[string]string{}
			base := []dictionaryRow{}
			keys := []dictionaryRow{}
			for i := 1; i <= 327; i++ {
				name := fmt.Sprintf("F %03d", i)
				id := fmt.Sprint(i)
				base = append(base, dictionaryRow{"column_name": name, "internal_column_id": id, "nullable": "Y", "hidden_column": "NO", "user_generated": "YES", "virtual_column": "NO", "data_type": "NUMBER", "data_scale": "-2"})
				keys = append(keys, dictionaryRow{"column_name": name, "internal_column_id": id})
				expected[name] = id
			}
			base[326]["source_comment"] = "末页原注释\n说明"
			read := func(ctx context.Context, q string, args ...any) ([]dictionaryRow, error) {
				if !strings.Contains(q, "@REPORT.ASIA") || strings.Contains(q, "#") || len(args) == 0 || args[0] != owner {
					t.Fatalf("错误的范围 %s %v", q, args)
				}
				if strings.Contains(q, "FROM all_tables@") {
					return []dictionaryRow{header}, nil
				}
				if len(args) < 2 || args[1] != table {
					t.Fatalf("缺少表身份 %v", args)
				}
				switch {
				case strings.Contains(q, "cc.comments AS source_comment"):
					return base, nil
				case strings.Contains(q, "SELECT column_name,internal_column_id"):
					return keys, nil
				case strings.Contains(q, "column_name,data_default"):
					return nil, errors.New("remote LONG unavailable")
				default:
					return []dictionaryRow{}, nil
				}
			}
			s := sourceDirectory{read, owner, "@REPORT.ASIA", ""}
			list, e := s.tables(ctx)
			if e != nil || len(list) != 1 {
				t.Fatal(list, e)
			}
			meta, cols, e := s.scanTable(ctx, list[0])
			if e != nil || len(cols) != 327 {
				t.Fatal(len(cols), e)
			}
			if cols[0]["source_comment"] != "" || cols[326]["source_comment"] != "末页原注释\n说明" || cols[0]["data_scale"] != "-2" || cols[0]["expression_read_state"] != "UNAVAILABLE" || len(meta.Warnings) != 1 {
				t.Fatal("列属性或缺失原因丢失")
			}
			if e = s.verify(ctx, map[string]string{table: header["object_id"]}, map[string]map[string]string{table: expected}); e != nil {
				t.Fatal(e)
			}
			keys[326]["internal_column_id"] = "777"
			if e = s.verify(ctx, map[string]string{table: header["object_id"]}, map[string]map[string]string{table: expected}); !errors.Is(e, errCatalogChanged) {
				t.Fatal("同名列重建未阻断发布", e)
			}
			keys = keys[:326]
			if e = s.verify(ctx, map[string]string{table: header["object_id"]}, map[string]map[string]string{table: expected}); !errors.Is(e, errCatalogChanged) {
				t.Fatal("漏采末列未阻断发布", e)
			}
		})
	}
}

func TestDiscoveryInterruptNeverAcceptsPartialKeyset(t *testing.T) {
	stop := errors.New("source disconnected")
	s := sourceDirectory{owner: "SHOP", read: func(_ context.Context, q string, _ ...any) ([]dictionaryRow, error) {
		if strings.Contains(q, "all_tables") {
			return []dictionaryRow{{"table_name": "Orders", "object_id": "11"}}, nil
		}
		return nil, stop
	}}
	if e := s.verify(context.Background(), map[string]string{"Orders": "11"}, map[string]map[string]string{}); !errors.Is(e, stop) {
		t.Fatal(e)
	}
	for _, p := range []string{"x--", "invalid link", "a@b", "a..b"} {
		if _, e := dictionarySuffix(p); e == nil {
			t.Fatal(p)
		}
	}
}

func TestPullEmptyScopeRequiresReview(t *testing.T) {
	for _, tc := range []struct {
		name            string
		job             pullJob
		found, previous int
		ok              bool
	}{
		{"first_scan", pullJob{}, 0, 0, true}, {"unexpected_empty", pullJob{}, 0, 4, false},
		{"admin_reviewed", pullJob{confirm: 1}, 0, 4, true}, {"no_longer_empty", pullJob{confirm: 1}, 3, 4, false},
		{"single_table_lost", pullJob{tableID: "9"}, 0, 1, false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			if e := tc.job.checkTableCount(tc.found, tc.previous); (e == nil) != tc.ok {
				t.Fatal(e)
			}
		})
	}
}

func TestCatalogDifferenceIdentifiesDiscrepancies(t *testing.T) {
	e := compareCatalogKeys("Orders", map[string]string{"x": "1", "From": "2", "Work": "3"}, map[string]string{"x": "4", "From": "2", "To": "5"})
	var diff *catalogDifference
	if !errors.As(e, &diff) || !errors.Is(e, errCatalogChanged) || diff.TableName != "Orders" || fmt.Sprint(diff.Added) != "[To]" || fmt.Sprint(diff.Missing) != "[Work]" || fmt.Sprint(diff.Replaced) != "[x]" {
		t.Fatal(diff)
	}
}
