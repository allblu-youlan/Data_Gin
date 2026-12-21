//go:build integration

package bootstrap

import (
	"os"
	"testing"

	"gin-biz-web-api/internal/openapimanagement"
	mysqlDriver "github.com/go-sql-driver/mysql"
	"gorm.io/driver/mysql"
	"gorm.io/gorm"
	"gorm.io/gorm/logger"
)

func TestConfigurableAPIMigrationPreservesDataWhenRepeated(t *testing.T) {
	dsn := os.Getenv("OPEN_API_MYSQL_TEST_DSN")
	if dsn == "" {
		t.Skip("OPEN_API_MYSQL_TEST_DSN is required")
	}
	cfg, err := mysqlDriver.ParseDSN(dsn)
	if err != nil {
		t.Fatal(err)
	}
	admin, err := gorm.Open(mysql.Open(dsn), &gorm.Config{Logger: logger.Default.LogMode(logger.Silent)})
	if err != nil {
		t.Fatal(err)
	}
	adminSQL, _ := admin.DB()
	defer adminSQL.Close()
	if err := admin.Exec("CREATE DATABASE IF NOT EXISTS open_api_migration_codex_test CHARACTER SET utf8mb4 COLLATE utf8mb4_bin").Error; err != nil {
		t.Fatal(err)
	}
	cfg.DBName = "open_api_migration_codex_test"
	db, err := gorm.Open(mysql.Open(cfg.FormatDSN()), &gorm.Config{Logger: logger.Default.LogMode(logger.Silent)})
	if err != nil {
		t.Fatal(err)
	}
	sqlDB, _ := db.DB()
	defer sqlDB.Close()
	if err := db.AutoMigrate(&schemaMigrationRecord{}); err != nil {
		t.Fatal(err)
	}
	if err := db.Where("version = ?", configurableOpenAPIMigrationVersion).Delete(&schemaMigrationRecord{}).Error; err != nil {
		t.Fatal(err)
	}
	for _, m := range openapimanagement.Models() {
		if err := db.Migrator().DropTable(m); err != nil {
			t.Fatal(err)
		}
	}
	if err := applyConfigurableOpenAPIMigration(db); err != nil {
		t.Fatal(err)
	}
	for _, m := range openapimanagement.Models() {
		if !db.Migrator().HasTable(m) {
			t.Fatalf("missing migration model %T", m)
		}
	}
	s := openapimanagement.NewService(db, nil)
	if _, err := s.SaveSemantic(t.Context(), 1, "retail.store.code", "storeCode", "门店编码", 0); err != nil {
		t.Fatal(err)
	}
	if err := db.Table("open_api_definitions").Create(map[string]any{
		"code": "existing-custom", "lock_version": 1, "draft_json": `{"sourceId":"stores","title":"已有自定义接口"}`,
		"published_version": 0, "latest_version": 0, "status": "DRAFT",
	}).Error; err != nil {
		t.Fatal(err)
	}
	// Recreate the previously shipped schema while retaining saved settings.
	if err := db.Exec("ALTER TABLE open_api_definitions DROP COLUMN origin, DROP COLUMN source_id, DROP COLUMN source_permission, DROP COLUMN native_source_id, DROP COLUMN native_path, DROP COLUMN legacy_managed").Error; err != nil {
		t.Fatal(err)
	}
	if err := db.Where("version = ?", configurableOpenAPIMigrationVersion).Delete(&schemaMigrationRecord{}).Error; err != nil {
		t.Fatal(err)
	}
	if err := applyConfigurableOpenAPIMigration(db); err != nil {
		t.Fatal(err)
	}
	definitions, err := s.List(t.Context())
	if err != nil || len(definitions) != 1 || definitions[0].Origin != "CUSTOM" || definitions[0].Draft.Title != "已有自定义接口" || definitions[0].InvokeURL != "/api/open/custom/v1/existing-custom" {
		t.Fatalf("upgrade changed existing custom API: %#v %v", definitions, err)
	}
	if err := applyConfigurableOpenAPIMigration(db); err != nil {
		t.Fatal(err)
	}
	fields, err := s.Semantics(t.Context())
	if err != nil || len(fields) != 1 || fields[0].Description != "门店编码" {
		t.Fatalf("migration changed existing config: %#v %v", fields, err)
	}
	var count int64
	if err := db.Model(&schemaMigrationRecord{}).Where("version = ?", configurableOpenAPIMigrationVersion).Count(&count).Error; err != nil || count != 1 {
		t.Fatalf("migration marker count=%d error=%v", count, err)
	}
}
