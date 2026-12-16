package qimaisync

import (
	"testing"
	"time"

	"gin-biz-web-api/config"
)

func TestProcessorContendingInstanceDoesNotOpenDatabaseConnections(t *testing.T) {
	// Deliberately invalid/unconfigured connections: a contending worker must
	// return before either driver validates settings or attempts a connection.
	processor := NewProcessor(config.QimaiSyncConfig{Enabled: true, Timeout: time.Minute, BatchSize: 1000}, serviceLocker{})
	if err := processor.Process(t.Context()); err != nil {
		t.Fatalf("contending worker accessed database: %v", err)
	}
}
