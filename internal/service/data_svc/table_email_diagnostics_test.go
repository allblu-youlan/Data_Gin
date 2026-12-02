package data_svc

import (
	"context"
	"errors"
	"fmt"
	"strings"
	"testing"
	"time"

	mysqlDriver "github.com/go-sql-driver/mysql"
	"go.uber.org/zap"
	"go.uber.org/zap/zaptest/observer"
)

func TestTableEmailStageRetainsCauseWithoutLoggingData(t *testing.T) {
	core, logs := observer.New(zap.DebugLevel)
	restore := zap.ReplaceGlobals(zap.New(core))
	defer restore()
	ctx, cancel := context.WithTimeout(t.Context(), time.Minute)
	diag := tableEmailDiag{operation: "table_email.deliver", ruleID: 7, deliveryID: 5, retryVersion: 1}
	_, finish := diag.stage(ctx, "confirm_delivery")
	cancel()
	cause := &mysqlDriver.MySQLError{Number: 1062, Message: "duplicate private-recipient@example.net"}
	err := finish(fmt.Errorf("secret: %w", cause))
	if !errors.Is(err, cause) || strings.Contains(err.Error(), "secret") || strings.Contains(err.Error(), "private") {
		t.Fatalf("unsafe diagnostic or lost cause: %v", err)
	}
	entry := logs.All()[0]
	fields := entry.ContextMap()
	if entry.Level != zap.WarnLevel || fields["stage"] != "confirm_delivery" || fields["cancelled"] != true || fields["error_class"] != "mysql_1062" || fields["remaining_ms"] == nil || fields["instance"] == "" || fields["elapsed_ms"] == nil || fields["rule_id"] != uint64(7) || fields["delivery_id"] != uint64(5) || fields["retry_version"] != uint64(1) || strings.Contains(fmt.Sprint(fields), "private") {
		t.Fatalf("incorrect or unsafe diagnostic: %v", fields)
	}
}
