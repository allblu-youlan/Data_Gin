package bootstrap

import (
	"gin-biz-web-api/job"
	"testing"
)

func TestTableEmailSchedulesScanAndRecovery(t *testing.T) {
	registrar := &fakeScheduledTaskRegistrar{}
	registerTableEmailScheduledTasks(registrar)
	if registrar.calls != 2 || len(registrar.tasks) != 2 || registrar.tasks[0].Type() != job.TypeTableEmailScan || registrar.tasks[1].Type() != job.TypeTableEmailRecover || registrar.crons[0] != "* * * * *" || registrar.crons[1] != "* * * * *" {
		t.Fatalf("schedule: %#v", registrar)
	}
}
