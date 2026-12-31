package auth_svc

import (
	"context"
	"testing"
	"time"

	"gin-biz-web-api/internal/requests/auth_request"
	"gin-biz-web-api/model"
)

func TestNoticePermissionIsolation(t *testing.T) {
	service := DataAuthorizationService{now: time.Now}
	input := auth_request.DataAuthorizationAccountCreateRequest{Account: "notice_unit", Nickname: "测试设备", Reason: "独立测试", Permissions: []auth_request.DataAuthorizationPermissionInput{{Permission: "notice.report", Permanent: true}}}
	if _, _, err := service.normalizeCreate(input); err != nil {
		t.Fatal(err)
	}
	input.Permissions = append(input.Permissions, auth_request.DataAuthorizationPermissionInput{Permission: model.PermissionTmallRead, Permanent: true})
	if _, _, err := service.normalizeCreate(input); err == nil {
		t.Fatal("mixed grant allowed")
	}
	a := newAuthorizer(&fakeAuthorizationRepository{roles: []authorizationRole{{IsSuper: true}}, openPermissions: map[string]bool{"notice.report": true}})
	user := model.User{BaseModel: &model.BaseModel{ID: 1}, AccountType: model.AccountTypeOpenAPI, Status: model.AccountStatusActive}
	for _, code := range []string{"notice.report", "notice.read", "notice.manage", model.PermissionOfficeMessagePush, model.PermissionTmallRead} {
		ok, err := a.HasPermission(context.Background(), user, code)
		if err != nil || ok != (code == "notice.report") {
			t.Fatalf("permission %s: %t %v", code, ok, err)
		}
	}
	user.AccountType = model.AccountTypeConsole
	if ok, _ := a.HasPermission(context.Background(), user, "notice.report"); ok {
		t.Fatal("console inherited reporting")
	}
	if _, err := normalizePermissionCodes([]string{"notice.report"}); err == nil {
		t.Fatal("report granted to console role")
	}
}
