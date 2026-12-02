package logger

import "context"

type databaseStageKey struct{}

// WithDatabaseStage marks operations whose owner reports a timed, redacted
// diagnostic. GORM still updates the availability gate on their SQL results.
func WithDatabaseStage(ctx context.Context) context.Context {
	return context.WithValue(ctx, databaseStageKey{}, true)
}
