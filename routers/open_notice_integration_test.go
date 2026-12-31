//go:build integration

package routers

import (
	"encoding/json"
	"errors"
	"fmt"
	"net"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"gin-biz-web-api/global"
	"gin-biz-web-api/internal/middleware"
	"gin-biz-web-api/internal/requests/auth_request"
	"gin-biz-web-api/internal/service/auth_svc"
	"gin-biz-web-api/internal/service/data_svc"
	"gin-biz-web-api/model"
	"gin-biz-web-api/pkg/config"
	"gin-biz-web-api/pkg/credential"
	"gin-biz-web-api/pkg/database"
	"gin-biz-web-api/pkg/errcode"
	"gin-biz-web-api/pkg/jwt"
	"gin-biz-web-api/pkg/logger"
	"gin-biz-web-api/pkg/responses"

	"github.com/gin-gonic/gin"
	driver "github.com/go-sql-driver/mysql"
	"github.com/google/uuid"
	"go.uber.org/zap"
	"go.uber.org/zap/zaptest/observer"
	"gorm.io/driver/mysql"
	"gorm.io/gorm"
	gormlog "gorm.io/gorm/logger"
)

func TestOpenNoticeHTTPAccountsAndIsolation(t *testing.T) {
	dsn := os.Getenv("NOTICE_HTTP_TEST_DSN")
	if dsn == "" {
		t.Skip("requires isolated MySQL NOTICE_HTTP_TEST_DSN")
	}
	cfg, err := driver.ParseDSN(dsn)
	if err != nil {
		t.Fatal("invalid test DSN")
	}
	host, _, err := net.SplitHostPort(cfg.Addr)
	if err != nil || host != "127.0.0.1" || cfg.Net != "tcp" || cfg.DBName != "notice_http_test" {
		t.Fatal("requires loopback notice_http_test")
	}
	cfg.ParseTime = true
	db, err := gorm.Open(mysql.Open(cfg.FormatDSN()), &gorm.Config{Logger: gormlog.Default.LogMode(gormlog.Silent)})
	if err != nil {
		t.Fatal(err)
	}
	pool, err := db.DB()
	if err != nil {
		t.Fatal(err)
	}
	defer pool.Close()
	if err := db.AutoMigrate(&model.User{}, &model.Role{}, &model.UserRole{}, &model.RolePermission{}, &model.APIIdempotencyRecord{}, &model.AuthAudit{}, &model.DataAuthorizationAudit{}, &model.MallWeatherUserPermission{}, &model.OpenAPICredential{}, &model.NoticeDevice{}, &model.NoticeRule{}, &model.NoticeEvent{}, &model.OfficeMessage{}, &model.OfficePushTarget{}, &model.OfficePushRun{}, &model.AsyncJobOutbox{}); err != nil {
		t.Fatal(err)
	}
	// A second administrator can commit while this transaction is checking
	// the first administrator's permissions under REPEATABLE READ.
	shared := model.User{Account: uuid.NewString(), AccountType: model.AccountTypeOpenAPI}
	if err := db.Create(&shared).Error; err != nil {
		t.Fatal(err)
	}
	defer db.Delete(&shared)
	defer db.Where("user_id = ?", shared.ID).Delete(&model.MallWeatherUserPermission{})
	credentialRow := model.OpenAPICredential{UserID: shared.ID, Status: model.OpenAPICredentialStatusActive, TokenHash: uuid.NewString(), IssuedAt: time.Now()}
	if err := db.Create(&credentialRow).Error; err != nil {
		t.Fatal(err)
	}
	defer db.Delete(&credentialRow)

	tx := db.Begin()
	defer tx.Rollback()
	priorDB, priorCfg, priorLog := database.DB, global.Credentials, logger.Logger
	defer func() { database.DB, global.Credentials, logger.Logger = priorDB, priorCfg, priorLog }()
	database.DB = tx
	if config.Instance() == nil {
		dir := t.TempDir()
		if err := os.WriteFile(filepath.Join(dir, "config.yaml"), []byte("cfg: {}\n"), 0600); err != nil {
			t.Fatal(err)
		}
		config.NewConfig("", dir+string(os.PathSeparator))
	}
	v := config.Instance()
	oldKey, oldTTL := v.Get("cfg.jwt.key"), v.Get("cfg.jwt.expire_time")
	defer func() { v.Set("cfg.jwt.key", oldKey); v.Set("cfg.jwt.expire_time", oldTTL) }()
	v.Set("cfg.jwt.key", uuid.NewString())
	v.Set("cfg.jwt.expire_time", 5)
	t.Setenv(credential.EnvFeishuAppID, "cli_local")
	t.Setenv(credential.EnvFeishuAppSecret, uuid.NewString())
	global.Credentials, err = credential.Load(credential.Requirements{RequireFeishuApp: true})
	if err != nil {
		t.Fatal(err)
	}
	core, logs := observer.New(zap.InfoLevel)
	logger.Logger = zap.New(core)
	create := func(row any) {
		t.Helper()
		if err := tx.Create(row).Error; err != nil {
			t.Fatal(err)
		}
	}
	admin := model.User{Account: uuid.NewString(), AccountType: model.AccountTypeConsole, Status: model.AccountStatusActive}
	create(&admin)
	role := model.Role{Code: uuid.NewString(), Status: model.RoleStatusActive, IsSuper: true}
	create(&role)
	create(&model.UserRole{UserID: admin.ID, RoleID: role.ID})
	session := jwt.NewJWT().GenerateVersionedToken(admin.GetStringID(), "r", admin.AuthVersion)
	access := auth_svc.NewDataAuthorizationService()
	var before int64
	if err := tx.Model(&model.MallWeatherUserPermission{}).Where("user_id = ?", shared.ID).Count(&before).Error; err != nil || before != 0 {
		t.Fatal("unexpected initial grant")
	}
	if err := db.Create(&model.MallWeatherUserPermission{UserID: shared.ID, Permission: model.PermissionNoticeReport}).Error; err != nil {
		t.Fatal(err)
	}
	_, err = access.Grant(t.Context(), admin.ID, shared.ID, uuid.NewString(), auth_request.DataAuthorizationGrantRequest{
		Permission: model.PermissionTmallRead, Permanent: true, Reason: "并发隔离验证"})
	if !errors.Is(err, auth_svc.ErrDataAuthorizationConflict) {
		t.Fatalf("concurrent report grant must block a read grant: %v", err)
	}
	account := func(permission string) *auth_svc.DataAuthorizationAccountCreateResult {
		t.Helper()
		result, err := access.CreateAccount(t.Context(), admin.ID, uuid.NewString(), auth_request.DataAuthorizationAccountCreateRequest{
			Account: "synthetic_" + uuid.NewString()[:8], Nickname: "专机测试", Reason: "本地验证", Permissions: []auth_request.DataAuthorizationPermissionInput{{Permission: permission, Permanent: true}}})
		if err != nil {
			t.Fatal(err)
		}
		return result
	}
	device, reader := account(model.PermissionNoticeReport), account(model.PermissionMonitoringAPIRead)
	for _, tc := range []struct {
		id   uint
		code string
	}{{reader.Account.ID, model.PermissionNoticeReport}, {device.Account.ID, model.PermissionTmallRead}} {
		_, err := access.Grant(t.Context(), admin.ID, tc.id, uuid.NewString(), auth_request.DataAuthorizationGrantRequest{Permission: tc.code, Permanent: true, Reason: "本地验证"})
		if !errors.Is(err, auth_svc.ErrDataAuthorizationConflict) {
			t.Fatalf("mixed permission: %v", err)
		}
	}
	msg := model.OfficeMessage{Name: "通知", Content: "请在设备查看", SourceType: model.OfficeMessageSourceEdited}
	create(&msg)
	target := model.OfficePushTarget{Name: "测试组", MessageID: msg.ID, ReceiveIDType: "chat_id", ReceiveID: "local_group"}
	create(&target)
	engine := gin.New()
	engine.Use(middleware.NoticePrivacy(), middleware.ConsoleAccessLog(), middleware.AccessLog(), middleware.Recovery())
	api := engine.Group("/api")
	registerNoticeManagementRoutes(api)
	limited := false
	pass := func(c *gin.Context) { c.Next() }
	registerNoticeIntake(api, pass, func(c *gin.Context) {
		if limited {
			responses.New(c).ToSafeErrorResponse(errcode.TooManyRequests, "限流")
			return
		}
		c.Next()
	}, data_svc.NewOfficeMessageService().AcceptNotice)
	request := func(method, path, auth, body string, status int) string {
		t.Helper()
		r := httptest.NewRequest(method, "https://unit.invalid/api/"+path, strings.NewReader(body))
		r.Header.Set("token", auth)
		r.Header.Set("X-Request-ID", "synthetic_marker")
		r.Header.Set("Content-Type", "application/json")
		w := httptest.NewRecorder()
		engine.ServeHTTP(w, r)
		if w.Code != status || strings.Contains(w.Body.String(), "synthetic_marker") || strings.Contains(w.Body.String(), auth) {
			t.Fatalf("%s: got %d, want %d or unsafe response", path, w.Code, status)
		}
		return w.Body.String()
	}
	const endpoint = "open/notice-events"
	const body = `{"eventType":"NOTICE_RECEIVED"}`
	request("POST", endpoint, reader.Token, body, 403)
	request("POST", endpoint, session, body, 401)
	request("POST", endpoint, device.Token, body, 403)
	request("GET", "v1/notice/events", device.Token, "", 401)
	created := request("POST", "v1/notice/devices", session, fmt.Sprintf(`{"name":"专机","enabled":true,"accountId":%d}`, device.Account.ID), 200)
	var result struct{ Data model.NoticeDevice }
	if err := json.Unmarshal([]byte(created), &result); err != nil || result.Data.ID == 0 {
		t.Fatal("missing device")
	}
	request("POST", "v1/notice/rules", session, fmt.Sprintf(`{"name":"值班","deviceId":%d,"eventType":"NOTICE_RECEIVED","targetId":%d,"enabled":true}`, result.Data.ID, target.ID), 200)
	limited = true
	request("POST", endpoint, device.Token, body, 429)
	limited = false
	request("POST", endpoint, device.Token, `{"eventType":"NOTICE_RECEIVED","extra":"synthetic_marker"}`, 400)
	request("POST", endpoint, device.Token, `{"eventType":"FINANCE_NOTICE"}`, 403)
	accepted := request("POST", endpoint, device.Token, body, 200)
	var receipt struct {
		Data struct {
			Accepted bool
			EventID  string
		}
	}
	if err := json.Unmarshal([]byte(accepted), &receipt); err != nil || !receipt.Data.Accepted || receipt.Data.EventID == "" || strings.Contains(accepted, target.Name) {
		t.Fatal("invalid receipt")
	}
	history := request("GET", "v1/notice/events?pushStatus=QUEUED", session, "", 200)
	if !strings.Contains(history, receipt.Data.EventID) || !strings.Contains(history, target.Name) || strings.Contains(history, target.ReceiveID) {
		t.Fatal("inconsistent event view")
	}
	if err := tx.Model(&model.OpenAPICredential{}).Where("user_id = ?", device.Account.ID).Update("status", model.OpenAPICredentialStatusRevoked).Error; err != nil {
		t.Fatal(err)
	}
	request("POST", endpoint, device.Token, body, 401)
	var count int64
	for _, table := range []any{&model.NoticeEvent{}, &model.OfficePushRun{}, &model.AsyncJobOutbox{}} {
		if err := tx.Model(table).Count(&count).Error; err != nil || count != 1 {
			t.Fatalf("unexpected side effect: %T %d", table, count)
		}
	}
	logged := fmt.Sprint(logs.All())
	for _, value := range []string{session, device.Token, reader.Token, "synthetic_marker", body, target.ReceiveID} {
		if strings.Contains(logged, value) {
			t.Fatal("sensitive value in logs")
		}
	}
}
