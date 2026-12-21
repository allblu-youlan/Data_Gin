package openapimanagement

import (
	"context"
	"encoding/json"
	"fmt"
	"strings"

	"gin-biz-web-api/internal/openapi"
	"gorm.io/gorm"
	"gorm.io/gorm/clause"
)

func references(fields []openapi.FieldConfig, code string) bool {
	for _, field := range fields {
		if field.SemanticCode == code || references(field.Children, code) {
			return true
		}
	}
	return false
}

func usesSemantic(config openapi.Config, code string) bool {
	return references(config.RequestFields, code) || references(config.ResponseFields, code)
}

func semanticDTO(record semanticRecord, references int) Semantic {
	return Semantic{Code: record.Code, Name: record.Name, Description: record.Description,
		LockVersion: record.LockVersion, ReferenceCount: references}
}

// Current published inputs are read without loading stored document blobs.
func publishedInputs(tx *gorm.DB) (map[uint]versionRecord, error) {
	records := []versionRecord{}
	err := tx.Table("open_api_versions AS v").Select("v.definition_id, v.raw_config_json, v.semantics_json").
		Joins("JOIN open_api_definitions AS d ON d.id = v.definition_id AND d.published_version = v.number").Scan(&records).Error
	if err != nil {
		return nil, err
	}
	result := make(map[uint]versionRecord, len(records))
	for _, record := range records {
		result[record.DefinitionID] = record
	}
	return result, nil
}

func publishedReference(record versionRecord, code string) (bool, error) {
	if len(record.RawConfigJSON) == 0 {
		return false, nil
	}
	var config openapi.Config
	if err := json.Unmarshal(record.RawConfigJSON, &config); err != nil {
		return false, err
	}
	return usesSemantic(config, code), nil
}

func (s *Service) Semantics(ctx context.Context) ([]Semantic, error) {
	if err := s.requireDatabase(); err != nil {
		return nil, err
	}
	tx := s.db.WithContext(ctx)
	_, records, err := loadSemantics(tx, false)
	if err != nil {
		return nil, err
	}
	definitions := []definitionRecord{}
	if err := tx.Select("id", "draft_json").Find(&definitions).Error; err != nil {
		return nil, err
	}
	published, err := publishedInputs(tx)
	if err != nil {
		return nil, err
	}
	configs := make([]openapi.Config, 0, len(definitions))
	for _, definition := range definitions {
		config, err := decodeDraft(definition)
		if err != nil {
			return nil, err
		}
		configs = append(configs, config)
	}
	result := make([]Semantic, 0, len(records))
	for _, record := range records {
		count := 0
		for index, config := range configs {
			isPublished, err := publishedReference(published[definitions[index].ID], record.Code)
			if err != nil {
				return nil, err
			}
			if usesSemantic(config, record.Code) || isPublished {
				count++
			}
		}
		result = append(result, semanticDTO(record, count))
	}
	return result, nil
}

func (s *Service) SaveSemantic(ctx context.Context, actor uint, code, name, description string, lock uint64) (SemanticMutation, error) {
	name, description = strings.TrimSpace(name), strings.TrimSpace(description)
	if !semanticPattern.MatchString(code) || len(code) > 64 || !fieldPattern.MatchString(name) || description == "" {
		return SemanticMutation{}, fmt.Errorf("%w: 语义编码、字段名和说明不合法或为空", ErrInvalid)
	}
	result := SemanticMutation{AffectedDefinitions: []Definition{}}
	err := s.transaction(ctx, func(tx *gorm.DB) error {
		_, semantics, err := loadSemantics(tx, true)
		if err != nil {
			return err
		}
		record := semanticRecord{Code: code}
		for _, item := range semantics {
			if item.Code == code {
				record = item
				break
			}
		}
		if record.LockVersion != lock {
			return ErrConflict
		}
		record.Name, record.Description, record.LockVersion = name, description, record.LockVersion+1
		if err := tx.Save(&record).Error; err != nil {
			return err
		}
		definitions := []definitionRecord{}
		if err := tx.Clauses(clause.Locking{Strength: "UPDATE"}).Order("id").Find(&definitions).Error; err != nil {
			return err
		}
		published, err := publishedInputs(tx)
		if err != nil {
			return err
		}
		for _, definition := range definitions {
			config, err := decodeDraft(definition)
			if err != nil {
				return err
			}
			isPublished, err := publishedReference(published[definition.ID], code)
			if err != nil {
				return err
			}
			if !usesSemantic(config, code) && !isPublished {
				continue
			}
			// Keep raw field overrides, including empty names, for the next compile.
			definition.LockVersion++
			if err := tx.Save(&definition).Error; err != nil {
				return err
			}
			dto, err := definitionDTO(definition)
			if err != nil {
				return err
			}
			result.AffectedDefinitions = append(result.AffectedDefinitions, dto)
		}
		result.Field = semanticDTO(record, len(result.AffectedDefinitions))
		return audit(tx, actor, "semantic_save", "semantic:"+code)
	})
	if err != nil {
		return SemanticMutation{}, err
	}
	return result, nil
}

func (s *Service) PublishSemantic(ctx context.Context, actor uint, code string, lock uint64) (int, error) {
	count := 0
	err := s.transaction(ctx, func(tx *gorm.DB) error {
		semantics, records, err := loadSemantics(tx, true)
		if err != nil {
			return err
		}
		var semantic *semanticRecord
		for index := range records {
			if records[index].Code == code {
				semantic = &records[index]
				break
			}
		}
		if semantic == nil {
			return ErrNotFound
		}
		if semantic.LockVersion != lock {
			return ErrConflict
		}
		definitions := []definitionRecord{}
		if err := tx.Clauses(clause.Locking{Strength: "UPDATE"}).Order("id").Find(&definitions).Error; err != nil {
			return err
		}
		published, err := publishedInputs(tx)
		if err != nil {
			return err
		}
		for index := range definitions {
			definition := &definitions[index]
			input := published[definition.ID]
			isPublished, err := publishedReference(input, code)
			if err != nil {
				return err
			}
			if !isPublished {
				continue
			}
			var config openapi.Config
			if err := json.Unmarshal(input.RawConfigJSON, &config); err != nil {
				return err
			}
			frozen := map[string]openapi.SemanticField{}
			if err := json.Unmarshal(input.SemanticsJSON, &frozen); err != nil {
				return err
			}
			frozen[code] = semantics[code]
			contract, err := s.compile(config, definition.Code, frozen)
			if err != nil {
				return err
			}
			if err := appendVersion(tx, definition, config, contract, frozen); err != nil {
				return err
			}
			if err := audit(tx, actor, "semantic_publish", definitionTarget(definition.ID)); err != nil {
				return err
			}
			count++
		}
		semantic.LockVersion++
		if err := tx.Save(semantic).Error; err != nil {
			return err
		}
		return audit(tx, actor, "semantic_publish", "semantic:"+code)
	})
	if err != nil {
		return 0, err
	}
	return count, nil
}
