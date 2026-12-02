package data_svc

import (
	"errors"
	"time"

	"gin-biz-web-api/job"
	"gin-biz-web-api/pkg/config"
)

func tableEmailSeconds(path string, fallback int) time.Duration {
	seconds := fallback
	if cfg := config.Instance(); cfg != nil && cfg.IsSet(path) {
		seconds = cfg.GetInt(path)
	}
	if seconds < 1 || seconds > 86400 {
		return 0
	}
	return time.Duration(seconds) * time.Second
}

func tableEmailScanBudgets() (oracle, shortDB time.Duration, err error) {
	oracle = tableEmailSeconds("TableEmail.OracleTimeoutSeconds", 30)
	shortDB = tableEmailSeconds("TableEmail.ShortDBTimeoutSeconds", 5)
	// Reserve one short read, one commit, and time for returning to the queue.
	if oracle == 0 || shortDB == 0 || oracle+2*shortDB+time.Second >= job.TableEmailScanTimeout {
		return 0, 0, errors.New("table email: invalid Oracle/short DB budgets for scan timeout")
	}
	return oracle, shortDB, nil
}
