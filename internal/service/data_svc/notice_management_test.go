package data_svc

import (
	"errors"
	"testing"
	"time"
)

func TestNoticeManagementDeviceDefaultsAndAllowlist(t *testing.T) {
	input := NoticeDeviceInput{Name: "  专机 01  ", AccountID: 8}
	device, err := normalizeNoticeDevice(input)
	if err != nil || device.Name != "专机 01" || len(device.EventTypes) != 1 || device.EventTypes[0] != "NOTICE_RECEIVED" {
		t.Fatalf("default device = %+v, %v", device, err)
	}
	for _, tt := range []struct {
		name   string
		events []string
	}{
		{"empty", []string{}},
		{"unknown", []string{"NOTICE_RECEIVED", "UNLISTED"}},
		{"duplicate", []string{"LOGISTICS_NOTICE", "LOGISTICS_NOTICE"}},
	} {
		t.Run(tt.name, func(t *testing.T) {
			input.EventTypes = tt.events
			if _, err := normalizeNoticeDevice(input); !errors.Is(err, ErrNoticeInvalid) {
				t.Fatalf("invalid categories accepted: %v", err)
			}
		})
	}
}

func TestNoticeManagementRuleRequiresExplicitScopeAndType(t *testing.T) {
	var global uint
	base := NoticeRuleInput{Name: "值班规则", EventType: "NOTICE_RECEIVED", TargetID: 2, DeviceID: &global}
	if _, err := normalizeNoticeRule(base); err != nil {
		t.Fatal(err)
	}
	for _, tt := range []struct {
		name   string
		mutate func(*NoticeRuleInput)
	}{
		{"missing scope", func(r *NoticeRuleInput) { r.DeviceID = nil }},
		{"missing type", func(r *NoticeRuleInput) { r.EventType = "" }},
		{"unknown", func(r *NoticeRuleInput) { r.EventType = "UNLISTED" }},
		{"ambiguous default", func(r *NoticeRuleInput) { r.IsDefault = true }},
		{"priority", func(r *NoticeRuleInput) { r.Priority = -1 }},
		{"no target", func(r *NoticeRuleInput) { r.TargetID = 0 }},
	} {
		t.Run(tt.name, func(t *testing.T) {
			input := base
			tt.mutate(&input)
			if _, err := normalizeNoticeRule(input); !errors.Is(err, ErrNoticeInvalid) {
				t.Fatalf("invalid rule accepted: %v", err)
			}
		})
	}
}

func TestNoticeManagementFiltersRejectInvalidEnumsAndDates(t *testing.T) {
	now := time.Now()
	for _, tt := range []struct {
		name  string
		query NoticeEventQuery
	}{
		{"category", NoticeEventQuery{EventType: "INVALID"}},
		{"match", NoticeEventQuery{MatchStatus: "INVALID"}},
		{"status", NoticeEventQuery{PushStatus: "INVALID"}},
		{"range", NoticeEventQuery{StartAt: now, EndAt: now.Add(-time.Hour)}},
	} {
		t.Run(tt.name, func(t *testing.T) {
			tt.query.Page, tt.query.PageSize = 1, 20
			if tt.query.valid() {
				t.Fatal("invalid query accepted")
			}
		})
	}
}
