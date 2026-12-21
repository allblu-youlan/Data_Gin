//go:build integration

package openapimanagement_test

import (
	"context"
	"encoding/json"
	"errors"
	"os"
	"sync"
	"testing"
	"time"

	"gin-biz-web-api/internal/apidoc"
	"gin-biz-web-api/internal/openapimanagement"
	"gin-biz-web-api/model"
	"gorm.io/driver/mysql"
	"gorm.io/gorm"
	"gorm.io/gorm/logger"
)

func testService(t *testing.T) (*openapimanagement.Service, *gorm.DB) {
	t.Helper()
	dsn := os.Getenv("OPEN_API_MYSQL_TEST_DSN")
	if dsn == "" {
		t.Skip("OPEN_API_MYSQL_TEST_DSN is required")
	}
	db, err := gorm.Open(mysql.Open(dsn), &gorm.Config{Logger: logger.Default.LogMode(logger.Silent)})
	if err != nil {
		t.Fatal(err)
	}
	for _, table := range openapimanagement.Models() {
		if err := db.Migrator().DropTable(table); err != nil {
			t.Fatal(err)
		}
	}
	if err := db.AutoMigrate(openapimanagement.Models()...); err != nil {
		t.Fatal(err)
	}
	if err := db.AutoMigrate(&model.User{}); err != nil {
		t.Fatal(err)
	}
	if err := db.Exec("DELETE FROM users WHERE account LIKE ?", "open-api-test-%").Error; err != nil {
		t.Fatal(err)
	}
	for _, user := range []map[string]any{
		{"id": 90001, "account": "open-api-test-live", "nickname": "合作方", "account_type": "OPEN_API", "status": "ACTIVE"},
		{"id": 90002, "account": "open-api-test-console", "account_type": "CONSOLE", "status": "ACTIVE"},
		{"id": 90003, "account": "open-api-test-disabled", "account_type": "OPEN_API", "status": "DISABLED"},
	} {
		if err := db.Table("users").Create(user).Error; err != nil {
			t.Fatal(err)
		}
	}
	sqlDB, err := db.DB()
	if err != nil {
		t.Fatal(err)
	}
	sqlDB.SetMaxOpenConns(10)
	t.Cleanup(func() { sqlDB.Close() })
	return openapimanagement.NewService(db, map[string]apidoc.Operation{"orders": testSource()}), db
}

func TestMySQLPublishGrantAndRollbackKeepImmutableSnapshot(t *testing.T) {
	s, db := testService(t)
	ctx := context.Background()
	semantic, err := s.SaveSemantic(ctx, 1, "order_number", "orderId", "统一订单号", 0)
	if err != nil {
		t.Fatal(err)
	}
	config := testConfig()
	config.ResponseFields[0].Name = ""
	config.ResponseFields[0].SemanticCode = "order_number"
	definition, err := s.Create(ctx, 1, "partner-orders", config)
	if err != nil {
		t.Fatal(err)
	}
	if definition.Status != "DRAFT" || definition.Draft.ResponseFields[0].Name != "" {
		t.Fatalf("definition = %#v", definition)
	}
	definition, err = s.Publish(ctx, 1, definition.ID, definition.LockVersion)
	if err != nil {
		t.Fatal(err)
	}
	if definition.PublishedVersion != 1 || definition.InvokeURL != "/api/open/custom/v1/partner-orders" {
		t.Fatalf("published = %#v", definition)
	}
	if _, err := s.Resolve(ctx, definition.Code, 90001); !errors.Is(err, openapimanagement.ErrForbidden) {
		t.Fatalf("ungranted resolve = %v", err)
	}
	if _, err := s.ReplaceGrants(ctx, 1, definition.ID, []uint{90002}, nil); !errors.Is(err, openapimanagement.ErrInvalid) {
		t.Fatalf("console grant = %v", err)
	}
	if _, err := s.ReplaceGrants(ctx, 1, definition.ID, []uint{90003}, nil); !errors.Is(err, openapimanagement.ErrInvalid) {
		t.Fatalf("disabled grant = %v", err)
	}
	grants, err := s.ReplaceGrants(ctx, 1, definition.ID, []uint{90001}, nil)
	if err != nil || len(grants) != 1 || grants[0].AccountName == "" {
		t.Fatalf("grants = %#v, %v", grants, err)
	}
	version, err := s.Resolve(ctx, definition.Code, 90001)
	if err != nil {
		t.Fatal(err)
	}
	if version.Contract.Operation.ResponseFields[2].Children[0].Name != "orderId" {
		t.Fatal("semantic name not published")
	}
	word, mime, err := s.Document(ctx, definition.Code, 0, "docx")
	if err != nil || len(word) < 500 || mime != "application/vnd.openxmlformats-officedocument.wordprocessingml.document" {
		t.Fatalf("word = %d, %s, %v", len(word), mime, err)
	}
	api, _, err := s.Document(ctx, definition.Code, 1, "openapi")
	if err != nil || !json.Valid(api) {
		t.Fatalf("openapi = %v", err)
	}
	changed, err := s.SaveSemantic(ctx, 1, "order_number", "number", "新口径", semantic.Field.LockVersion)
	if err != nil || len(changed.AffectedDefinitions) != 1 {
		t.Fatalf("changed = %#v, %v", changed, err)
	}
	version, err = s.Resolve(ctx, definition.Code, 90001)
	if err != nil || version.Contract.Operation.ResponseFields[2].Children[0].Name != "orderId" {
		t.Fatal("semantic save altered live snapshot")
	}
	count, err := s.PublishSemantic(ctx, 1, "order_number", changed.Field.LockVersion)
	if err != nil || count != 1 {
		t.Fatalf("semantic publish = %d, %v", count, err)
	}
	definition, err = s.Get(ctx, definition.ID)
	if err != nil {
		t.Fatal(err)
	}
	definition, err = s.Rollback(ctx, 1, definition.ID, definition.LockVersion, 1)
	if err != nil || definition.PublishedVersion != 3 {
		t.Fatalf("rollback = %#v, %v", definition, err)
	}
	rolledAPI, _, err := s.Document(ctx, definition.Code, 0, "openapi")
	if err != nil {
		t.Fatal(err)
	}
	var rolledSpec map[string]any
	if err := json.Unmarshal(rolledAPI, &rolledSpec); err != nil {
		t.Fatal(err)
	}
	if rolledSpec["info"].(map[string]any)["version"] != "3" {
		t.Fatalf("rollback release = %#v", rolledSpec["info"])
	}
	version, err = s.Resolve(ctx, definition.Code, 90001)
	if err != nil || version.Contract.Operation.ResponseFields[2].Children[0].Name != "orderId" {
		t.Fatal("rollback recompiled against changed semantics")
	}
	versions, err := s.Versions(ctx, definition.ID)
	if err != nil || len(versions) != 3 {
		t.Fatalf("versions = %#v, %v", versions, err)
	}
	var auditCount int64
	if err := db.Table("open_api_audits").Where("actor_id = ?", 1).Count(&auditCount).Error; err != nil || auditCount < 6 {
		t.Fatalf("audit count = %d, %v", auditCount, err)
	}
	definition, err = s.SetStatus(ctx, 1, definition.ID, definition.LockVersion, false)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := s.Resolve(ctx, definition.Code, 90001); !errors.Is(err, openapimanagement.ErrForbidden) {
		t.Fatalf("disabled invoke = %v", err)
	}
	for _, number := range []uint64{0, 1} {
		if data, _, err := s.Document(ctx, definition.Code, number, "docx"); err != nil || len(data) < 500 {
			t.Fatalf("disabled published document %d = %d bytes, %v", number, len(data), err)
		}
	}
}

func TestMySQLConcurrentSavesHaveOneWinnerAndExpiredGrantIsDenied(t *testing.T) {
	s, _ := testService(t)
	ctx := context.Background()
	d, err := s.Create(ctx, 1, "concurrent-orders", testConfig())
	if err != nil {
		t.Fatal(err)
	}
	var wg sync.WaitGroup
	results := make(chan error, 2)
	for range 2 {
		wg.Add(1)
		go func() { defer wg.Done(); _, err := s.Save(ctx, 1, d.ID, d.LockVersion, testConfig()); results <- err }()
	}
	wg.Wait()
	close(results)
	success, conflicts := 0, 0
	for err := range results {
		if err == nil {
			success++
		} else if errors.Is(err, openapimanagement.ErrConflict) {
			conflicts++
		} else {
			t.Fatal(err)
		}
	}
	if success != 1 || conflicts != 1 {
		t.Fatalf("success=%d conflicts=%d", success, conflicts)
	}
	d, err = s.Get(ctx, d.ID)
	if err != nil {
		t.Fatal(err)
	}
	d, err = s.Publish(ctx, 1, d.ID, d.LockVersion)
	if err != nil {
		t.Fatal(err)
	}
	expiry := time.Now().Add(50 * time.Millisecond)
	if _, err := s.ReplaceGrants(ctx, 1, d.ID, []uint{90001}, &expiry); err != nil {
		t.Fatal(err)
	}
	time.Sleep(80 * time.Millisecond)
	if _, err := s.Resolve(ctx, d.Code, 90001); !errors.Is(err, openapimanagement.ErrForbidden) {
		t.Fatalf("expired grant = %v", err)
	}
}

func TestMySQLSemanticPublishIsAtomicWhenOneDraftCannotCompile(t *testing.T) {
	s, _ := testService(t)
	ctx := context.Background()
	semantic, err := s.SaveSemantic(ctx, 1, "order_number", "orderId", "单号", 0)
	if err != nil {
		t.Fatal(err)
	}
	for _, code := range []string{"first-orders", "second-orders"} {
		config := testConfig()
		config.ResponseFields[0].Name = ""
		config.ResponseFields[0].SemanticCode = "order_number"
		if code == "first-orders" {
			config.ResponseFields[0].Name = "fixedOrderId"
		}
		d, err := s.Create(ctx, 1, code, config)
		if err != nil {
			t.Fatal(err)
		}
		if _, err := s.Publish(ctx, 1, d.ID, d.LockVersion); err != nil {
			t.Fatal(err)
		}
	}
	mutation, err := s.SaveSemantic(ctx, 1, "order_number", "amount", "冲突名", semantic.Field.LockVersion)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := s.PublishSemantic(ctx, 1, "order_number", mutation.Field.LockVersion); !errors.Is(err, openapimanagement.ErrInvalid) {
		t.Fatalf("batch publish = %v", err)
	}
	definitions, err := s.List(ctx)
	if err != nil {
		t.Fatal(err)
	}
	for _, d := range definitions {
		if d.PublishedVersion != 1 {
			t.Fatalf("partial publish %#v", d)
		}
	}
}

func TestMySQLSemanticPublishKeepsIndependentDraftChangesUnpublished(t *testing.T) {
	s, _ := testService(t)
	ctx := context.Background()
	semantic, err := s.SaveSemantic(ctx, 1, "retail.order.code", "orderId", "统一订单号", 0)
	if err != nil {
		t.Fatal(err)
	}
	ids := []uint{}
	for _, code := range []string{"draft-keeps-reference", "draft-removes-reference"} {
		config := testConfig()
		config.ResponseFields[0].Name = ""
		config.ResponseFields[0].SemanticCode = "retail.order.code"
		d, err := s.Create(ctx, 1, code, config)
		if err != nil {
			t.Fatal(err)
		}
		d, err = s.Publish(ctx, 1, d.ID, d.LockVersion)
		if err != nil {
			t.Fatal(err)
		}
		config.Title = "尚未审核的草稿名称"
		config.RequestFields[0].Name = "draftShop"
		config.ResponseFields = config.ResponseFields[:1]
		if code == "draft-removes-reference" {
			config.ResponseFields[0].SemanticCode = ""
			config.ResponseFields[0].Name = "draftOrder"
		}
		saved, err := s.Save(ctx, 1, d.ID, d.LockVersion, config)
		if err != nil {
			t.Fatal(err)
		}
		if saved.Title != "订单查询" || saved.Draft.Title != "尚未审核的草稿名称" {
			t.Fatalf("draft title shown as published: %#v", saved)
		}
		ids = append(ids, d.ID)
	}
	mutation, err := s.SaveSemantic(ctx, 1, semantic.Field.Code, "number", "新统一订单号", semantic.Field.LockVersion)
	if err != nil {
		t.Fatal(err)
	}
	if len(mutation.AffectedDefinitions) != 2 {
		t.Fatalf("affected = %#v", mutation.AffectedDefinitions)
	}
	if count, err := s.PublishSemantic(ctx, 1, semantic.Field.Code, mutation.Field.LockVersion); err != nil || count != 2 {
		t.Fatalf("publish = %d, %v", count, err)
	}
	operations, err := s.CurrentOperations(ctx)
	if err != nil {
		t.Fatal(err)
	}
	for _, op := range operations {
		if op.Title != "订单查询" || op.RequestFields[0].Name != "shopId" || len(op.ResponseFields[2].Children) != 2 || op.ResponseFields[2].Children[0].Name != "number" {
			t.Fatalf("independent draft changes published: %#v", op)
		}
	}
	for _, id := range ids {
		d, err := s.Get(ctx, id)
		if err != nil {
			t.Fatal(err)
		}
		if d.Draft.Title != "尚未审核的草稿名称" || d.Draft.RequestFields[0].Name != "draftShop" || len(d.Draft.ResponseFields) != 1 {
			t.Fatalf("draft was overwritten: %#v", d)
		}
	}
}
