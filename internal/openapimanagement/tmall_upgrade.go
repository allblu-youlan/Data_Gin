package openapimanagement

import (
	"bytes"
	"context"
	"encoding/json"

	"gin-biz-web-api/internal/openapi"
	"gorm.io/gorm"
	"gorm.io/gorm/clause"
)

const tmallOrdersSourceID = "tmall-orders-realtime"

// UpgradeTmallOrders creates a new current version for the ADS source while
// preserving historical artifacts, account grants and unpublished edits.
func (s *Service) UpgradeTmallOrders(ctx context.Context) (int, error) {
	source, exists := s.sources[tmallOrdersSourceID]
	if !exists {
		return 0, nil
	}
	count := 0
	err := s.transaction(ctx, func(tx *gorm.DB) error {
		if _, _, err := loadSemantics(tx, true); err != nil {
			return err
		}
		var records []definitionRecord
		if err := tx.Clauses(clause.Locking{Strength: "UPDATE"}).Order("id").Find(&records).Error; err != nil {
			return err
		}
		for _, record := range records {
			draft, err := decodeDraft(record)
			if err != nil {
				return err
			}
			if draft.SourceID != tmallOrdersSourceID {
				continue
			}
			baseline := record.Origin == "NATIVE" && !record.LegacyManaged
			defaults := openapi.DefaultConfig(source)
			upgraded := upgradeTmallConfig(draft, defaults, baseline)
			raw, err := json.Marshal(upgraded)
			if err != nil {
				return err
			}
			var old versionRecord
			var live openapi.Config
			var liveRaw []byte
			if record.PublishedVersion > 0 {
				if err := tx.Where("definition_id = ? AND number = ?", record.ID, record.PublishedVersion).First(&old).Error; err != nil {
					return err
				}
				if err := json.Unmarshal(old.RawConfigJSON, &live); err != nil {
					return err
				}
				live = upgradeTmallConfig(live, defaults, false)
				if baseline {
					live = defaults
				}
				liveRaw, err = json.Marshal(live)
				if err != nil {
					return err
				}
			}
			if bytes.Equal(record.DraftJSON, raw) && bytes.Equal(old.RawConfigJSON, liveRaw) {
				continue
			}
			record.DraftJSON, record.SourceID, record.SourcePermission = raw, source.ID, source.Permission
			if record.PublishedVersion > 0 {
				frozen := map[string]openapi.SemanticField{}
				if len(old.SemanticsJSON) > 0 {
					if err := json.Unmarshal(old.SemanticsJSON, &frozen); err != nil {
						return err
					}
				}
				contract, err := s.compile(live, record.Code, frozen)
				if err != nil {
					return err
				}
				if baseline {
					contract.Operation.Notes = source.Notes
				}
				if err := appendVersion(tx, &record, live, contract, frozen); err != nil {
					return err
				}
			} else {
				record.LockVersion++
				if err := tx.Save(&record).Error; err != nil {
					return err
				}
			}
			if err := audit(tx, 0, "source_upgrade", definitionTarget(record.ID)); err != nil {
				return err
			}
			count++
		}
		return nil
	})
	return count, err
}

func upgradeTmallConfig(saved, defaults openapi.Config, enableNew bool) openapi.Config {
	saved.RequestFields = upgradeTmallFields(saved.RequestFields, defaults.RequestFields, enableNew)
	saved.ResponseFields = upgradeTmallFields(saved.ResponseFields, defaults.ResponseFields, enableNew)
	return saved
}

func upgradeTmallFields(saved, defaults []openapi.FieldConfig, enableNew bool) []openapi.FieldConfig {
	available := map[string]openapi.FieldConfig{}
	for _, field := range defaults {
		available[field.Source] = field
	}
	result := make([]openapi.FieldConfig, 0, len(defaults))
	seen := map[string]bool{}
	for _, field := range saved {
		original := field.Source
		switch field.Source {
		case "CREATED_DWD":
			field.Source = "CREATED_ADS"
		case "MODIFIED_DWD":
			field.Source = "MODIFIED_ADS"
		}
		if original != field.Source && field.Name == original {
			field.Name = field.Source
			field.Enabled = false
		}
		current, exists := available[field.Source]
		if !exists {
			continue
		}
		field.Type, field.Required, field.SourceDescription = current.Type, current.Required, current.SourceDescription
		field.Children = upgradeTmallFields(field.Children, current.Children, enableNew)
		result = append(result, field)
		seen[field.Source] = true
	}
	for _, field := range defaults {
		if seen[field.Source] {
			continue
		}
		// New response leaf fields are optional exposure even when their value
		// is always present in the source. Existing projections stay stable.
		if !enableNew {
			field.Enabled = false
		}
		result = append(result, field)
	}
	return result
}
