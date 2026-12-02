package data_svc

import (
	"context"
	"encoding/json"
	"fmt"
	"strings"
	"time"

	"gin-biz-web-api/internal/reportoracle"
	"gin-biz-web-api/internal/reportrepo"
	"gin-biz-web-api/job"
	"gin-biz-web-api/model"
	"gin-biz-web-api/pkg/database"
	"gin-biz-web-api/pkg/email"
	"gorm.io/gorm"
)

type TableEmailService struct {
	db   *gorm.DB
	open tableEmailOracleOpener
	send func(context.Context, []string, string, string) error
	now  func() time.Time
}

func NewTableEmailService() *TableEmailService {
	return &TableEmailService{db: database.DB, open: newTableEmailOracleOpener(database.DB), send: func(ctx context.Context, to []string, subject, body string) error {
		return email.NewMailer().SendMailContext(ctx, to, subject, body)
	}, now: func() time.Time { return time.Now().UTC() }}
}

type TableEmailDatasource struct {
	ID   uint   `json:"id"`
	Name string `json:"name"`
}

func (service *TableEmailService) Datasources(ctx context.Context) ([]TableEmailDatasource, error) {
	result := make([]TableEmailDatasource, 0)
	if _, _, err := officeOracleConfigFromEnvironment(); err == nil {
		result = append(result, TableEmailDatasource{Name: "系统 Oracle 配置"})
	}
	sources, err := reportrepo.New(service.db).ListReportDatasources(ctx)
	if err != nil {
		return nil, err
	}
	for _, source := range sources {
		if source.Enabled {
			result = append(result, TableEmailDatasource{ID: source.ID, Name: source.Name})
		}
	}
	return result, nil
}

func (service *TableEmailService) Tables(ctx context.Context, datasourceID uint, owner, search string) ([]OfficeResultTableSummary, error) {
	ctx, cancel := context.WithTimeout(ctx, 30*time.Second)
	defer cancel()
	connection, err := service.open(ctx, datasourceID)
	if err != nil {
		return nil, err
	}
	defer connection.Close()
	tables, err := connection.ListResultTables(ctx, reportoracle.ResultTableCatalogQuery{Owner: strings.TrimSpace(owner), Search: strings.TrimSpace(search), Limit: 100})
	if err != nil {
		return nil, err
	}
	result := make([]OfficeResultTableSummary, 0, len(tables))
	for _, table := range tables {
		result = append(result, OfficeResultTableSummary{Owner: table.Owner, Name: table.Name, ColumnCount: table.ColumnCount})
	}
	return result, nil
}

func (service *TableEmailService) Columns(ctx context.Context, input TableEmailRuleInput) ([]OfficeResultColumn, error) {
	ctx, cancel := context.WithTimeout(ctx, 30*time.Second)
	defer cancel()
	connection, err := service.open(ctx, input.DatasourceID)
	if err != nil {
		return nil, err
	}
	defer connection.Close()
	return tableEmailColumns(ctx, connection, input)
}

func (service *TableEmailService) List(ctx context.Context) ([]model.TableEmailRule, error) {
	result := make([]model.TableEmailRule, 0)
	err := service.db.WithContext(ctx).Order("id DESC").Find(&result).Error
	return result, err
}

func tableEmailInput(rule model.TableEmailRule) TableEmailRuleInput {
	return TableEmailRuleInput{Name: rule.Name, DatasourceID: rule.DatasourceID, Owner: rule.Owner, TableName: rule.TableNameValue, CursorColumn: rule.CursorColumn, RecipientsTemplate: rule.RecipientsTemplate, SubjectTemplate: rule.SubjectTemplate, BodyTemplate: rule.BodyTemplate, Enabled: rule.Enabled, PollIntervalSeconds: rule.PollIntervalSeconds, LockVersion: rule.LockVersion}
}

func tableEmailNeedsBaseline(current model.TableEmailRule, input TableEmailRuleInput) bool {
	return current.ID == 0 || current.DatasourceID != input.DatasourceID || current.Owner != input.Owner || current.TableNameValue != input.TableName || current.CursorColumn != input.CursorColumn || (!current.Enabled && input.Enabled)
}

func (service *TableEmailService) Delete(ctx context.Context, id uint, version uint64) error {
	result := service.db.WithContext(ctx).Where("id = ? AND lock_version = ?", id, version).Delete(&model.TableEmailRule{})
	if result.Error != nil {
		return result.Error
	}
	if result.RowsAffected != 1 {
		return ErrTableEmailConflict
	}
	return nil
}

func (service *TableEmailService) Preview(ctx context.Context, input TableEmailRuleInput, sample map[string]any) (TableEmailPreview, error) {
	columns, err := service.Columns(ctx, input)
	if err != nil {
		return TableEmailPreview{}, err
	}
	input, err = normalizeTableEmailRule(input, columns)
	if err != nil {
		return TableEmailPreview{}, err
	}
	return renderTableEmail(input, sample)
}

func (service *TableEmailService) Deliveries(ctx context.Context, ruleID uint, status string) ([]model.TableEmailDelivery, error) {
	result := make([]model.TableEmailDelivery, 0)
	query := service.db.WithContext(ctx).Order("id DESC").Limit(100)
	if ruleID != 0 {
		query = query.Where("rule_id = ?", ruleID)
	}
	switch status {
	case "":
	case "queued", "retrying", "sending", "unknown", "failed", "cancelled", "sent":
		query = query.Where("status = ?", status)
	default:
		return nil, tableEmailInvalid("发送状态无效")
	}
	err := query.Find(&result).Error
	return result, err
}

func newTableEmailDelivery(rule model.TableEmailRule, row map[string]any) (model.TableEmailDelivery, error) {
	cursor, err := normalizeTableEmailCursor(fmt.Sprint(row[rule.CursorColumn]))
	if err != nil {
		return model.TableEmailDelivery{}, err
	}
	snapshot, err := json.Marshal(row)
	if err != nil {
		return model.TableEmailDelivery{}, fmt.Errorf("table email: encode record: %w", err)
	}
	delivery := model.TableEmailDelivery{RuleID: rule.ID, Generation: rule.Generation, SourceValue: cursor, RecipientsJSON: "[]", SnapshotJSON: model.JSONText(snapshot), Status: "queued"}
	if cancelTableEmailFeedback(rule.TableNameValue, &delivery) {
		return delivery, nil
	}
	preview, renderErr := renderTableEmail(tableEmailInput(rule), row)
	if renderErr != nil {
		delivery.Status = "failed"
		delivery.LastError = renderErr.Error()
		return delivery, nil
	}
	recipients, err := json.Marshal(preview.Recipients)
	if err != nil {
		return delivery, err
	}
	delivery.RecipientsJSON = model.JSONText(recipients)
	delivery.Subject = preview.Subject
	delivery.Body = preview.Body
	return delivery, nil
}

func tableEmailOutbox(delivery model.TableEmailDelivery, now time.Time) (model.AsyncJobOutbox, error) {
	payload, err := json.Marshal(job.TableEmailDeliveryPayload{DeliveryID: delivery.ID, RetryVersion: delivery.RetryVersion})
	if err != nil {
		return model.AsyncJobOutbox{}, err
	}
	return model.AsyncJobOutbox{TaskKey: fmt.Sprintf("table-email:%d:%d", delivery.ID, delivery.RetryVersion), TaskType: job.TypeTableEmailDelivery, PayloadJSON: model.JSONText(payload), QueueName: job.TableEmailQueue, AvailableAt: now}, nil
}
