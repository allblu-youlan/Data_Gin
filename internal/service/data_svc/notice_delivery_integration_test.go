//go:build integration

package data_svc

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/http/httptest"
	"net/url"
	"os"
	"testing"
	"time"

	"gin-biz-web-api/connector/feishu"
	"gin-biz-web-api/internal/dao/data_dao"
	"gin-biz-web-api/internal/reportoracle"
	"gin-biz-web-api/job"
	"gin-biz-web-api/model"

	"github.com/go-redis/redis/v8"
	driver "github.com/go-sql-driver/mysql"
	"github.com/google/uuid"
	"github.com/hibiken/asynq"
	"gorm.io/driver/mysql"
	"gorm.io/gorm"
	"gorm.io/gorm/logger"
)

func noticeDeliveryDB(t *testing.T) *gorm.DB {
	t.Helper()
	dsn := os.Getenv("NOTICE_DELIVERY_TEST_DSN")
	if dsn == "" {
		t.Skip("set NOTICE_DELIVERY_TEST_DSN to run the isolated delivery test")
	}
	cfg, err := driver.ParseDSN(dsn)
	if err != nil {
		t.Fatal("invalid delivery test DSN")
	}
	host, _, err := net.SplitHostPort(cfg.Addr)
	if err != nil || cfg.Net != "tcp" || host != "127.0.0.1" || cfg.DBName != "notice_delivery_test" {
		t.Fatal("requires loopback notice_delivery_test database")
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
	if err := db.AutoMigrate(&model.User{}, &model.MallWeatherUserPermission{}, &model.OpenAPICredential{}, &model.AuthAudit{},
		&model.NoticeDevice{}, &model.NoticeRule{}, &model.NoticeEvent{}, &model.OfficeMessage{}, &model.OfficePushTarget{},
		&model.OfficePushRun{}, &model.AsyncJobOutbox{}); err != nil {
		t.Fatal(err)
	}
	return db
}

// Exercise the production Feishu client with a closed transport: every request,
// including bot authentication, can only reach the local receiver.
type noticeLoopback struct {
	server    *url.URL
	transport *http.Transport
}

func (l noticeLoopback) RoundTrip(req *http.Request) (*http.Response, error) {
	local := req.Clone(req.Context())
	local.URL.Host, local.URL.Scheme, local.Host = l.server.Host, l.server.Scheme, l.server.Host
	resp, err := l.transport.RoundTrip(local)
	if err == nil && resp.StatusCode == http.StatusRequestTimeout {
		// The receiver saw the POST but its reply never reached the sender.
		_ = resp.Body.Close()
		return nil, context.DeadlineExceeded
	}
	return resp, err
}

type noticeMessage struct {
	Recipient string `json:"receive_id"`
	Type      string `json:"msg_type"`
	Content   string `json:"content"`
	UUID      string `json:"uuid"`
}

func noticeTestBot(t *testing.T, appID string, requests chan<- noticeMessage, replies <-chan int) *feishu.BotClient {
	t.Helper()
	receiver := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == "/open-apis/auth/v3/tenant_access_token/internal" {
			_, _ = fmt.Fprintf(w, `{"code":0,"tenant_access_token":%q,"expire":7200}`, uuid.NewString())
			return
		}
		if r.Method != "POST" || r.URL.Path != "/open-apis/im/v1/messages" || r.URL.Query().Get("receive_id_type") != "chat_id" {
			t.Error("unexpected Feishu operation")
			w.WriteHeader(http.StatusBadRequest)
			return
		}
		var message noticeMessage
		decoder := json.NewDecoder(r.Body)
		decoder.DisallowUnknownFields()
		if err := decoder.Decode(&message); err != nil {
			t.Error("invalid message envelope")
			w.WriteHeader(http.StatusBadRequest)
			return
		}
		requests <- message
		select {
		case status := <-replies:
			w.WriteHeader(status)
		default:
			t.Error("unexpected duplicate delivery")
			w.WriteHeader(http.StatusBadRequest)
		}
		_, _ = io.WriteString(w, `{"code":0,"data":{"message_id":"local_message"}}`)
	}))
	t.Cleanup(receiver.Close)
	endpoint, err := url.Parse(receiver.URL)
	if err != nil {
		t.Fatal(err)
	}
	transport := &http.Transport{}
	t.Cleanup(transport.CloseIdleConnections)
	client := &http.Client{Transport: noticeLoopback{server: endpoint, transport: transport}, Timeout: 3 * time.Second}
	// A cache miss followed by a successful SET, entirely within the process.
	cache := redis.NewClient(&redis.Options{Dialer: func(context.Context, string, string) (net.Conn, error) {
		local, peer := net.Pipe()
		go func() {
			defer peer.Close()
			buf := make([]byte, 4096)
			for _, reply := range []string{"$-1\r\n", "+OK\r\n"} {
				if _, err := peer.Read(buf); err != nil {
					return
				}
				if _, err := io.WriteString(peer, reply); err != nil {
					return
				}
			}
		}()
		return local, nil
	}})
	t.Cleanup(func() { _ = cache.Close() })
	tokens, err := feishu.NewTenantTokenProvider(appID, uuid.NewString(), client, cache)
	if err != nil {
		t.Fatal(err)
	}
	bot, err := feishu.NewBotClient(tokens, client)
	if err != nil {
		t.Fatal(err)
	}
	return bot
}

type noticeQueue struct {
	unavailable bool
	runs        []uint
}

func (q *noticeQueue) Publish(_ context.Context, task *asynq.Task, options job.TaskPublishOptions) error {
	if q.unavailable {
		return errors.New("simulated queue outage")
	}
	payload, err := job.DecodeOfficePushTaskPayload(task.Payload())
	if err != nil || options.Queue != "delivery" || options.MaxRetry != 3 || task.Type() != job.TypeOfficePush {
		return errors.New("unexpected delivery task")
	}
	q.runs = append(q.runs, payload.RunID)
	return nil
}

func TestNoticeDeliverySwitchAndRecovery(t *testing.T) {
	ctx, cancel := context.WithTimeout(t.Context(), time.Minute)
	defer cancel()
	db := noticeDeliveryDB(t)
	create := func(row any) {
		t.Helper()
		if err := db.Create(row).Error; err != nil {
			t.Fatal(err)
		}
	}
	user := model.User{Account: uuid.NewString(), Nickname: "模拟专机", AccountType: model.AccountTypeOpenAPI, Status: model.AccountStatusActive}
	create(&user)
	admin := model.User{Account: uuid.NewString(), Nickname: "测试管理员", AccountType: model.AccountTypeConsole, Status: model.AccountStatusActive}
	create(&admin)
	t.Cleanup(func() {
		// Delete only rows associated with the unique fixture accounts.
		for _, cleanup := range []struct {
			table any
			where string
			id    any
		}{
			{&model.AsyncJobOutbox{}, "task_key IN (SELECT CONCAT('office:push:',run_uuid) FROM office_push_runs WHERE requested_by = ?)", user.ID},
			{&model.OfficePushRun{}, "requested_by = ?", user.ID},
			{&model.NoticeEvent{}, "device_id IN (SELECT id FROM notice_devices WHERE account_id = ?)", user.ID},
			{&model.NoticeRule{}, "created_by = ?", admin.ID}, {&model.NoticeDevice{}, "created_by = ?", admin.ID},
			{&model.OfficePushTarget{}, "created_by = ?", admin.ID}, {&model.OfficeMessage{}, "created_by = ?", admin.ID},
			{&model.AuthAudit{}, "actor_user_id = ?", admin.ID}, {&model.OpenAPICredential{}, "user_id = ?", user.ID},
			{&model.MallWeatherUserPermission{}, "user_id = ?", user.ID}, {&model.User{}, "id IN ?", []uint{user.ID, admin.ID}},
		} {
			if err := db.Where(cleanup.where, cleanup.id).Delete(cleanup.table).Error; err != nil {
				t.Error(err)
			}
		}
	})
	create(&model.MallWeatherUserPermission{UserID: user.ID, Permission: model.PermissionNoticeReport})
	create(&model.OpenAPICredential{UserID: user.ID, TokenHash: uuid.NewString(), Status: model.OpenAPICredentialStatusActive, IssuedAt: time.Now().UTC()})

	const appID = "cli_notice_test"
	const fixed = "公司专机有新通知，请授权值班人员在设备上查看。"
	office := newOfficeMessageService(db, officeFeishuBotConfig{appID: appID, configured: true})
	management := &NoticeManagementService{OfficeMessageService: office}
	device, err := management.SaveDevice(ctx, admin.ID, 0, NoticeDeviceInput{Name: "专机 01", AccountID: user.ID, Enabled: true})
	if err != nil {
		t.Fatal(err)
	}
	message, err := office.CreateMessage(ctx, admin.ID, OfficeMessageInput{Name: "固定提醒", SourceType: model.OfficeMessageSourceEdited, Content: fixed})
	if err != nil {
		t.Fatal(err)
	}
	target := func(name string) *model.OfficePushTarget {
		t.Helper()
		target, err := office.CreateTarget(ctx, admin.ID, OfficePushTargetInput{Name: "值班组 " + name, MessageID: message.ID, Channel: model.OfficePushChannelFeishu, ReceiveIDType: "chat_id", ReceiveID: "local_" + name})
		if err != nil {
			t.Fatal(err)
		}
		return target
	}
	a, b := target("A"), target("B")
	ruleInput := NoticeRuleInput{Name: "值班规则", DeviceID: &device.ID, EventType: model.NoticeReceived, TargetID: a.ID, Enabled: true}
	rule, err := management.SaveRule(ctx, admin.ID, 0, ruleInput)
	if err != nil {
		t.Fatal(err)
	}
	accept := func(t *testing.T, want *model.OfficePushTarget) model.NoticeEvent {
		t.Helper()
		preview, err := management.Preview(ctx, device.ID, model.NoticeReceived)
		if err != nil || preview.TargetID != want.ID {
			t.Fatalf("preview: %+v %v", preview, err)
		}
		event, err := office.AcceptNotice(ctx, user.ID, model.NoticeReceived, "")
		if err != nil || event.RunID == nil || event.MatchStatus != model.NoticeMatched || event.RuleID != rule.ID || event.RuleVersion != preview.RuleVersion || event.TargetName != want.Name {
			t.Fatalf("routing: %+v %v", event, err)
		}
		return event
	}
	first := accept(t, a)
	queue := &noticeQueue{unavailable: true}
	registry, err := job.NewOutboxTaskRegistry(job.OfficePushOutboxTaskDefinitions()...)
	if err != nil {
		t.Fatal(err)
	}
	now := time.Now().UTC().Add(time.Minute)
	outboxDB := db.Where("task_key IN (SELECT CONCAT('office:push:', run_uuid) FROM office_push_runs WHERE requested_by = ?)", user.ID)
	dispatcher, err := job.NewOutboxDispatcher(data_dao.NewAsyncJobOutboxDAO(outboxDB), queue, registry, job.OutboxDispatcherConfig{
		WorkerID: uuid.NewString(), Now: func() time.Time { return now }, RetryBase: time.Second,
	})
	if err != nil {
		t.Fatal(err)
	}
	if err := dispatcher.DispatchOnce(ctx); !errors.Is(err, job.ErrOutboxPublish) {
		t.Fatalf("publish outage: %v", err)
	}
	var pending model.AsyncJobOutbox
	if err := db.Where("published_at IS NULL AND task_key IN (SELECT CONCAT('office:push:', run_uuid) FROM office_push_runs WHERE requested_by = ?)", user.ID).Take(&pending).Error; err != nil || pending.Attempts != 1 || pending.LastErrorSafe == "" || pending.LockedAt != nil {
		t.Fatalf("outage evidence missing: %v", err)
	}
	check := func(t *testing.T, event model.NoticeEvent, status string, attempts int) {
		t.Helper()
		detail, err := management.Event(ctx, event.ID)
		if err != nil || detail.PushStatus != status || detail.AttemptCount != attempts || detail.TargetName != event.TargetName || detail.RuleVersion != event.RuleVersion {
			t.Fatalf("event %d expected %s/%d: %+v %v", event.ID, status, attempts, detail, err)
		}
		if (status == "FAILED" || status == "UNKNOWN") && detail.ErrorMessage == "" {
			t.Fatal("missing safe reason")
		}
	}
	check(t, first, "QUEUED", 0)
	ruleInput.TargetID, ruleInput.ExpectedLockVersion = b.ID, rule.LockVersion
	if _, err := management.SaveRule(ctx, admin.ID, rule.ID, ruleInput); err != nil {
		t.Fatal(err)
	}
	// Change the old destination before delivery. Only the frozen snapshot may be used.
	disabled := false
	if _, err := office.UpdateTarget(ctx, admin.ID, a.ID, OfficePushTargetInput{
		Name: "旧目标已停用", MessageID: message.ID, Channel: model.OfficePushChannelFeishu,
		ReceiveIDType: "chat_id", ReceiveID: "local_reassigned", Enabled: &disabled, ExpectedLockVersion: a.LockVersion,
	}); err != nil {
		t.Fatal(err)
	}
	second := accept(t, b)
	if first.EventID == second.EventID || first.RuleVersion != 1 || second.RuleVersion != 2 {
		t.Fatal("unexpected event or rule identity")
	}
	queue.unavailable = false
	now = now.Add(time.Minute)
	dispatch := func(t *testing.T, want ...model.NoticeEvent) {
		t.Helper()
		queue.runs = nil
		for i := 0; i < 2; i++ {
			if err := dispatcher.DispatchOnce(ctx); err != nil {
				t.Fatal(err)
			}
		}
		if len(queue.runs) != len(want) {
			t.Fatalf("published %d, want %d", len(queue.runs), len(want))
		}
		for i, event := range want {
			if queue.runs[i] != *event.RunID {
				t.Fatal("wrong queued run")
			}
		}
	}
	dispatch(t, first, second)
	if err := db.First(&pending, pending.ID).Error; err != nil || pending.PublishedAt == nil || pending.LastErrorSafe != "" {
		t.Fatalf("outbox failed to recover: %v", err)
	}
	t.Log("模拟发布端恢复后两条任务各发布一次，未消耗投递尝试")
	requests := make(chan noticeMessage, 16)
	replies := make(chan int, 1)
	bot := noticeTestBot(t, appID, requests, replies)
	processor := newOfficePushProcessor(db, func() (officeBot, error) { return bot, nil }, func(context.Context, reportoracle.Config) (officeOracleConnection, error) {
		t.Fatal("fixed reminder attempted to query Oracle")
		return nil, nil
	}, appID)
	firstUUID := make(map[uint]string)
	process := func(event model.NoticeEvent, group string, reply int, status string, attempts int) {
		t.Helper()
		var run model.OfficePushRun
		if err := db.Take(&run, *event.RunID).Error; err != nil || run.RequestedBy != user.ID || run.TriggerType != "DEVICE_EVENT" {
			t.Fatalf("invalid run: %v", err)
		}
		if prior := firstUUID[run.ID]; prior != "" && prior != run.RunUUID {
			t.Fatal("run identity changed during retry")
		}
		firstUUID[run.ID] = run.RunUUID
		replies <- reply
		err := processor.Process(ctx, run.ID, true)
		if status == "SUCCEEDED" && err != nil {
			t.Fatal(err)
		}
		if status == "QUEUED" && (err == nil || errors.Is(err, ErrOfficePushProcessNonRetryable)) {
			t.Fatalf("missing retry: %v", err)
		}
		if (status == "FAILED" || status == "UNKNOWN") && !errors.Is(err, ErrOfficePushProcessNonRetryable) {
			t.Fatalf("failure should stop retries: %v", err)
		}
		check(t, event, status, attempts)
		select {
		case received := <-requests:
			if received.Recipient != "local_"+group || received.Type != "text" || received.UUID != run.RunUUID || received.Content != `{"text":"`+fixed+`"}` {
				t.Fatal("receiver, fixed reminder or idempotency key changed")
			}
		default:
			t.Fatal("no local Feishu request")
		}
		if status != "QUEUED" {
			if err := processor.Process(ctx, run.ID, true); err != nil {
				t.Fatal(err)
			}
			if len(requests) != 0 {
				t.Fatal("replayed terminal run")
			}
			check(t, event, status, attempts)
		}
		t.Logf("组 %s，规则版本 %d，模拟接收器 %d，结果 %s，尝试 %d", group, event.RuleVersion, reply, status, attempts)
	}
	process(first, "A", 200, "SUCCEEDED", 1)
	process(second, "B", 200, "SUCCEEDED", 1)
	retry := accept(t, b)
	dispatch(t, retry)
	process(retry, "B", 429, "QUEUED", 1)
	process(retry, "B", 200, "SUCCEEDED", 2)
	failed := accept(t, b)
	dispatch(t, failed)
	process(failed, "B", 400, "FAILED", 1)
	uncertain := accept(t, b)
	dispatch(t, uncertain)
	process(uncertain, "B", 408, "UNKNOWN", 1)

	for _, tt := range []struct {
		name     string
		changes  map[string]any
		status   string
		attempts int
	}{
		{"expired lease", map[string]any{"status": "RUNNING", "lease_token": uuid.NewString(), "lease_expires_at": time.Now().UTC().Add(-time.Minute), "attempt_count": 1}, "UNKNOWN", 1},
		{"missing snapshot", map[string]any{"snapshot_json": nil}, "FAILED", 0},
	} {
		t.Run(tt.name, func(t *testing.T) {
			event := accept(t, b)
			dispatch(t, event)
			if err := db.Model(&model.OfficePushRun{}).Where("id = ?", *event.RunID).Updates(tt.changes).Error; err != nil {
				t.Fatal(err)
			}
			for range 2 {
				if err := processor.Process(ctx, *event.RunID, true); err != nil {
					t.Fatal(err)
				}
				check(t, event, tt.status, tt.attempts)
			}
			if len(requests) != 0 {
				t.Fatal("unsafe recovery send")
			}
		})
	}
}
