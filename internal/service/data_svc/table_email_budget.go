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

type deliveryBudgets struct {
	Claim, SMTP, Confirm, Lease time.Duration
}

func tableEmailDeliveryBudgets() (deliveryBudgets, error) {
	b := deliveryBudgets{
		Claim:   tableEmailSeconds("TableEmail.ClaimTimeoutSeconds", 3),
		SMTP:    tableEmailSeconds("Email.SMTPTimeoutSeconds", 20),
		Confirm: tableEmailSeconds("TableEmail.ConfirmTimeoutSeconds", 5),
		Lease:   tableEmailSeconds("TableEmail.AttemptLeaseSeconds", 60),
	}
	// Include another claim read if the first transaction's commit reply is lost.
	required := 2*b.Claim + b.SMTP + b.Confirm + 2*time.Second
	if b.Claim == 0 || b.SMTP == 0 || b.Confirm == 0 || required >= job.TableEmailDeliveryTimeout || b.Lease < required {
		return b, errors.New("table email: invalid claim, SMTP, confirmation or lease budget")
	}
	return b, nil
}
