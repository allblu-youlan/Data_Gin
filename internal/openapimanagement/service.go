// Package openapimanagement stores and atomically publishes configurable APIs.
package openapimanagement

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"regexp"
	"strings"
	"time"
	"unicode/utf8"

	"gin-biz-web-api/internal/apidoc"
	"gin-biz-web-api/internal/openapi"
	"github.com/go-sql-driver/mysql"
	"gorm.io/gorm"
	"gorm.io/gorm/clause"
)

var (
	ErrInvalid      = errors.New("开放接口配置无效")
	ErrConflict     = errors.New("配置已被修改，请刷新后重试")
	ErrNotFound     = errors.New("开放接口或版本不存在")
	ErrForbidden    = errors.New("开放接口未启用或账号未授权")
	codePattern     = regexp.MustCompile(`^[a-z][a-z0-9-]{1,63}$`)
	semanticPattern = regexp.MustCompile(`^[a-z][a-z0-9_]*(\.[a-z][a-z0-9_]*)*$`)
	fieldPattern    = regexp.MustCompile(`^[A-Za-z_][A-Za-z0-9_]{0,63}$`)
)

type Definition struct {
	Origin           string         `json:"origin"`
	SourcePermission string         `json:"sourcePermission"`
	ID               uint           `json:"id"`
	Code             string         `json:"code"`
	LockVersion      uint64         `json:"lockVersion"`
	Draft            openapi.Config `json:"draft"`
	PublishedVersion uint64         `json:"publishedVersion"`
	Status           string         `json:"status"`
	Title            string         `json:"title"`
	InvokeURL        string         `json:"invokeURL"`
	DocumentURL      string         `json:"documentURL"`
	WordURL          string         `json:"wordURL"`
	OpenAPIURL       string         `json:"openapiURL"`
}

type Version struct {
	Version   uint64           `json:"version"`
	Title     string           `json:"title"`
	CreatedAt time.Time        `json:"createdAt"`
	Contract  openapi.Contract `json:"-"`
}

type Semantic struct {
	Code           string `json:"code"`
	Name           string `json:"name"`
	Description    string `json:"description"`
	LockVersion    uint64 `json:"lockVersion"`
	ReferenceCount int    `json:"referenceCount"`
}

type SemanticMutation struct {
	Field               Semantic     `json:"field"`
	AffectedDefinitions []Definition `json:"affectedDefinitions"`
}

type Grant struct {
	AccountID   uint       `json:"accountId"`
	AccountName string     `json:"accountName"`
	ExpiresAt   *time.Time `json:"expiresAt"`
}

type Service struct {
	db      *gorm.DB
	sources map[string]apidoc.Operation
}

func NewService(db *gorm.DB, sources map[string]apidoc.Operation) *Service {
	copySources := make(map[string]apidoc.Operation, len(sources))
	for id, operation := range sources {
		copySources[id] = operation
	}
	return &Service{db: db, sources: copySources}
}

func (s *Service) validateConfig(config openapi.Config) error {
	if strings.TrimSpace(config.Title) == "" || utf8.RuneCountInString(config.Title) > 200 {
		return fmt.Errorf("%w: 接口名称必填，最多200字", ErrInvalid)
	}
	if _, exists := s.sources[config.SourceID]; !exists {
		return fmt.Errorf("%w: 来源接口不存在", ErrInvalid)
	}
	return nil
}

func normalizeError(err error) error {
	if errors.Is(err, gorm.ErrRecordNotFound) {
		return ErrNotFound
	}
	var mysqlError *mysql.MySQLError
	if errors.As(err, &mysqlError) && mysqlError.Number == 1062 {
		return ErrConflict
	}
	return err
}

func (s *Service) transaction(ctx context.Context, work func(*gorm.DB) error) error {
	if err := s.requireDatabase(); err != nil {
		return err
	}
	return normalizeError(s.db.WithContext(ctx).Transaction(work))
}

func (s *Service) requireDatabase() error {
	if s.db == nil {
		return fmt.Errorf("开放接口管理数据库未初始化")
	}
	return nil
}

func decodeDraft(record definitionRecord) (openapi.Config, error) {
	var config openapi.Config
	err := json.Unmarshal(record.DraftJSON, &config)
	return config, err
}

func definitionDTO(record definitionRecord) (Definition, error) {
	config, err := decodeDraft(record)
	if err != nil {
		return Definition{}, fmt.Errorf("读取接口草稿: %w", err)
	}
	title := config.Title
	if record.PublishedVersion != 0 {
		title = record.PublishedTitle
	}
	dto := Definition{
		Origin: record.Origin, SourcePermission: record.SourcePermission,
		ID: record.ID, Code: record.Code, LockVersion: record.LockVersion, Draft: config,
		PublishedVersion: record.PublishedVersion, Status: record.Status, Title: title,
		InvokeURL:   "/api/open/custom/v1/" + record.Code,
		DocumentURL: "/?view=api-docs#custom-" + record.Code,
		WordURL:     "/api/v1/open-api-documents/" + record.Code + "/current.docx",
		OpenAPIURL:  "/api/v1/open-api-documents/" + record.Code + "/current.openapi.json",
	}
	if dto.Origin == "" {
		dto.Origin = "CUSTOM"
	}
	if record.Origin == "NATIVE" {
		dto.InvokeURL = record.NativePath
		dto.DocumentURL = "/?view=api-docs#" + record.SourceID
	}
	return dto, nil
}

func (s *Service) List(ctx context.Context) ([]Definition, error) {
	if err := s.requireDatabase(); err != nil {
		return nil, err
	}
	records := []definitionRecord{}
	if err := s.db.WithContext(ctx).Order("id DESC").Find(&records).Error; err != nil {
		return nil, err
	}
	result := make([]Definition, 0, len(records))
	for _, record := range records {
		definition, err := definitionDTO(record)
		if err != nil {
			return nil, err
		}
		result = append(result, definition)
	}
	return result, nil
}

func (s *Service) Get(ctx context.Context, id uint) (Definition, error) {
	if err := s.requireDatabase(); err != nil {
		return Definition{}, err
	}
	var record definitionRecord
	if err := s.db.WithContext(ctx).First(&record, id).Error; err != nil {
		return Definition{}, normalizeError(err)
	}
	return definitionDTO(record)
}

func loadSemantics(tx *gorm.DB, lock bool) (map[string]openapi.SemanticField, []semanticRecord, error) {
	records := []semanticRecord{}
	query := tx.Order("code")
	if lock {
		query = query.Clauses(clause.Locking{Strength: "UPDATE"})
	}
	if err := query.Find(&records).Error; err != nil {
		return nil, nil, err
	}
	result := make(map[string]openapi.SemanticField, len(records))
	for _, record := range records {
		result[record.Code] = openapi.SemanticField{Code: record.Code, Name: record.Name, Description: record.Description}
	}
	return result, records, nil
}

func lockDefinition(tx *gorm.DB, id uint, lock uint64) (definitionRecord, error) {
	var record definitionRecord
	if err := tx.Clauses(clause.Locking{Strength: "UPDATE"}).First(&record, id).Error; err != nil {
		return record, normalizeError(err)
	}
	if record.LockVersion != lock {
		return record, ErrConflict
	}
	return record, nil
}

func audit(tx *gorm.DB, actor uint, action, target string) error {
	return tx.Create(&auditRecord{ActorID: actor, Action: action, Target: target}).Error
}

func definitionTarget(id uint) string { return fmt.Sprintf("definition:%d", id) }

func (s *Service) compile(config openapi.Config, code string, semantics map[string]openapi.SemanticField) (openapi.Contract, error) {
	if err := s.validateConfig(config); err != nil {
		return openapi.Contract{}, err
	}
	contract, err := openapi.Compile(config, s.sources[config.SourceID], semantics)
	if err != nil {
		return openapi.Contract{}, fmt.Errorf("%w: %v", ErrInvalid, err)
	}
	contract.Operation.ID = "custom-" + code
	contract.Operation.Path = "/api/open/custom/v1/" + code
	return contract, nil
}

func (s *Service) Create(ctx context.Context, actor uint, code string, config openapi.Config) (Definition, error) {
	if !codePattern.MatchString(code) {
		return Definition{}, fmt.Errorf("%w: 编码须为2至64位小写字母、数字或连字符，且字母开头", ErrInvalid)
	}
	if err := s.validateConfig(config); err != nil {
		return Definition{}, err
	}
	var record definitionRecord
	err := s.transaction(ctx, func(tx *gorm.DB) error {
		semantics, _, err := loadSemantics(tx, true)
		if err != nil {
			return err
		}
		if _, err := s.compile(config, code, semantics); err != nil {
			return err
		}
		raw, err := json.Marshal(config)
		if err != nil {
			return err
		}
		record = definitionRecord{Origin: "CUSTOM", SourceID: config.SourceID, SourcePermission: s.sources[config.SourceID].Permission, Code: code, LockVersion: 1, DraftJSON: raw, Status: "DRAFT"}
		if err := tx.Create(&record).Error; err != nil {
			return err
		}
		return audit(tx, actor, "create", definitionTarget(record.ID))
	})
	if err != nil {
		return Definition{}, err
	}
	return definitionDTO(record)
}

func (s *Service) Save(ctx context.Context, actor, id uint, lock uint64, config openapi.Config) (Definition, error) {
	if err := s.validateConfig(config); err != nil {
		return Definition{}, err
	}
	var record definitionRecord
	err := s.transaction(ctx, func(tx *gorm.DB) error {
		semantics, _, err := loadSemantics(tx, true)
		if err != nil {
			return err
		}
		record, err = lockDefinition(tx, id, lock)
		if err != nil {
			return err
		}
		if record.Origin == "NATIVE" && config.SourceID != record.SourceID {
			return fmt.Errorf("%w: 现有接口的基础来源不可更换", ErrInvalid)
		}
		if _, err := s.compile(config, record.Code, semantics); err != nil {
			return err
		}
		record.DraftJSON, err = json.Marshal(config)
		if err != nil {
			return err
		}
		record.LockVersion++
		record.SourceID = config.SourceID
		record.SourcePermission = s.sources[config.SourceID].Permission
		if err := tx.Save(&record).Error; err != nil {
			return err
		}
		return audit(tx, actor, "save", definitionTarget(id))
	})
	if err != nil {
		return Definition{}, err
	}
	return definitionDTO(record)
}

// appendVersion writes the generated artifacts before moving the live pointer.
func appendVersion(tx *gorm.DB, record *definitionRecord, config openapi.Config, contract openapi.Contract, semantics map[string]openapi.SemanticField) error {
	bindPublication(record, &contract)
	contract.Operation.ReleaseVersion = record.LatestVersion + 1
	word, api, err := openapi.BuildDocuments(contract.Operation)
	if err != nil {
		return fmt.Errorf("%w: %v", ErrInvalid, err)
	}
	contractJSON, err := json.Marshal(contract)
	if err != nil {
		return err
	}
	rawConfig, err := json.Marshal(config)
	if err != nil {
		return err
	}
	semanticJSON, err := json.Marshal(semantics)
	if err != nil {
		return err
	}
	record.LatestVersion++
	version := versionRecord{DefinitionID: record.ID, Number: record.LatestVersion, Title: contract.Operation.Title,
		RawConfigJSON: rawConfig, ContractJSON: contractJSON, SemanticsJSON: semanticJSON, Word: word, OpenAPI: api}
	if err := tx.Create(&version).Error; err != nil {
		return err
	}
	record.PublishedVersion = record.LatestVersion
	record.PublishedTitle = contract.Operation.Title
	record.LockVersion++
	return tx.Save(record).Error
}

func (s *Service) Publish(ctx context.Context, actor, id uint, lock uint64) (Definition, error) {
	var record definitionRecord
	err := s.transaction(ctx, func(tx *gorm.DB) error {
		semantics, _, err := loadSemantics(tx, true)
		if err != nil {
			return err
		}
		record, err = lockDefinition(tx, id, lock)
		if err != nil {
			return err
		}
		config, err := decodeDraft(record)
		if err != nil {
			return err
		}
		contract, err := s.compile(config, record.Code, semantics)
		if err != nil {
			return err
		}
		record.Status = "ACTIVE"
		if record.Origin == "NATIVE" {
			record.LegacyManaged = true
		}
		if err := appendVersion(tx, &record, config, contract, semantics); err != nil {
			return err
		}
		return audit(tx, actor, "publish", definitionTarget(id))
	})
	if err != nil {
		return Definition{}, err
	}
	return definitionDTO(record)
}

func versionDTO(record versionRecord) (Version, error) {
	version := Version{Version: record.Number, Title: record.Title, CreatedAt: record.CreatedAt}
	if len(record.ContractJSON) != 0 {
		if err := json.Unmarshal(record.ContractJSON, &version.Contract); err != nil {
			return Version{}, fmt.Errorf("读取发布快照: %w", err)
		}
	}
	return version, nil
}

func (s *Service) Versions(ctx context.Context, id uint) ([]Version, error) {
	if _, err := s.Get(ctx, id); err != nil {
		return nil, err
	}
	records := []versionRecord{}
	if err := s.db.WithContext(ctx).Select("number", "title", "created_at").Where("definition_id = ?", id).Order("number DESC").Find(&records).Error; err != nil {
		return nil, err
	}
	result := make([]Version, 0, len(records))
	for _, record := range records {
		result = append(result, Version{Version: record.Number, Title: record.Title, CreatedAt: record.CreatedAt})
	}
	return result, nil
}

func (s *Service) Rollback(ctx context.Context, actor, id uint, lock, number uint64) (Definition, error) {
	var record definitionRecord
	err := s.transaction(ctx, func(tx *gorm.DB) error {
		// The same semantic-before-definition lock order is used by all editors.
		if _, _, err := loadSemantics(tx, true); err != nil {
			return err
		}
		var err error
		record, err = lockDefinition(tx, id, lock)
		if err != nil {
			return err
		}
		var old versionRecord
		if err := tx.Where("definition_id = ? AND number = ?", id, number).First(&old).Error; err != nil {
			return normalizeError(err)
		}
		var config openapi.Config
		var contract openapi.Contract
		semantics := map[string]openapi.SemanticField{}
		if err := json.Unmarshal(old.RawConfigJSON, &config); err != nil {
			return err
		}
		if err := json.Unmarshal(old.ContractJSON, &contract); err != nil {
			return err
		}
		if err := json.Unmarshal(old.SemanticsJSON, &semantics); err != nil {
			return err
		}
		if config.SourceID == tmallOrdersSourceID {
			config = upgradeTmallConfig(config, openapi.DefaultConfig(s.sources[config.SourceID]), false)
			contract, err = s.compile(config, record.Code, semantics)
			if err != nil {
				return err
			}
			old.RawConfigJSON, err = json.Marshal(config)
			if err != nil {
				return err
			}
		}
		record.DraftJSON = old.RawConfigJSON
		if record.Origin == "NATIVE" {
			record.LegacyManaged = true
		}
		if err := appendVersion(tx, &record, config, contract, semantics); err != nil {
			return err
		}
		return audit(tx, actor, "rollback", definitionTarget(id))
	})
	if err != nil {
		return Definition{}, err
	}
	return definitionDTO(record)
}

func (s *Service) SetStatus(ctx context.Context, actor, id uint, lock uint64, enabled bool) (Definition, error) {
	var record definitionRecord
	err := s.transaction(ctx, func(tx *gorm.DB) error {
		var err error
		record, err = lockDefinition(tx, id, lock)
		if err != nil {
			return err
		}
		if enabled && record.PublishedVersion == 0 {
			return fmt.Errorf("%w: 请先发布接口", ErrInvalid)
		}
		record.Status = "DISABLED"
		if enabled {
			record.Status = "ACTIVE"
		}
		record.LockVersion++
		if err := tx.Save(&record).Error; err != nil {
			return err
		}
		return audit(tx, actor, "status", definitionTarget(id))
	})
	if err != nil {
		return Definition{}, err
	}
	return definitionDTO(record)
}
