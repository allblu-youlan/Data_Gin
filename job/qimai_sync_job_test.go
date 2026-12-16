package job

import (
	"testing"
	"time"

	"github.com/hibiken/asynq"
)

func TestQimaiSyncTaskDeduplicationCoversSlowFullScan(t *testing.T) {
	timeout := 10 * time.Minute
	var unique time.Duration
	for _, option := range qimaiSyncTaskOptions(timeout) {
		if option.Type() == asynq.UniqueOpt {
			unique = option.Value().(time.Duration)
		}
	}
	if unique < timeout+2*time.Minute {
		t.Fatalf("deduplication expires during a full scan: %s", unique)
	}
}
