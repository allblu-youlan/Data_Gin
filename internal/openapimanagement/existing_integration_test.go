//go:build integration

package openapimanagement_test

import (
	"errors"
	"testing"

	"gin-biz-web-api/internal/openapimanagement"
)

func TestExistingAPIsImportWithoutChangingRuntimeAndKeepEditedDrafts(t *testing.T) {
	s, _ := testService(t)
	ctx := t.Context()
	result, err := s.ImportExisting(ctx, 1)
	if err != nil || result.Imported != 1 || result.Total != 1 {
		t.Fatalf("import: %+v %v", result, err)
	}
	items, err := s.List(ctx)
	if err != nil || len(items) != 1 {
		t.Fatalf("list: %+v %v", items, err)
	}
	d := items[0]
	if d.Origin != "NATIVE" || d.InvokeURL != testSource().Path || d.PublishedVersion != 1 || d.Draft.SourceID != "orders" {
		t.Fatalf("legacy identity not retained: %+v", d)
	}
	if _, err := s.Legacy(ctx, "orders"); !errors.Is(err, openapimanagement.ErrNotFound) {
		t.Fatalf("import changed runtime: %v", err)
	}
	word, _, err := s.Document(ctx, d.Code, 0, "docx")
	if err != nil || len(word) == 0 {
		t.Fatalf("baseline document: %v", err)
	}
	if _, err := s.ReplaceGrants(ctx, 1, d.ID, []uint{90001}, nil); !errors.Is(err, openapimanagement.ErrInvalid) {
		t.Fatalf("native permissions replaced: %v", err)
	}
	cfg := d.Draft
	cfg.Title = "现有订单接口新名称"
	cfg.ResponseFields[0].Name = "orderId"
	d, err = s.Save(ctx, 1, d.ID, d.LockVersion, cfg)
	if err != nil {
		t.Fatal(err)
	}
	result, err = s.ImportExisting(ctx, 1)
	if err != nil || result.Imported != 0 {
		t.Fatalf("reimport: %+v %v", result, err)
	}
	stored, err := s.Get(ctx, d.ID)
	if err != nil || stored.Draft.Title != cfg.Title {
		t.Fatal("reimport overwrote edited configuration")
	}
	d, err = s.Publish(ctx, 1, d.ID, stored.LockVersion)
	if err != nil {
		t.Fatal(err)
	}
	v, err := s.Legacy(ctx, "orders")
	if err != nil || v.Contract.Operation.Path != testSource().Path || v.Contract.Operation.Title != cfg.Title || v.Contract.Config.ResponseFields[0].Name != "orderId" {
		t.Fatalf("original path does not use published configuration: %+v %v", v, err)
	}
	if _, err := s.Resolve(ctx, d.Code, 90001); !errors.Is(err, openapimanagement.ErrForbidden) {
		t.Fatalf("native endpoint gained a custom permission path: %v", err)
	}
	d, err = s.SetStatus(ctx, 1, d.ID, d.LockVersion, false)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := s.Legacy(ctx, "orders"); !errors.Is(err, openapimanagement.ErrForbidden) {
		t.Fatalf("disabled native endpoint still works: %v", err)
	}
}

func TestExistingAPIKeepsNativeRuntimeUntilCompatibilitySchemaIsMigrated(t *testing.T) {
	s, db := testService(t)
	if err := db.Exec("CREATE TABLE IF NOT EXISTS app_schema_versions (version varchar(128) PRIMARY KEY)").Error; err != nil {
		t.Fatal(err)
	}
	const marker = openapimanagement.SchemaVersion
	if err := db.Exec("DELETE FROM app_schema_versions WHERE version = ?", marker).Error; err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { db.Exec("DELETE FROM app_schema_versions WHERE version = ?", marker) })
	if err := db.Exec("ALTER TABLE open_api_definitions DROP COLUMN native_source_id").Error; err != nil {
		t.Fatal(err)
	}
	if _, err := s.Legacy(t.Context(), "orders"); !errors.Is(err, openapimanagement.ErrNotFound) {
		t.Fatalf("old schema interrupted existing native API: %v", err)
	}
	if err := db.Exec("INSERT INTO app_schema_versions (version) VALUES (?)", marker).Error; err != nil {
		t.Fatal(err)
	}
	if _, err := s.Legacy(t.Context(), "orders"); err == nil || errors.Is(err, openapimanagement.ErrNotFound) {
		t.Fatalf("broken migrated schema silently bypassed configuration: %v", err)
	}
}
