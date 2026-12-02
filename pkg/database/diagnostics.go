package database

import (
	"context"
	"database/sql"
	"database/sql/driver"
	"errors"
	"fmt"
	"io"
	"net"
	"os"
	"regexp"
	"runtime/debug"
	"syscall"
	"time"

	mysqlDriver "github.com/go-sql-driver/mysql"
	"go.uber.org/zap"
)

var (
	processStartedAt = time.Now().UTC()
	instanceID       = func() string {
		host, _ := os.Hostname()
		return fmt.Sprintf("%s/%d/%d", host, os.Getpid(), processStartedAt.UnixNano())
	}()
	// Docker build contexts exclude .git; release builds can inject the revision.
	buildRevision  string
	revisionFormat = regexp.MustCompile("^[0-9a-fA-F]{7,64}$")
)

func applicationRevision() string {
	if revisionFormat.MatchString(buildRevision) {
		return buildRevision
	}
	if info, ok := debug.ReadBuildInfo(); ok {
		for _, setting := range info.Settings {
			if setting.Key == "vcs.revision" && revisionFormat.MatchString(setting.Value) {
				return setting.Value
			}
		}
	}
	return "unknown"
}

func InstanceID() string { return instanceID }

func logEffectiveConfig(group string, cfg *DBClientConfig) {
	zap.L().Info("MySQL pool initialized",
		zap.String("group", group), zap.String("instance", instanceID),
		zap.Time("process_started_at", processStartedAt), zap.String("commit", applicationRevision()),
		zap.Int("max_open_connections", cfg.MaxOpenConns), zap.Int("max_idle_connections", cfg.MaxIdleConns),
		zap.Duration("max_lifetime", cfg.ConnMaxLifetime), zap.Duration("max_idle_time", cfg.ConnMaxIdleTime),
		zap.Duration("connect_timeout", cfg.ConnectTimeout), zap.Duration("read_timeout", cfg.ReadTimeout),
		zap.Duration("write_timeout", cfg.WriteTimeout))
}

// FailureClass contains only recognized codes and fixed categories. Driver
// messages can include credentials, the SQL payload or the entire bad value.
func FailureClass(err error) string {
	var mysqlErr *mysqlDriver.MySQLError
	var networkErr net.Error
	var coded interface{ Code() int }
	switch {
	case err == nil:
		return "ok"
	case errors.As(err, &mysqlErr):
		return fmt.Sprintf("mysql_%d", mysqlErr.Number)
	case errors.Is(err, context.DeadlineExceeded):
		return "deadline_exceeded"
	case errors.Is(err, context.Canceled):
		return "cancelled"
	case errors.Is(err, syscall.ECONNRESET):
		return "connection_reset"
	case errors.Is(err, syscall.ECONNREFUSED):
		return "connection_refused"
	case errors.Is(err, io.ErrUnexpectedEOF):
		return "unexpected_eof"
	case errors.Is(err, io.EOF):
		return "eof"
	case errors.As(err, &networkErr) && networkErr.Timeout():
		return "network_timeout"
	case errors.Is(err, mysqlDriver.ErrInvalidConn), errors.Is(err, driver.ErrBadConn), errors.Is(err, sql.ErrConnDone):
		return "invalid_connection"
	case errors.Is(err, ErrUnavailable):
		return "database_unavailable"
	case errors.As(err, &coded):
		return fmt.Sprintf("oracle_%05d", coded.Code())
	default:
		return "operation_failed"
	}
}

type mysqlDiagnostics struct{}

// The driver has no request context. Correlate by instance and timestamp only.
func (mysqlDiagnostics) Print(args ...interface{}) {
	class := "driver_event"
	for _, arg := range args {
		if err, ok := arg.(error); ok {
			class = FailureClass(err)
			break
		}
	}
	zap.L().Warn("MySQL driver event", zap.String("instance", instanceID), zap.String("error_class", class))
}
