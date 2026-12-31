package job

import (
	"encoding/json"
	"time"

	"github.com/hibiken/asynq"
)

const TypeQimaiMallDelivery = "qimai:mall:delivery"

type QimaiDeliveryPayload struct {
	TargetCode string `json:"target_code,omitempty"`
	Dispatch   bool   `json:"dispatch,omitempty"`
}

// Tasks carry only the configured target identity. Credentials and store
// filters are always resolved on the worker.
func NewQimaiMallDeliveryTask(targetCode string, timeout time.Duration) *asynq.Task {
	payload, _ := json.Marshal(QimaiDeliveryPayload{TargetCode: targetCode})
	return asynq.NewTask(TypeQimaiMallDelivery, payload, asynq.Queue(SalesSyncQueueName), asynq.Timeout(timeout), asynq.Unique(timeout+time.Minute), asynq.MaxRetry(1))
}

// NewQimaiMallDispatchTask discovers enabled stores at runtime. Per-store tasks
// retain their own timeout, uniqueness window and Redis lock.
func NewQimaiMallDispatchTask() *asynq.Task {
	payload, _ := json.Marshal(QimaiDeliveryPayload{Dispatch: true})
	return asynq.NewTask(TypeQimaiMallDelivery, payload, asynq.Queue(SalesSyncQueueName),
		asynq.Timeout(time.Minute), asynq.Unique(time.Minute), asynq.MaxRetry(1))
}
