//go:build integration

package data_svc

import (
	"context"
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

func noticeIngestDB(t *testing.T) *gorm.DB {
	t.Helper()
	dsn := os.Getenv("NOTICE_INGEST_TEST_DSN")
	if dsn == "" {
		t.Skip("requires isolated MySQL NOTICE_INGEST_TEST_DSN")
	}
	cfg, err := driver.ParseDSN(dsn)
	if err != nil {
		t.Fatal("invalid test DSN")
	}
	host, _, err := net.SplitHostPort(cfg.Addr)
	if err != nil || host != "127.0.0.1" || cfg.Net != "tcp" || cfg.DBName != "notice_ingest_test" {
		t.Fatal("requires loopback notice_ingest_test")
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
	t.Cleanup(func() { pool.Close() })
	return db
}

func TestNoticeIngestConcurrentReplayAndRollback(t *testing.T) {
	db := noticeIngestDB(t)
	tables := []any{&model.User{}, &model.OpenAPICredential{}, &model.MallWeatherUserPermission{}, &model.NoticeDevice{}, &model.NoticeRule{}, &model.NoticeEvent{}, &model.OfficeMessage{}, &model.OfficePushTarget{}, &model.OfficePushRun{}, &model.AsyncJobOutbox{}}
	if err := db.AutoMigrate(tables...); err != nil {
		t.Fatal(err)
	}
	ctx := context.Background()
	bot := officeFeishuBotConfig{appID: "cli_unit", configured: true}
	first, second := newOfficeMessageService(db, bot), newOfficeMessageService(noticeIngestDB(t), bot)
	create := func(obj any) {
		t.Helper()
		if err := db.Create(obj).Error; err != nil {
			t.Fatal(err)
		}
	}
	user := model.User{Account: uuid.NewString(), AccountType: model.AccountTypeOpenAPI}
	create(&user)
	create(&model.OpenAPICredential{UserID: user.ID, Status: model.OpenAPICredentialStatusActive, TokenHash: uuid.NewString(), IssuedAt: time.Now()})
	create(&model.MallWeatherUserPermission{UserID: user.ID, Permission: model.PermissionNoticeReport})
	device := model.NoticeDevice{Name: "专机", AccountID: user.ID, Enabled: true, EventTypes: []string{model.NoticeReceived, model.NoticeFinance}}
	create(&device)
	msg := model.OfficeMessage{Name: "提醒", SourceType: model.OfficeMessageSourceEdited, Content: "请在专机查看通知"}
	create(&msg)
	target := model.OfficePushTarget{Name: "值班组", MessageID: msg.ID, ReceiveIDType: "chat_id", ReceiveID: "synthetic_group"}
	create(&target)
	rule := model.NoticeRule{Name: "设备规则", DeviceID: device.ID, TargetID: target.ID, EventType: model.NoticeReceived, Enabled: true}
	create(&rule)
	assertCounts := func(events, runs int64) {
		t.Helper()
		var n int64
		for _, v := range []struct {
			q    *gorm.DB
			want int64
		}{
			{db.Model(&model.NoticeEvent{}).Where("device_id = ?", device.ID), events},
			{db.Model(&model.OfficePushRun{}).Where("requested_by = ?", user.ID), runs},
			{db.Model(&model.AsyncJobOutbox{}).Where("task_key IN (SELECT CONCAT('office:push:',run_uuid) FROM office_push_runs WHERE requested_by = ?)", user.ID), runs},
		} {
			if err := v.q.Count(&n).Error; err != nil || n != v.want {
				t.Fatalf("count %d want %d, error %v", n, v.want, err)
			}
		}
	}
	// Fail the last insert after the run and outbox have been prepared.
	if err := db.Callback().Create().Before("gorm:create").Register("notice:fail", func(tx *gorm.DB) {
		if tx.Statement.Table == "notice_events" {
			tx.AddError(errors.New("synthetic write failure"))
		}
	}); err != nil {
		t.Fatal(err)
	}
	if _, err := first.AcceptNotice(ctx, user.ID, model.NoticeReceived, ""); err == nil {
		t.Fatal("write failure acknowledged")
	}
	if err := db.Callback().Create().Remove("notice:fail"); err != nil {
		t.Fatal(err)
	}
	assertCounts(0, 0)
	if err := db.First(&device, device.ID).Error; err != nil || device.LastReportedAt != nil {
		t.Fatal("last report not rolled back")
	}
	source := uuid.NewString()
	type result struct {
		event model.NoticeEvent
		err   error
	}
	results := make(chan result, 2)
	ready := make(chan struct{})
	for _, svc := range []*OfficeMessageService{first, second} {
		go func() {
			<-ready
			event, err := svc.AcceptNotice(ctx, user.ID, model.NoticeReceived, source)
			results <- result{event, err}
		}()
	}
	close(ready)
	a, b := <-results, <-results
	if a.err != nil || b.err != nil || a.event.EventID == "" || a.event.EventID != b.event.EventID || a.event.RunID == nil {
		t.Fatalf("concurrent replay: %v, %v", a.err, b.err)
	}
	assertCounts(1, 1)
	if _, err := first.AcceptNotice(ctx, user.ID, model.NoticeFinance, strings.ToUpper(source)); !errors.Is(err, ErrNoticeConflict) {
		t.Fatalf("type mismatch: %v", err)
	}
	for range 2 {
		if _, err := first.AcceptNotice(ctx, user.ID, model.NoticeReceived, ""); err != nil {
			t.Fatal(err)
		}
	}
	assertCounts(3, 3)
	if _, err := first.AcceptNotice(ctx, user.ID, model.NoticeLogistics, ""); !errors.Is(err, ErrNoticeForbidden) {
		t.Fatal("category allowed")
	}
	if err := db.Model(&target).Update("enabled", false).Error; err != nil {
		t.Fatal(err)
	}
	if event, err := second.AcceptNotice(ctx, user.ID, model.NoticeReceived, ""); err != nil || event.MatchStatus != model.NoticeTargetUnavailable || event.RunID != nil {
		t.Fatalf("unavailable target: %v", err)
	}
	if event, err := second.AcceptNotice(ctx, user.ID, model.NoticeFinance, ""); err != nil || event.MatchStatus != model.NoticeUnmatched || event.RunID != nil {
		t.Fatalf("unmatched: %v", err)
	}
	if err := db.Model(&device).Update("enabled", false).Error; err != nil {
		t.Fatal(err)
	}
	if _, err := second.AcceptNotice(ctx, user.ID, model.NoticeReceived, ""); !errors.Is(err, ErrNoticeForbidden) {
		t.Fatal("disabled device allowed")
	}
	assertCounts(5, 3)
	if err := db.First(&device, device.ID).Error; err != nil || device.LastReportedAt == nil {
		t.Fatal("missing last report")
	}
}

func TestNoticeMaintenancePreservesActiveWork(t *testing.T) {
	db := noticeIngestDB(t)
	if err := db.AutoMigrate(&model.NoticeEvent{}, &model.OfficePushRun{}); err != nil {
		t.Fatal(err)
	}
	tx := db.Begin()
	defer tx.Rollback()
	now := time.Now().UTC().Truncate(time.Second)
	old := now.AddDate(0, 0, -91)
	expired, active := now.Add(-time.Minute), now.Add(time.Minute)
	addRun := func(status, trigger string, lease *time.Time) uint {
		t.Helper()
		run := model.OfficePushRun{RunUUID: uuid.NewString(), Status: status, TriggerType: trigger, LeaseExpiresAt: lease}
		if err := tx.Create(&run).Error; err != nil {
			t.Fatal(err)
		}
		return run.ID
	}
	stale := addRun("RUNNING", "DEVICE_EVENT", &expired)
	running := addRun("RUNNING", "DEVICE_EVENT", &active)
	manual := addRun("RUNNING", "MANUAL", &expired)
	done := addRun("SUCCEEDED", "DEVICE_EVENT", nil)
	queued := addRun("QUEUED", "DEVICE_EVENT", nil)
	var rows []model.NoticeEvent
	for _, r := range []struct {
		id *uint
		at time.Time
	}{{nil, old}, {&done, old}, {&queued, old}, {&running, old}, {&stale, now}, {nil, now}} {
		event := model.NoticeEvent{EventID: uuid.NewString(), AcceptedAt: r.at, RunID: r.id}
		if err := tx.Create(&event).Error; err != nil {
			t.Fatal(err)
		}
		rows = append(rows, event)
	}
	for range 2 {
		if err := maintainNotices(t.Context(), tx, now, 90); err != nil {
			t.Fatal(err)
		}
	}
	for i, r := range rows {
		var count int64
		if err := tx.Model(&model.NoticeEvent{}).Where("id = ?", r.ID).Count(&count).Error; err != nil || (count == 1) != (i >= 2) {
			t.Fatalf("retention case %d count %d err %v", i, count, err)
		}
	}
	for id, status := range map[uint]string{stale: "UNKNOWN", running: "RUNNING", manual: "RUNNING", queued: "QUEUED", done: "SUCCEEDED"} {
		var run model.OfficePushRun
		if err := tx.Take(&run, id).Error; err != nil || run.Status != status {
			t.Fatalf("run %d: got %s want %s err %v", id, run.Status, status, err)
		}
	}
}
