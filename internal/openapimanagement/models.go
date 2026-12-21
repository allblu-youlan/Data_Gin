package openapimanagement

import "time"

type definitionRecord struct {
	Origin           string  `gorm:"size:16;not null;default:'CUSTOM';index"`
	SourceID         string  `gorm:"size:96;not null;default:''"`
	SourcePermission string  `gorm:"size:128;not null;default:''"`
	NativeSourceID   *string `gorm:"size:96;uniqueIndex"`
	NativePath       string  `gorm:"size:255;not null;default:''"`
	LegacyManaged    bool    `gorm:"not null;default:false"`
	ID               uint    `gorm:"primaryKey"`
	Code             string  `gorm:"size:64;not null;uniqueIndex"`
	LockVersion      uint64  `gorm:"not null"`
	DraftJSON        []byte  `gorm:"type:longtext;not null"`
	PublishedVersion uint64  `gorm:"not null"`
	PublishedTitle   string  `gorm:"size:200;not null;default:''"`
	LatestVersion    uint64  `gorm:"not null"`
	Status           string  `gorm:"size:16;not null;index"`
	CreatedAt        time.Time
	UpdatedAt        time.Time
}

func (definitionRecord) TableName() string { return "open_api_definitions" }

type versionRecord struct {
	ID            uint   `gorm:"primaryKey"`
	DefinitionID  uint   `gorm:"not null;uniqueIndex:idx_open_api_version"`
	Number        uint64 `gorm:"not null;uniqueIndex:idx_open_api_version"`
	Title         string `gorm:"size:200;not null"`
	RawConfigJSON []byte `gorm:"type:longtext;not null"`
	ContractJSON  []byte `gorm:"type:longtext;not null"`
	SemanticsJSON []byte `gorm:"type:longtext;not null"`
	Word          []byte `gorm:"type:longblob;not null"`
	OpenAPI       []byte `gorm:"type:longblob;not null"`
	CreatedAt     time.Time
}

func (versionRecord) TableName() string { return "open_api_versions" }

type semanticRecord struct {
	Code        string `gorm:"primaryKey;size:64"`
	Name        string `gorm:"size:64;not null"`
	Description string `gorm:"type:text;not null"`
	LockVersion uint64 `gorm:"not null"`
	CreatedAt   time.Time
	UpdatedAt   time.Time
}

func (semanticRecord) TableName() string { return "open_api_semantics" }

type grantRecord struct {
	DefinitionID uint       `gorm:"primaryKey"`
	AccountID    uint       `gorm:"primaryKey;index"`
	ExpiresAt    *time.Time `gorm:"type:datetime(3)"`
	CreatedAt    time.Time
}

func (grantRecord) TableName() string { return "open_api_grants" }

type auditRecord struct {
	ID        uint   `gorm:"primaryKey"`
	ActorID   uint   `gorm:"not null;index"`
	Action    string `gorm:"size:64;not null"`
	Target    string `gorm:"size:128;not null;index"`
	CreatedAt time.Time
}

func (auditRecord) TableName() string { return "open_api_audits" }

// Models returns the models to include in the application's existing migration.
func Models() []interface{} {
	return []interface{}{&definitionRecord{}, &versionRecord{}, &semanticRecord{}, &grantRecord{}, &auditRecord{}}
}
