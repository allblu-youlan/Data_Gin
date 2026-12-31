//go:build integration

package data_svc

import (
	"context"
	"encoding/json"
	"errors"
	"net"
	"os"
	"strings"
	"testing"
	"time"

	"gin-biz-web-api/model"

	driver "github.com/go-sql-driver/mysql"
	"github.com/google/uuid"
	"gorm.io/driver/mysql"
	"gorm.io/gorm"
	"gorm.io/gorm/logger"
)

func noticeManagementDB(t *testing.T) *gorm.DB {
	t.Helper()
	dsn := os.Getenv("NOTICE_MANAGEMENT_TEST_DSN")
	if dsn == "" {
		t.Skip("set NOTICE_MANAGEMENT_TEST_DSN for isolated management tests")
	}
	cfg, err := driver.ParseDSN(dsn)
	if err != nil {
		t.Fatal("invalid management DSN")
	}
	host, _, err := net.SplitHostPort(cfg.Addr)
	if err != nil || cfg.Net != "tcp" || host != "127.0.0.1" || cfg.DBName != "notice_management_test" {
		t.Fatal("requires loopback notice_management_test database")
	}
	cfg.ParseTime = true
	db, err := gorm.Open(mysql.Open(cfg.FormatDSN()), &gorm.Config{Logger: logger.Default.LogMode(logger.Silent)})
	if err != nil {
		t.Fatal(err)
	}
	pool, err := db.DB()
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = pool.Close() })
	if err := db.AutoMigrate(&model.User{}, &model.MallWeatherUserPermission{}, &model.AuthAudit{}, &model.OpenAPICredential{},
		&model.OfficePushTarget{}, &model.OfficeMessage{}, &model.OfficePushRun{}, &model.NoticeDevice{}, &model.NoticeRule{}, &model.NoticeEvent{}); err != nil {
		t.Fatal(err)
	}
	tx := db.Begin()
	if tx.Error != nil {
		t.Fatal(tx.Error)
	}
	t.Cleanup(func() {
		if err := tx.Rollback().Error; err != nil {
			t.Error(err)
		}
	})
	return tx
}

func TestNoticeManagementMySQLBindingPreviewAndHistory(t *testing.T) {
	tx := noticeManagementDB(t)
	ctx := context.Background()
	service := &NoticeManagementService{OfficeMessageService: newOfficeMessageService(tx, officeFeishuBotConfig{appID: "cli_test", configured: true})}
	create := func(value any) {
		t.Helper()
		if err := tx.Create(value).Error; err != nil {
			t.Fatal(err)
		}
	}
	user := model.User{Account: uuid.NewString(), Nickname: "测试上报账号", AccountType: model.AccountTypeOpenAPI, Status: model.AccountStatusActive}
	create(&user)
	const actor = 11
	input := NoticeDeviceInput{Name: "专机 01", AccountID: user.ID, Enabled: true}
	if _, err := service.SaveDevice(ctx, actor, 0, input); !errors.Is(err, ErrNoticeForbidden) {
		t.Fatalf("ungranted user: %v", err)
	}
	create(&model.MallWeatherUserPermission{UserID: user.ID, Permission: model.PermissionNoticeReport})
	create(&model.OpenAPICredential{UserID: user.ID, TokenHash: strings.Repeat("a", 64), Status: model.OpenAPICredentialStatusActive, IssuedAt: time.Now().UTC()})
	device, err := service.SaveDevice(ctx, actor, 0, input)
	if err != nil || device.AccountName != user.Nickname || device.LockVersion != 1 {
		t.Fatalf("device=%+v, %v", device, err)
	}
	if _, err := service.SaveDevice(ctx, actor, 0, input); !errors.Is(err, ErrNoticeConflict) {
		t.Fatalf("account rebound: %v", err)
	}
	input.ExpectedLockVersion = 1
	input.EventTypes = []string{model.NoticeReceived, model.NoticeLogistics}
	updated, err := service.SaveDevice(ctx, actor, device.ID, input)
	if err != nil || updated.LockVersion != 2 || len(updated.EventTypes) != 2 {
		t.Fatalf("device update=%+v, %v", updated, err)
	}
	if _, err := service.SaveDevice(ctx, actor, device.ID, input); !errors.Is(err, ErrNoticeConflict) {
		t.Fatalf("stale device write: %v", err)
	}
	msg := model.OfficeMessage{Name: "提醒", SourceType: model.OfficeMessageSourceEdited, Enabled: true, Content: "请查看专机"}
	create(&msg)
	target := model.OfficePushTarget{Name: "值班组 A", MessageID: msg.ID, Channel: model.OfficePushChannelFeishu, Enabled: true, ReceiveIDType: "chat_id", ReceiveID: "test_group"}
	create(&target)
	create(&model.OfficePushTarget{Name: "非飞书", MessageID: msg.ID, Channel: model.OfficePushChannelWebDAV, Enabled: true})
	create(&model.OfficePushTarget{Name: "旧机器人", MessageID: msg.ID, Channel: model.OfficePushChannelFeishu, Enabled: true, ReceiveIDType: "chat_id", ReceiveID: "test_group", BotAppID: "cli_retired"})
	options, err := service.Options(ctx)
	if err != nil || len(options.Accounts) != 1 || len(options.Targets) != 1 || options.Targets[0].ID != target.ID {
		t.Fatalf("invalid options: %+v, %v", options, err)
	}
	var global uint
	// Scope wins over priority. Within a scope, the oldest tied rule wins.
	candidates := []NoticeRuleInput{
		{Name: "全局兜底", DeviceID: &global, IsDefault: true, TargetID: target.ID, Enabled: true},
		{Name: "设备兜底", DeviceID: &device.ID, IsDefault: true, Priority: 500, TargetID: target.ID, Enabled: true},
		{Name: "全局匹配", DeviceID: &global, EventType: model.NoticeReceived, TargetID: target.ID, Enabled: true},
		{Name: "设备匹配", DeviceID: &device.ID, EventType: model.NoticeReceived, Priority: 500, TargetID: target.ID, Enabled: true},
		{Name: "同优先级", DeviceID: &device.ID, EventType: model.NoticeReceived, Priority: 500, TargetID: target.ID, Enabled: true},
		{Name: "优先规则", DeviceID: &device.ID, EventType: model.NoticeReceived, Priority: 100, TargetID: target.ID, Enabled: true},
	}
	ids := make([]uint, len(candidates))
	for i, rule := range candidates {
		saved, err := service.SaveRule(ctx, actor, 0, rule)
		if err != nil || saved.TargetName != target.Name {
			t.Fatalf("save rule %d: %+v %v", i, saved, err)
		}
		ids[i] = saved.ID
	}
	if _, err := service.Preview(ctx, device.ID, model.NoticeFinance); !errors.Is(err, ErrNoticeForbidden) {
		t.Fatalf("unauthorized category preview: %v", err)
	}
	if err := tx.Model(&target).Update("bot_app_id", "cli_retired").Error; err != nil {
		t.Fatal(err)
	}
	if preview, err := service.Preview(ctx, device.ID, model.NoticeReceived); err != nil || preview.MatchStatus != model.NoticeTargetUnavailable {
		t.Fatalf("retired bot: %+v %v", preview, err)
	}
	if err := tx.Model(&target).Update("bot_app_id", "cli_test").Error; err != nil {
		t.Fatal(err)
	}
	if err := tx.Model(&target).Update("enabled", false).Error; err != nil {
		t.Fatal(err)
	}
	preview, err := service.Preview(ctx, device.ID, model.NoticeReceived)
	if err != nil || preview.MatchStatus != model.NoticeTargetUnavailable || preview.RuleID != ids[5] {
		t.Fatalf("disabled target: %+v %v", preview, err)
	}
	if _, err := service.SaveRule(ctx, actor, 0, candidates[0]); !errors.Is(err, ErrNoticeInvalid) {
		t.Fatalf("disabled target saved: %v", err)
	}
	if err := tx.Model(&target).Update("enabled", true).Error; err != nil {
		t.Fatal(err)
	}
	if err := tx.Model(&msg).Update("source_type", model.OfficeMessageSourceOracleQuery).Error; err != nil {
		t.Fatal(err)
	}
	preview, err = service.Preview(ctx, device.ID, model.NoticeReceived)
	if err != nil || preview.MatchStatus != model.NoticeTargetUnavailable {
		t.Fatalf("non-text target: %+v %v", preview, err)
	}
	if err := tx.Model(&msg).Update("source_type", model.OfficeMessageSourceEdited).Error; err != nil {
		t.Fatal(err)
	}
	for _, index := range []int{5, 3, 4, 2, 1, 0} {
		preview, err := service.Preview(ctx, device.ID, model.NoticeReceived)
		if err != nil || preview.RuleID != ids[index] || preview.MatchStatus != model.NoticeMatched || preview.RuleVersion != 1 {
			t.Fatalf("expected %d, got %+v %v", index, preview, err)
		}
		disabled := candidates[index]
		disabled.Enabled = false
		disabled.ExpectedLockVersion = 1
		if _, err := service.SaveRule(ctx, actor, ids[index], disabled); err != nil {
			t.Fatal(err)
		}
		if _, err := service.SaveRule(ctx, actor, ids[index], disabled); !errors.Is(err, ErrNoticeConflict) {
			t.Fatalf("stale rule write: %v", err)
		}
	}
	preview, err = service.Preview(ctx, device.ID, model.NoticeReceived)
	if err != nil || preview.MatchStatus != model.NoticeUnmatched {
		t.Fatalf("unmatched: %+v %v", preview, err)
	}
	for _, table := range []any{&model.NoticeEvent{}, &model.OfficePushRun{}} {
		var count int64
		if err := tx.Model(table).Count(&count).Error; err != nil || count != 0 {
			t.Fatalf("preview wrote %T: %d %v", table, count, err)
		}
	}
	var audits int64
	if err := tx.Model(&model.AuthAudit{}).Where("actor_user_id = ?", actor).Count(&audits).Error; err != nil || audits != 14 {
		t.Fatalf("audits = %d, %v", audits, err)
	}
	devices, err := service.Devices(ctx)
	if err != nil || len(devices) != 1 || devices[0].LastReportedAt != nil || len(devices[0].EventTypes) != 2 {
		t.Fatalf("preview modified device or invalid list: %+v %v", devices, err)
	}
	rules, err := service.Rules(ctx)
	if err != nil || len(rules) != len(ids) || rules[0].Enabled {
		t.Fatalf("invalid rules: %+v %v", rules, err)
	}
	if err := tx.Model(&model.OpenAPICredential{}).Where("user_id = ?", user.ID).Update("status", model.OpenAPICredentialStatusRevoked).Error; err != nil {
		t.Fatal(err)
	}
	if _, err := service.Preview(ctx, device.ID, model.NoticeReceived); !errors.Is(err, ErrNoticeForbidden) {
		t.Fatalf("revoked account preview: %v", err)
	}
	input.ExpectedLockVersion = 2
	input.Enabled = false
	if saved, err := service.SaveDevice(ctx, actor, device.ID, input); err != nil || saved.Enabled {
		t.Fatalf("disable revoked account: %+v %v", saved, err)
	}
	run := model.OfficePushRun{RunUUID: uuid.NewString(), Status: model.OfficePushRunStatusUnknown, AttemptCount: 2, ErrorCode: "FEISHU_MESSAGE_FAILED", ErrorMessageSafe: "synthetic_marker"}
	create(&run)
	at := time.Now().UTC().Truncate(time.Second)
	source := uuid.NewString()
	event := model.NoticeEvent{EventID: uuid.NewString(), SourceEventID: &source, DeviceID: device.ID, DeviceName: "原设备", AcceptedAt: at, EventType: model.NoticeReceived, MatchStatus: model.NoticeMatched, RuleID: ids[5], RuleName: "原规则", RuleVersion: 1, RunID: &run.ID, TargetName: "原目标"}
	create(&event)
	create(&model.NoticeEvent{EventID: uuid.NewString(), DeviceID: device.ID, AcceptedAt: at, EventType: model.NoticeLogistics, MatchStatus: model.NoticeUnmatched})
	page, err := service.Events(ctx, NoticeEventQuery{Page: 1, PageSize: 20, StartAt: at, EndAt: at, DeviceID: device.ID, EventType: model.NoticeReceived, MatchStatus: model.NoticeMatched, PushStatus: model.OfficePushRunStatusUnknown})
	if err != nil || page.Total != 1 || len(page.Items) != 1 || page.Items[0].ID != event.ID {
		t.Fatalf("page=%+v, err=%v", page, err)
	}
	unmatched, err := service.Events(ctx, NoticeEventQuery{Page: 1, PageSize: 20, MatchStatus: model.NoticeUnmatched})
	if err != nil || len(unmatched.Items) != 1 || unmatched.Items[0].RunID != nil || unmatched.Items[0].PushStatus != "" || unmatched.Items[0].ErrorMessage == "" {
		t.Fatalf("unmatched = %+v %v", unmatched, err)
	}
	detail, err := service.Event(ctx, event.ID)
	if err != nil || detail.AttemptCount != 2 || detail.DeviceName != "原设备" || detail.RuleName != "原规则" || detail.TargetName != "原目标" || detail.ErrorMessage == "" {
		t.Fatalf("detail=%+v, err=%v", detail, err)
	}
	raw, err := json.Marshal(detail)
	if err != nil || strings.Contains(string(raw), source) || strings.Contains(string(raw), "synthetic_marker") {
		t.Fatal("unsafe event detail")
	}
	if err := tx.Model(&run).Updates(map[string]any{"status": model.OfficePushRunStatusSucceeded, "error_code": ""}).Error; err != nil {
		t.Fatal(err)
	}
	detail, err = service.Event(ctx, event.ID)
	if err != nil || detail.PushStatus != model.OfficePushRunStatusSucceeded || detail.ErrorMessage != "" {
		t.Fatalf("stale status %+v, %v", detail, err)
	}
}
