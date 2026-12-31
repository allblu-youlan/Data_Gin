package model

import "time"

const (
	NoticeReceived  = "NOTICE_RECEIVED"
	NoticeFinance   = "FINANCE_NOTICE"
	NoticeLogistics = "LOGISTICS_NOTICE"

	NoticeMatched           = "MATCHED"
	NoticeUnmatched         = "UNMATCHED"
	NoticeTargetUnavailable = "TARGET_UNAVAILABLE"
)

func ValidNoticeType(kind string) bool {
	return kind == NoticeReceived || kind == NoticeFinance || kind == NoticeLogistics
}

type NoticeDevice struct {
	BaseModel
	Name           string     `gorm:"size:128;not null" json:"name"`
	AccountID      uint       `gorm:"uniqueIndex;not null" json:"accountId"`
	EventTypes     []string   `gorm:"type:json;serializer:json;not null" json:"eventTypes"`
	Enabled        bool       `gorm:"not null" json:"enabled"`
	LastReportedAt *time.Time `gorm:"type:datetime(3)" json:"lastReportedAt"`
	LockVersion    uint64     `gorm:"not null;default:1" json:"lockVersion"`
	CreatedBy      uint       `gorm:"not null" json:"createdBy"`
	UpdatedBy      uint       `gorm:"not null" json:"updatedBy"`
	CreatedAt      time.Time  `gorm:"type:datetime(3);not null" json:"createdAt"`
	UpdatedAt      time.Time  `gorm:"type:datetime(3);not null" json:"updatedAt"`
}

func (NoticeDevice) TableName() string { return "notice_devices" }

func (d NoticeDevice) Allows(kind string) bool {
	if !ValidNoticeType(kind) {
		return false
	}
	for _, allowed := range d.EventTypes {
		if kind == allowed {
			return true
		}
	}
	return false
}

type NoticeRule struct {
	BaseModel
	Name        string    `gorm:"size:128;not null" json:"name"`
	DeviceID    uint      `gorm:"not null;index:idx_notice_scope" json:"deviceId"` // 0 denotes all devices.
	EventType   string    `gorm:"size:32;not null;index:idx_notice_scope" json:"eventType"`
	Priority    int       `gorm:"not null" json:"priority"`
	IsDefault   bool      `gorm:"not null" json:"isDefault"`
	TargetID    uint      `gorm:"not null;index" json:"targetId"`
	Enabled     bool      `gorm:"not null;index:idx_notice_scope" json:"enabled"`
	LockVersion uint64    `gorm:"not null;default:1" json:"lockVersion"`
	CreatedBy   uint      `gorm:"not null" json:"createdBy"`
	UpdatedBy   uint      `gorm:"not null" json:"updatedBy"`
	CreatedAt   time.Time `gorm:"type:datetime(3);not null" json:"createdAt"`
	UpdatedAt   time.Time `gorm:"type:datetime(3);not null" json:"updatedAt"`
}

func (NoticeRule) TableName() string { return "notice_rules" }

// NoticeEvent stores routing evidence only. NULL source IDs deliberately do
// not collide, even when two reports arrive in the same millisecond.
type NoticeEvent struct {
	BaseModel
	EventID       string    `gorm:"type:char(36);uniqueIndex;not null" json:"eventId"`
	DeviceID      uint      `gorm:"not null;index:idx_notice_device_time;uniqueIndex:uk_notice_source" json:"deviceId"`
	DeviceName    string    `gorm:"size:128;not null" json:"deviceName"`
	SourceEventID *string   `gorm:"type:char(36);uniqueIndex:uk_notice_source" json:"-"`
	EventType     string    `gorm:"size:32;not null" json:"eventType"`
	AcceptedAt    time.Time `gorm:"type:datetime(3);not null;index:idx_notice_device_time;index" json:"acceptedAt"`
	MatchStatus   string    `gorm:"size:32;not null" json:"matchStatus"`
	RuleID        uint      `gorm:"not null" json:"ruleId"`
	RuleName      string    `gorm:"size:128;not null" json:"ruleName"`
	RuleVersion   uint64    `gorm:"not null" json:"ruleVersion"`
	TargetID      uint      `gorm:"not null" json:"targetId"`
	TargetName    string    `gorm:"size:128;not null" json:"targetName"`
	RunID         *uint     `gorm:"index" json:"runId"`
	ErrorCode     string    `gorm:"size:64;not null" json:"errorCode"`
}

func (NoticeEvent) TableName() string { return "notice_events" }
