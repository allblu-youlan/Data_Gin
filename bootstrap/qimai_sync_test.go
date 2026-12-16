package bootstrap

import (
	"context"
	"errors"
	"testing"
	"time"

	"gin-biz-web-api/job"
	"gin-biz-web-api/pkg/database"

	"github.com/hibiken/asynq"
	"github.com/robfig/cron/v3"
)

func TestQimaiSyncScheduleRunsEveryTwoMinutesAndHonorsDisable(t *testing.T) {
	registrar := &fakeScheduledTaskRegistrar{}
	registerQimaiSyncSchedule(registrar, false, 10*time.Minute)
	if registrar.calls != 0 {
		t.Fatal("disabled sync scheduled a task")
	}
	registerQimaiSyncSchedule(registrar, true, 10*time.Minute)
	if registrar.calls != 1 || registrar.tasks[0].Type() != job.TypeQimaiSync {
		t.Fatalf("schedule=%+v", registrar)
	}
	schedule, err := cron.ParseStandard(registrar.crons[0])
	if err != nil {
		t.Fatal(err)
	}
	start := time.Date(2026, 12, 16, 10, 0, 0, 0, time.UTC)
	if next := schedule.Next(start); !next.Equal(start.Add(2 * time.Minute)) {
		t.Fatalf("next run=%s", next)
	}
}

type fakeQimaiProcessor struct {
	calls int
	err   error
}

func (p *fakeQimaiProcessor) Process(context.Context) error { p.calls++; return p.err }

func TestQimaiSyncTaskWorksWithoutApplicationMySQL(t *testing.T) {
	processor := &fakeQimaiProcessor{err: errors.New("source unavailable")}
	handler := requireQueueDatabaseAvailability(func(context.Context) error { return database.ErrUnavailable }, true)(newQimaiSyncHandler(processor))
	err := handler.ProcessTask(t.Context(), job.NewQimaiSyncTask(10*time.Minute))
	if !errors.Is(err, processor.err) || processor.calls != 1 {
		t.Fatalf("calls=%d error=%v", processor.calls, err)
	}
}

func TestQimaiSyncHandlerRejectsUnrecognizedPayload(t *testing.T) {
	for _, task := range []*asynq.Task{nil, asynq.NewTask(job.TypeQimaiSync, []byte(`{"sql":"SELECT 1"}`)), asynq.NewTask("other", []byte(`{}`))} {
		processor := &fakeQimaiProcessor{}
		err := newQimaiSyncHandler(processor).ProcessTask(t.Context(), task)
		if !errors.Is(err, asynq.SkipRetry) || processor.calls != 0 {
			t.Fatalf("error=%v calls=%d", err, processor.calls)
		}
	}
}

func TestQimaiWorkerHasDedicatedQueueWithoutDuplicatingGeneralConsumers(t *testing.T) {
	base := []queueJobServerSpec{{name: "default", concurrency: 10, queues: map[string]int{"default": 3, "qimai_sync": 2}}}
	specs := qimaiSyncServerSpecs(base, true)
	if len(specs) != 2 || specs[1].concurrency != 1 || specs[1].queues["qimai_sync"] != 1 || specs[0].queues["qimai_sync"] != 0 {
		t.Fatalf("workers=%+v", specs)
	}
	if base[0].queues["qimai_sync"] != 2 {
		t.Fatal("worker setup mutated caller configuration")
	}
}
