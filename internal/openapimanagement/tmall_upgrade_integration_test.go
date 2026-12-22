//go:build integration

package openapimanagement_test

import (
	"encoding/json"
	"testing"

	"gin-biz-web-api/internal/apidoc"
	"gin-biz-web-api/internal/openapi"
	management "gin-biz-web-api/internal/openapimanagement"
)

func TestTmallSourceUpgradePreservesDraftsGrantsAndVersionDocuments(t *testing.T) {
	_, db := testService(t)
	doc, err := apidoc.Build(map[string]bool{"POST /api/open/tmall/orders/realtime/query": true})
	if err != nil {
		t.Fatal(err)
	}
	public := doc.Groups[0].Children[0].Operations[0]
	// The previous source had warehouse timestamps and a numeric product ID.
	old := public
	old.ResponseFields = []apidoc.Field{{Name: "code", Type: "integer"}, {Name: "msg", Type: "string"}, {Name: "data", Type: "object", Children: []apidoc.Field{{Name: "items", Type: "object[]", Children: []apidoc.Field{{Name: "NUM_IID", Type: "number", Required: true}, {Name: "CREATED_DWD", Type: "string", Required: true}}}}}}
	old.ResponseExample = json.RawMessage(`{"code":0,"msg":"ok","data":{"items":[{"NUM_IID":123,"CREATED_DWD":"2026-12-01 12:00:00"}]}}`)
	previous := management.NewService(db, map[string]apidoc.Operation{old.ID: old})
	if _, err := previous.ImportExisting(t.Context(), 1); err != nil {
		t.Fatal(err)
	}
	items, _ := previous.List(t.Context())
	native := items[0]
	draft := native.Draft
	draft.Title = "未发布的名称"
	native, err = previous.Save(t.Context(), 1, native.ID, native.LockVersion, draft)
	if err != nil {
		t.Fatal(err)
	}
	config := openapi.DefaultConfig(old)
	config.Title = "合作方订单"
	config.ResponseFields[0].Children[0].Name = "productCode"
	custom, err := previous.Create(t.Context(), 1, "sf-upgrade-test", config)
	if err != nil {
		t.Fatal(err)
	}
	custom, err = previous.Publish(t.Context(), 1, custom.ID, custom.LockVersion)
	if err != nil {
		t.Fatal(err)
	}
	if _, err = previous.ReplaceGrants(t.Context(), 1, custom.ID, []uint{90001}, nil); err != nil {
		t.Fatal(err)
	}
	oldDoc, _, _ := previous.Document(t.Context(), custom.Code, 1, "openapi")
	current := management.NewService(db, map[string]apidoc.Operation{public.ID: apidoc.ConfigurableSource(public)})
	if count, err := current.UpgradeTmallOrders(t.Context()); err != nil || count != 2 {
		t.Fatalf("upgrade=%d %v", count, err)
	}
	native, err = current.Get(t.Context(), native.ID)
	if err != nil {
		t.Fatal(err)
	}
	if native.Draft.Title != "未发布的名称" || native.Title == native.Draft.Title || len(native.Draft.ResponseFields[0].Children) != 36 {
		t.Fatalf("native draft/live mixed: %+v", native)
	}
	v, err := current.Resolve(t.Context(), custom.Code, 90001)
	if err != nil {
		t.Fatal(err)
	}
	if v.Contract.Config.ResponseFields[0].Children[0].Name != "productCode" || v.Contract.Config.ResponseFields[0].Children[0].Type != "string" {
		t.Fatal("custom alias or source type was lost")
	}
	unchanged, _, _ := current.Document(t.Context(), custom.Code, 1, "openapi")
	if string(oldDoc) != string(unchanged) {
		t.Fatal("immutable historical document was rewritten")
	}
	if count, err := current.UpgradeTmallOrders(t.Context()); err != nil || count != 0 {
		t.Fatalf("repeated upgrade=%d %v", count, err)
	}
	custom, _ = current.Get(t.Context(), custom.ID)
	custom, err = current.Rollback(t.Context(), 1, custom.ID, custom.LockVersion, 1)
	if err != nil {
		t.Fatal(err)
	}
	if custom.Draft.ResponseFields[0].Children[0].Type != "string" {
		t.Fatal("rollback restored incompatible old source types")
	}
}
