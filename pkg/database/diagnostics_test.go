package database

import (
	"context"
	"fmt"
	"io"
	"net"
	"syscall"
	"testing"
	"time"

	mysqlDriver "github.com/go-sql-driver/mysql"
	"go.uber.org/zap"
	"go.uber.org/zap/zaptest/observer"
)

func TestMySQLDriverLogsOnlyConfirmedSafeCause(t *testing.T) {
	core, logs := observer.New(zap.WarnLevel)
	restore := zap.ReplaceGlobals(zap.New(core))
	defer restore()
	for _, tc := range []struct {
		input any
		want  string
	}{
		{&net.OpError{Op: "read", Err: syscall.ECONNRESET}, "connection_reset"},
		{&net.DNSError{IsTimeout: true, Name: "private-host"}, "network_timeout"},
		{fmt.Errorf("password=secret: %w", io.EOF), "eof"},
		{&mysqlDriver.MySQLError{Number: 1205, Message: "private value"}, "mysql_1205"},
		{fmt.Errorf("secret: %w", context.DeadlineExceeded), "deadline_exceeded"},
		{"unknown auth plugin: secret", "driver_event"},
	} {
		(mysqlDiagnostics{}).Print("password=secret", tc.input)
		entry := logs.TakeAll()[0].ContextMap()
		if len(entry) != 2 || entry["instance"] != InstanceID() || entry["error_class"] != tc.want {
			t.Fatalf("unsafe or incorrect driver fields: %v", entry)
		}
	}
}

func TestMySQLPoolLogsAppliedValues(t *testing.T) {
	core, logs := observer.New(zap.InfoLevel)
	restore := zap.ReplaceGlobals(zap.New(core))
	defer restore()
	cfg := DBClientConfig{MaxOpenConns: 17, MaxIdleConns: 2, ReadTimeout: 14 * time.Second}
	logEffectiveConfig("default", &cfg)
	fields := logs.All()[0].ContextMap()
	if fields["max_open_connections"] != int64(17) || fields["read_timeout"] != 14*time.Second || fields["process_started_at"] == nil || fields["commit"] == "" || fields["instance"] != InstanceID() {
		t.Fatalf("effective pool fields: %v", fields)
	}
}
