package job

import (
	"encoding/json"
	"time"

	"github.com/hibiken/asynq"
)

const TypeQimaiMallDelivery = "qimai:mall:delivery"

type QimaiDeliveryPayload struct {
	TargetCode string `json:"target_code"`
}

// Tasks carry only the configured target identity. Credentials and store
// filters are always resolved on the worker.
func NewQimaiMallDeliveryTask(targetCode string, timeout time.Duration) *asynq.Task {
	payload, _ := json.Marshal(QimaiDeliveryPayload{TargetCode: targetCode})
	return asynq.NewTask(TypeQimaiMallDelivery, payload, asynq.Queue(SalesSyncQueueName), asynq.Timeout(timeout), asynq.Unique(timeout+time.Minute), asynq.MaxRetry(1))
}
