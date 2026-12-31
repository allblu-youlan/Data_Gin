package data_svc

import (
	"context"
	"time"

	"gin-biz-web-api/model"

	"gorm.io/gorm"
)

type NoticeEventQuery struct {
	Page, PageSize                     int
	DeviceID                           uint
	EventType, MatchStatus, PushStatus string
	StartAt, EndAt                     time.Time
}

func (q NoticeEventQuery) valid() bool {
	if q.Page < 1 || q.PageSize < 1 || q.PageSize > 100 || (q.EventType != "" && !model.ValidNoticeType(q.EventType)) ||
		(!q.EndAt.IsZero() && q.StartAt.After(q.EndAt)) {
		return false
	}
	switch q.MatchStatus {
	case "", model.NoticeMatched, model.NoticeUnmatched, model.NoticeTargetUnavailable:
	default:
		return false
	}
	switch q.PushStatus {
	case "", model.OfficePushRunStatusQueued, model.OfficePushRunStatusRunning, model.OfficePushRunStatusSucceeded,
		model.OfficePushRunStatusFailed, model.OfficePushRunStatusUnknown:
		return true
	default:
		return false
	}
}

type NoticeEventView struct {
	model.NoticeEvent
	PushStatus   string     `json:"pushStatus"`
	AttemptCount int        `json:"attemptCount"`
	StartedAt    *time.Time `json:"startedAt"`
	FinishedAt   *time.Time `json:"finishedAt"`
	ErrorMessage string     `json:"errorMessage" gorm:"-"`
}

type NoticeEventPage struct {
	Items    []NoticeEventView `json:"items"`
	Total    int64             `json:"total"`
	Page     int               `json:"page"`
	PageSize int               `json:"pageSize"`
}

// Use only immutable event aliases and the current state of the associated run.
// Do not fetch receiver details, task snapshots, source IDs or downstream error text.
const noticeEventColumns = `e.id, e.event_id, e.device_id, e.device_name, e.event_type, e.accepted_at,
    e.match_status, e.rule_id, e.rule_name, e.rule_version, e.target_id, e.target_name, e.run_id,
    COALESCE(r.error_code, e.error_code) AS error_code, r.status AS push_status,
    r.attempt_count, r.started_at, r.finished_at`

func noticeEvents(db *gorm.DB) *gorm.DB {
	return db.Table("notice_events AS e").Joins("LEFT JOIN office_push_runs AS r ON r.id = e.run_id")
}

func (s *NoticeManagementService) Events(ctx context.Context, q NoticeEventQuery) (NoticeEventPage, error) {
	page := NoticeEventPage{Page: q.Page, PageSize: q.PageSize}
	if !q.valid() {
		return page, ErrNoticeInvalid
	}
	db := noticeEvents(s.db.WithContext(ctx))
	if q.DeviceID != 0 {
		db = db.Where("e.device_id = ?", q.DeviceID)
	}
	if q.EventType != "" {
		db = db.Where("e.event_type = ?", q.EventType)
	}
	if q.MatchStatus != "" {
		db = db.Where("e.match_status = ?", q.MatchStatus)
	}
	if q.PushStatus != "" {
		db = db.Where("r.status = ?", q.PushStatus)
	}
	if !q.StartAt.IsZero() {
		db = db.Where("e.accepted_at >= ?", q.StartAt.UTC())
	}
	if !q.EndAt.IsZero() {
		db = db.Where("e.accepted_at <= ?", q.EndAt.UTC())
	}
	if err := db.Count(&page.Total).Error; err != nil {
		return page, err
	}
	if err := db.Select(noticeEventColumns).Order("e.accepted_at DESC, e.id DESC").
		Limit(q.PageSize).Offset((q.Page - 1) * q.PageSize).Find(&page.Items).Error; err != nil {
		return page, err
	}
	for i := range page.Items {
		page.Items[i].setSafeReason()
	}
	return page, nil
}

func (s *NoticeManagementService) Event(ctx context.Context, id uint) (NoticeEventView, error) {
	var event NoticeEventView
	err := noticeEvents(s.db.WithContext(ctx)).Select(noticeEventColumns).Where("e.id = ?", id).Take(&event).Error
	if err == nil {
		event.setSafeReason()
	}
	return event, err
}

func (e *NoticeEventView) setSafeReason() {
	if e.MatchStatus != model.NoticeMatched {
		e.ErrorCode, e.ErrorMessage = e.MatchStatus, noticeMatchReason(e.MatchStatus)
		return
	}
	if e.PushStatus == model.OfficePushRunStatusUnknown {
		e.ErrorCode, e.ErrorMessage = "DELIVERY_UNKNOWN", "投递结果待核实，请核对飞书记录，避免重复推送"
		return
	}
	switch e.ErrorCode {
	case "":
		if e.PushStatus == model.OfficePushRunStatusFailed {
			e.ErrorMessage = "飞书消息发送失败"
		}
	case "FEISHU_BOT_MISMATCH", "FEISHU_CONFIGURATION_INVALID":
		e.ErrorMessage = "飞书机器人配置已变更或不可用"
	case "FEISHU_MESSAGE_FAILED":
		e.ErrorMessage = "飞书消息发送失败"
	case "EXECUTION_SNAPSHOT_INVALID":
		e.ErrorMessage = "推送任务执行快照不可用"
	default:
		e.ErrorCode, e.ErrorMessage = "DELIVERY_FAILED", "飞书投递失败，请检查推送任务"
	}
}
