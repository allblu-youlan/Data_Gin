//go:build !linux && !darwin

package data_svc

import (
	"context"
	"os"
)

// On platforms without directory flock, isolate attempts and leave crash
// remnants to the existing job expiration cleaner.
func lockOracleExportDirectory(ctx context.Context, _ *os.File) (bool, error) {
	return false, ctx.Err()
}
