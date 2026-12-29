//go:build linux || darwin

package data_svc

import (
	"context"
	"errors"
	"os"
	"syscall"
	"time"
)

func lockOracleExportDirectory(ctx context.Context, file *os.File) (bool, error) {
	for {
		if err := ctx.Err(); err != nil {
			return false, err
		}
		err := syscall.Flock(int(file.Fd()), syscall.LOCK_EX|syscall.LOCK_NB)
		if err == nil {
			return true, nil
		}
		if errors.Is(err, syscall.ENOTSUP) || errors.Is(err, syscall.ENOSYS) {
			return false, nil
		}
		if !errors.Is(err, syscall.EWOULDBLOCK) && !errors.Is(err, syscall.EINTR) {
			return false, err
		}
		select {
		case <-ctx.Done():
			return false, ctx.Err()
		case <-time.After(250 * time.Millisecond):
		}
	}
}
