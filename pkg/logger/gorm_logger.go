// 自定义 gorm 的 logger
// document link: https://gorm.io/docs/logger.html
package logger

import (
	"context"
	"errors"
	"path/filepath"
	"runtime"
	"strings"
	"time"

	"go.uber.org/zap"
	"gorm.io/gorm"
	gormLogger "gorm.io/gorm/logger"

	"gin-biz-web-api/pkg/database"
	"gin-biz-web-api/pkg/helper/strx"
)

// GormLogger 操作对象，实现 gormLogger.Interface
type GormLogger struct {
	ZapLogger     *zap.Logger
	SlowThreshold time.Duration
}

// NewGormLogger 实例化一个 GormLogger 对象
func NewGormLogger() GormLogger {
	return GormLogger{
		ZapLogger:     Logger,                 // 使用全局的 logger.Logger 对象（即 *zap.Logger）
		SlowThreshold: 200 * time.Millisecond, // 慢查询阀值，单位为：毫秒（千分之一秒）
	}
}

// LogMode 实现 gormLogger.Interface 的 LogMode 方法
func (l GormLogger) LogMode(level gormLogger.LogLevel) gormLogger.Interface {
	return GormLogger{
		ZapLogger:     l.ZapLogger,
		SlowThreshold: l.SlowThreshold,
	}
}

// Info 实现 gormLogger.Interface 的 Info 方法
func (l GormLogger) Info(ctx context.Context, str string, args ...interface{}) {
	l.logger().Sugar().Debugf(str, args...)
}

// Warn 实现 gormLogger.Interface 的 Warn 方法
func (l GormLogger) Warn(ctx context.Context, str string, args ...interface{}) {
	l.logger().Sugar().Warnf(str, args...)
}

// Error 实现 gormLogger.Interface 的 Error 方法
func (l GormLogger) Error(ctx context.Context, str string, args ...interface{}) {
	l.logger().Sugar().Errorf(str, args...)
}

// Trace 实现 gormLogger.Interface 的 Trace 方法
// 跟踪打印 sql 信息
func (l GormLogger) Trace(ctx context.Context, begin time.Time, fc func() (string, int64), err error) {
	database.RecordResult(err)
	if ctx.Value(databaseStageKey{}) != nil {
		return
	}

	// 获取运行时间
	elapsed := time.Since(begin)
	connectivityFailure := database.IsConnectivityError(err)
	errorLevel := zap.ErrorLevel
	if errors.Is(err, gorm.ErrRecordNotFound) {
		errorLevel = zap.WarnLevel
	}
	core := l.ZapLogger.Core()
	logError := err != nil && core.Enabled(errorLevel)
	logSlow := !connectivityFailure && l.SlowThreshold != 0 && elapsed > l.SlowThreshold && core.Enabled(zap.WarnLevel)
	logDebug := core.Enabled(zap.DebugLevel)
	if !logError && !logSlow && !logDebug {
		return
	}
	// GORM 1.23 hands custom loggers an already interpolated statement. Never
	// persist it: it may contain credentials, tokens or report parameters.
	_, rows := fc()

	// 通用字段
	logFields := []zap.Field{
		zap.String("sql", "[parameterized statement omitted]"),
		zap.String("took time", strx.StrMicroseconds(elapsed)),
		zap.Int64("affected rows", rows), // 受影响的行数
	}
	logger := l.logger()

	// gorm 错误
	if logError {
		if stats, ok := database.ConnectionStats(); ok {
			logFields = append(logFields,
				zap.Int("db_open_connections", stats.OpenConnections),
				zap.Int("db_in_use_connections", stats.InUse),
				zap.Int("db_idle_connections", stats.Idle),
				zap.Int64("db_wait_count", stats.WaitCount),
				zap.Duration("db_wait_duration", stats.WaitDuration),
			)
		}
		// 记录未找到的错误使用 warning 等级
		if errors.Is(err, gorm.ErrRecordNotFound) {
			logger.Warn("Database ErrRecordNotFound", logFields...)
		} else {
			// 其他错误使用 error 等级
			logFields = append(logFields, zap.String("error_class", database.FailureClass(err)))
			logger.Error("Database Error", logFields...)
		}
	}

	// 慢查询日志
	if logSlow {
		logger.Warn("Database Slow Log", logFields...)
	}

	// 记录所有的 sql 请求
	if logDebug {
		logger.Debug("Database Query", logFields...)
	}

}

// logger 内用的辅助方法，确保 Zap 内置信息 Caller 的准确性（如 model/user_model.go:135）
func (l GormLogger) logger() *zap.Logger {

	// 跳过 gorm 内置的调用
	var (
		gormPackage    = filepath.Join("gorm.io", "gorm")
		zapGormPackage = filepath.Join("moul.io", "zapgorm2")
	)

	// 减去一次封装，以及一次在 logger 初始化里添加 zap.AddCallerSkip(1)
	clone := l.ZapLogger.WithOptions(zap.AddCallerSkip(-2))

	for i := 2; i < 15; i++ {
		_, file, _, ok := runtime.Caller(i)
		switch {
		case !ok:
		case strings.HasSuffix(file, "_test.go"):
		case strings.Contains(file, gormPackage):
		case strings.Contains(file, zapGormPackage):
		default:
			// 返回一个附带跳过行号的新的 zap logger
			return clone.WithOptions(zap.AddCallerSkip(i))
		}
	}

	return l.ZapLogger
}
