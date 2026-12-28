package data_svc

import (
	"testing"
	"time"

	"github.com/hibiken/asynq"
)

func TestExcelWorkflowEnqueueOptionsRoutesOracleImports(t *testing.T) {
	tests := []struct {
		name  string
		steps []ExcelWorkflowStep
		queue string
	}{
		{"match workflow", []ExcelWorkflowStep{{Operation: "export_match"}}, "gin-biz-web-api"},
		{"oracle procedure workflow", []ExcelWorkflowStep{{Operation: "oracle_procedure"}}, "gin-biz-web-api"},
		{"oracle import workflow", []ExcelWorkflowStep{{Operation: "oracle_import"}}, "excel-oracle-import"},
		{"oracle import after matching", []ExcelWorkflowStep{{Operation: "export_match"}, {Operation: "oracle_import"}}, "excel-oracle-import"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			opts := make(map[asynq.OptionType]any)
			for _, opt := range excelWorkflowEnqueueOptions(229, ExcelWorkflowConfig{Steps: tt.steps}) {
				opts[opt.Type()] = opt.Value()
			}
			if opts[asynq.QueueOpt] != tt.queue {
				t.Errorf("workflow queue = %q, want %q", opts[asynq.QueueOpt], tt.queue)
			}
			if opts[asynq.TaskIDOpt] != "excel-workflow:229" || opts[asynq.MaxRetryOpt] != 0 || opts[asynq.TimeoutOpt] != 2*time.Hour {
				t.Errorf("workflow options = %v, want the existing task ID, retry limit, and timeout", opts)
			}
		})
	}
}
