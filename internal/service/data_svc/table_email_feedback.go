package data_svc

import (
	"encoding/json"
	"strings"

	"gin-biz-web-api/job"
	"gin-biz-web-api/model"
)

// Existing snapshots can contain failures from the same mail worker that will
// deliver them, including records queued before Oracle logging was filtered.
func cancelTableEmailFeedback(table string, delivery *model.TableEmailDelivery) bool {
	if table != "YL_ERROR_LOG" {
		return false
	}
	var row struct {
		Source string `json:"INTERFACE_DIRECT"`
		Info   string `json:"ERROR_INFO"`
	}
	if err := json.Unmarshal([]byte(delivery.SnapshotJSON), &row); err != nil || row.Source != "Data_Gin" {
		return false
	}

	// In ErrorRecord.Format the message follows the timestamp and the JSON
	// details precede the stack. Do not match task names in free-form error text.
	_, message, _ := strings.Cut(row.Info, "\n")
	if !strings.HasPrefix(message, "错误=Asynq task failed\n原因=") {
		return false
	}
	fields, _, _ := strings.Cut(message, "\n堆栈=")
	_, raw, found := strings.Cut(fields, "\n详情=")
	var details struct {
		TaskType string `json:"task_type"`
	}
	if !found || json.Unmarshal([]byte(raw), &details) != nil || details.TaskType != job.TypeTableEmailDelivery {
		return false
	}
	delivery.Status = "cancelled"
	delivery.LastError = "已跳过邮件投递任务自身的错误日志"
	return true
}
