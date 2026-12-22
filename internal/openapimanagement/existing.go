package openapimanagement

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"sort"
	"strings"

	"gin-biz-web-api/internal/openapi"
	"github.com/go-sql-driver/mysql"
	"gorm.io/gorm"
	"gorm.io/gorm/clause"
)

const SchemaVersion = "2026-12-21-configurable-open-api-v2"

type ImportResult struct {
	Imported int `json:"imported"`
	Total    int `json:"total"`
}

func bindPublication(record *definitionRecord, contract *openapi.Contract) {
	if record.Origin == "NATIVE" {
		contract.Operation.ID = record.SourceID
		contract.Operation.Path = record.NativePath
	}
	contract.Operation.WordURL = "/api/v1/open-api-documents/" + record.Code + "/current.docx"
	contract.Operation.OpenAPIURL = "/api/v1/open-api-documents/" + record.Code + "/current.openapi.json"
}

// ImportExisting copies the registered, reviewed native contracts. Repeating it
// only adds newly registered sources; it never overwrites an edited draft.
func (s *Service) ImportExisting(ctx context.Context, actor uint) (ImportResult, error) {
	result := ImportResult{}
	ids := make([]string, 0, len(s.sources))
	for id, op := range s.sources {
		if op.Method == http.MethodPost && strings.HasPrefix(op.Path, "/api/open/") && !strings.ContainsAny(op.Path, ":*?") && !strings.HasPrefix(op.Path, "/api/open/custom/") {
			ids = append(ids, id)
		}
	}
	sort.Strings(ids)
	result.Total = len(ids)
	err := s.transaction(ctx, func(tx *gorm.DB) error {
		var existing []string
		if err := tx.Model(&definitionRecord{}).Where("origin = ?", "NATIVE").Pluck("source_id", &existing).Error; err != nil {
			return err
		}
		seen := map[string]bool{}
		for _, id := range existing {
			seen[id] = true
		}
		for _, id := range ids {
			if seen[id] {
				continue
			}
			source := s.sources[id]
			config := openapi.DefaultConfig(source)
			contract, err := openapi.Compile(config, source, nil)
			if err != nil {
				return fmt.Errorf("%w: 无法加载 %s: %v", ErrInvalid, source.Title, err)
			}
			// The baseline document is the original contract, including its native
			// examples and notes. Merely importing it never activates projection.
			if source.ID != "tmall-orders-realtime" {
				contract.Operation = source
			} else {
				contract.Operation.Notes = source.Notes
			}
			raw, err := json.Marshal(config)
			if err != nil {
				return err
			}
			code := "existing-" + id
			if !codePattern.MatchString(code) {
				return fmt.Errorf("%w: 现有接口标识不能自动导入: %s", ErrInvalid, id)
			}
			record := definitionRecord{Origin: "NATIVE", SourceID: id, NativeSourceID: &id, NativePath: source.Path, SourcePermission: source.Permission, Code: code, LockVersion: 1, DraftJSON: raw, Status: "ACTIVE"}
			created := tx.Clauses(clause.OnConflict{Columns: []clause.Column{{Name: "native_source_id"}}, DoNothing: true}).Create(&record)
			if created.Error != nil {
				return created.Error
			}
			if created.RowsAffected == 0 {
				continue
			}
			if err := appendVersion(tx, &record, config, contract, nil); err != nil {
				return err
			}
			if err := audit(tx, actor, "import_existing", definitionTarget(record.ID)); err != nil {
				return err
			}
			result.Imported++
		}
		return nil
	})
	if err != nil {
		return ImportResult{}, err
	}
	return result, nil
}

// Legacy returns only explicitly published transformations for the original
// native path. Its original handler still authenticates and authorizes callers.
func (s *Service) Legacy(ctx context.Context, sourceID string) (Version, error) {
	if err := s.requireDatabase(); err != nil {
		return Version{}, err
	}
	var definition definitionRecord
	if err := s.db.WithContext(ctx).Where("origin = ? AND native_source_id = ?", "NATIVE", sourceID).First(&definition).Error; err != nil {
		// During the schema rollout, original native routes must keep working.
		// After the marker is written, schema errors must not bypass published
		// field restrictions or a disabled endpoint.
		var mysqlErr *mysql.MySQLError
		if errors.As(err, &mysqlErr) && (mysqlErr.Number == 1054 || mysqlErr.Number == 1146) {
			var count int64
			if markerErr := s.db.WithContext(ctx).Table("app_schema_versions").Where("version = ?", SchemaVersion).Count(&count).Error; markerErr == nil && count == 0 {
				return Version{}, ErrNotFound
			}
		}
		return Version{}, normalizeError(err)
	}
	if definition.Status != "ACTIVE" {
		return Version{}, ErrForbidden
	}
	if !definition.LegacyManaged || definition.PublishedVersion == 0 {
		return Version{}, ErrNotFound
	}
	var record versionRecord
	if err := s.db.WithContext(ctx).Select("number", "title", "created_at", "contract_json").Where("definition_id = ? AND number = ?", definition.ID, definition.PublishedVersion).First(&record).Error; err != nil {
		return Version{}, normalizeError(err)
	}
	return versionDTO(record)
}
