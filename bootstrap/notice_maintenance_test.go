package bootstrap

import (
	"errors"
	"testing"

	"gin-biz-web-api/job"
	"github.com/hibiken/asynq"
)

func TestNoticeMaintenanceUsesExistingDeliveryQueue(t *testing.T) {
	registrar := &fakeScheduledTaskRegistrar{}
	registerNoticeMaintenance(registrar)
	if registrar.calls != 1 || registrar.tasks[0].Type() != job.TypeNoticeMaintenance || len(registrar.tasks[0].Payload()) != 0 {
		t.Fatal("missing empty scheduled notice task")
	}
	if err := handleNoticeMaintenance(t.Context(), asynq.NewTask(job.TypeNoticeMaintenance, []byte("synthetic_marker"))); !errors.Is(err, asynq.SkipRetry) {
		t.Fatal("unexpected task payload accepted")
	}
}
