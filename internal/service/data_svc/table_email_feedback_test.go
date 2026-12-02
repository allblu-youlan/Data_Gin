package data_svc

import (
	"context"
	"encoding/json"
	"testing"

	"gin-biz-web-api/job"
	"gin-biz-web-api/model"
	"gin-biz-web-api/pkg/logger"
	"gorm.io/gorm"
)

func TestTableEmailScanSkipsOwnDeliveryErrors(t *testing.T) {
	for _, tc := range []struct {
		name, table, source, message, details, want string
	}{
		{"own delivery", "YL_ERROR_LOG", "Data_Gin", "Asynq task failed", `{"task_type":"table-email:deliver"}`, "cancelled"},
		{"other table", "ORDERS", "Data_Gin", "Asynq task failed", `{"task_type":"table-email:deliver"}`, "queued"},
		{"other source", "YL_ERROR_LOG", "erp", "Asynq task failed", `{"task_type":"table-email:deliver"}`, "queued"},
		{"other message", "YL_ERROR_LOG", "Data_Gin", "导入失败", `{"task_type":"table-email:deliver"}`, "queued"},
		{"other task", "YL_ERROR_LOG", "Data_Gin", "Asynq task failed", `{"task_type":"order:sync","error":"table-email:deliver"}`, "queued"},
		{"malformed", "YL_ERROR_LOG", "Data_Gin", "Asynq task failed", `{"task_type":"table-email:deliver"`, "queued"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			rule := model.TableEmailRule{TableNameValue: tc.table, CursorColumn: "ID", RecipientsTemplate: "buyer@example.com", SubjectTemplate: "告警", BodyTemplate: "{{ERROR_INFO}}"}
			row := map[string]any{"ID": "11", "INTERFACE_DIRECT": tc.source, "ERROR_INFO": logger.ErrorRecord{Message: tc.message, Details: tc.details}.Format()}
			delivery, err := newTableEmailDelivery(rule, row)
			if err != nil || delivery.Status != tc.want || delivery.SourceValue != "11" {
				t.Fatalf("scan returned status %q, cursor %q, error %v", delivery.Status, delivery.SourceValue, err)
			}
		})
	}
}

func TestTableEmailCancelsExistingDeliveryErrorBeforeSMTP(t *testing.T) {
	info := logger.ErrorRecord{Message: "Asynq task failed", Details: `{"task_type":"table-email:deliver"}`}
	snapshot, err := json.Marshal(map[string]string{"INTERFACE_DIRECT": "Data_Gin", "ERROR_INFO": info.Format()})
	if err != nil {
		t.Fatal(err)
	}
	for _, status := range []string{"queued", "retrying"} {
		t.Run(status, func(t *testing.T) {
			fixture := &tableEmailSQLFixture{deliveryStatus: status, ruleEnabled: true}
			db := tableEmailTestDB(t, fixture)
			err := db.Callback().Query().After("gorm:query").Register("test:load_error_snapshot", func(tx *gorm.DB) {
				switch row := tx.Statement.Dest.(type) {
				case *model.TableEmailRule:
					row.TableNameValue = "YL_ERROR_LOG"
				case *model.TableEmailDelivery:
					row.SnapshotJSON = model.JSONText(snapshot)
				}
			})
			if err != nil {
				t.Fatal(err)
			}
			service := &TableEmailService{db: db, send: func(context.Context, []string, string, string) error { t.Fatal("attempted SMTP"); return nil }}
			if err := service.Deliver(t.Context(), job.TableEmailDeliveryPayload{DeliveryID: 19}, true); err != nil {
				t.Fatal(err)
			}
			if !fixture.wroteValue("cancelled") || fixture.commits != 1 {
				t.Fatal("cancellation was not committed")
			}
		})
	}
}
