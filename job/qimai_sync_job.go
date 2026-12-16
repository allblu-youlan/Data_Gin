package job

import (
	"time"

	"github.com/hibiken/asynq"
)

const (
	TypeQimaiSync      = "qimai:oracle:sync"
	QimaiSyncQueueName = "qimai_sync"
	QimaiSyncCron      = "*/2 * * * *"
)

func NewQimaiSyncTask(timeout time.Duration) *asynq.Task {
	return asynq.NewTask(TypeQimaiSync, []byte(`{}`), qimaiSyncTaskOptions(timeout)...)
}

func qimaiSyncTaskOptions(timeout time.Duration) []asynq.Option {
	// Asynq releases the key on success, allowing the next two-minute tick.
	// Otherwise it must outlive a slow full scan to prevent queued duplicates.
	return []asynq.Option{
		asynq.Queue(QimaiSyncQueueName), asynq.Timeout(timeout),
		asynq.MaxRetry(3), asynq.Unique(timeout + 2*time.Minute),
	}
}
