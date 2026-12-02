package data_svc

import (
	"context"
	"database/sql"
	"errors"
	"sync/atomic"
	"testing"
	"time"

	"gin-biz-web-api/job"
	"gin-biz-web-api/model"
	"gin-biz-web-api/pkg/email"
	mysqlDriver "github.com/go-sql-driver/mysql"
	"gorm.io/gorm"
)

func tableEmailDeliveryFixture(t *testing.T) (*gorm.DB, *TableEmailService, job.TableEmailDeliveryPayload) {
	t.Helper()
	db := tableEmailMySQL(t)
	r := tableEmailDueFixture(t, db)
	delivery, err := newTableEmailDelivery(r, map[string]any{"ID": "11", "EMAIL": "local@example.org"})
	if err != nil {
		t.Fatal(err)
	}
	if err := db.Create(&delivery).Error; err != nil {
		t.Fatal(err)
	}
	return db, tableEmailMySQLService(t, db), job.TableEmailDeliveryPayload{DeliveryID: delivery.ID}
}
func storedTableEmail(t *testing.T, db *gorm.DB, id uint) model.TableEmailDelivery {
	t.Helper()
	var d model.TableEmailDelivery
	if err := db.First(&d, id).Error; err != nil {
		t.Fatal(err)
	}
	return d
}
func TestTableEmailMySQLExclusiveSendAndConfirmationRetry(t *testing.T) {
	db, s, p := tableEmailDeliveryFixture(t)
	var calls, confirms atomic.Int32
	var accepted atomic.Bool
	inSMTP := make(chan struct{})
	release := make(chan struct{})
	defer func() {
		select {
		case <-release:
		default:
			close(release)
		}
	}()
	s.send = func(ctx context.Context, _ []string, _, _ string) error {
		if calls.Add(1) != 1 {
			return errors.New("duplicate send")
		}
		close(inSMTP)
		select {
		case <-release:
			accepted.Store(true)
			return nil
		case <-ctx.Done():
			return ctx.Err()
		}
	}
	if err := db.Callback().Update().Before("gorm:update").Register("test:lose_first_confirm", func(tx *gorm.DB) {
		if accepted.Load() && tx.Statement.Table == "table_email_deliveries" && confirms.Add(1) == 1 {
			tx.AddError(mysqlDriver.ErrInvalidConn)
		}
	}); err != nil {
		t.Fatal(err)
	}
	done := make(chan error, 1)
	go func() { done <- s.Deliver(t.Context(), p, true) }()
	waitTableEmailOracle(t, inSMTP)
	pool, _ := db.DB()
	if pool.Stats().InUse != 0 {
		t.Fatal("SMTP wait held a MySQL transaction")
	}
	claimed := storedTableEmail(t, db, p.DeliveryID)
	if claimed.Status != "sending" || claimed.Attempts != 1 || claimed.AttemptToken == "" || claimed.AttemptStartedAt == nil || claimed.AttemptExpiresAt == nil {
		t.Fatalf("incomplete durable claim: %+v", claimed)
	}
	if err := s.Deliver(t.Context(), p, true); err != nil {
		t.Fatal(err)
	}
	close(release)
	if err := <-done; err != nil {
		t.Fatal(err)
	}
	if d := storedTableEmail(t, db, p.DeliveryID); d.Status != "sent" || d.SentAt == nil || d.Attempts != 1 || calls.Load() != 1 || confirms.Load() < 2 {
		t.Fatalf("accepted mail not safely confirmed: %+v, sends=%d confirms=%d", d, calls.Load(), confirms.Load())
	}
}
func TestTableEmailMySQLUnknownRequiresAuditedNewVersion(t *testing.T) {
	db, s, p := tableEmailDeliveryFixture(t)
	if err := db.AutoMigrate(&model.AuthAudit{}); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { db.Where("target_id=? AND actor_user_id=?", p.DeliveryID, 421).Delete(&model.AuthAudit{}) })
	var calls int
	s.send = func(context.Context, []string, string, string) error {
		calls++
		return &email.SMTPError{Stage: "smtp_send", Unknown: true}
	}
	_ = s.Deliver(t.Context(), p, true)
	if d := storedTableEmail(t, db, p.DeliveryID); d.Status != "unknown" || d.LastError == "" || d.SentAt != nil {
		t.Fatalf("missing unknown outcome: %+v", d)
	}
	_ = s.Deliver(t.Context(), p, true)
	if err := s.Retry(t.Context(), p.DeliveryID); err == nil {
		t.Fatal("ordinary retry accepted unknown")
	}
	if calls != 1 {
		t.Fatalf("unknown sent %d times", calls)
	}
	if err := s.ResendUnknown(t.Context(), 421, p.DeliveryID, 0, "已核对受理日志"); err != nil {
		t.Fatal(err)
	}
	if err := s.ResendUnknown(t.Context(), 421, p.DeliveryID, 0, "重复请求"); err == nil {
		t.Fatal("stale resend allowed")
	}
	var audits, outbox int64
	if err := db.Model(&model.AuthAudit{}).Where("actor_user_id = ? AND target_id = ? AND reason = ?", 421, p.DeliveryID, "已核对受理日志").Count(&audits).Error; err != nil {
		t.Fatal(err)
	}
	d := storedTableEmail(t, db, p.DeliveryID)
	expected, err := tableEmailOutbox(d, time.Now())
	if err != nil {
		t.Fatal(err)
	}
	if err := db.Model(&model.AsyncJobOutbox{}).Where("task_key = ?", expected.TaskKey).Count(&outbox).Error; err != nil {
		t.Fatal(err)
	}
	if d.RetryVersion != 1 || d.Status != "queued" || audits != 1 || outbox != 1 {
		t.Fatalf("manual resend missing durable updates: %+v audit=%d outbox=%d", d, audits, outbox)
	}
	if err := s.Deliver(t.Context(), p, true); err != nil {
		t.Fatal(err)
	}
	if calls != 1 {
		t.Fatal("old task sent after manual retry")
	}
}
func TestTableEmailMySQLRecoveryFencesLateAcceptedAttempt(t *testing.T) {
	db, s, p := tableEmailDeliveryFixture(t)
	inSMTP := make(chan struct{})
	release := make(chan struct{})
	defer func() {
		select {
		case <-release:
		default:
			close(release)
		}
	}()
	var calls atomic.Int32
	s.send = func(ctx context.Context, _ []string, _, _ string) error {
		calls.Add(1)
		close(inSMTP)
		select {
		case <-release:
			return nil
		case <-ctx.Done():
			return ctx.Err()
		}
	}
	done := make(chan error, 1)
	go func() { done <- s.Deliver(t.Context(), p, true) }()
	waitTableEmailOracle(t, inSMTP)
	if err := db.Model(&model.TableEmailDelivery{}).Where("id=?", p.DeliveryID).Update("attempt_expires_at", time.Now().Add(-time.Second)).Error; err != nil {
		t.Fatal(err)
	}
	if err := s.RecoverExpired(t.Context()); err != nil {
		t.Fatal(err)
	}
	close(release)
	<-done
	if d := storedTableEmail(t, db, p.DeliveryID); d.Status != "unknown" || d.SentAt != nil || calls.Load() != 1 {
		t.Fatalf("late confirmation overwrote recovery: %+v", d)
	}
	_ = s.Deliver(t.Context(), p, true)
	if calls.Load() != 1 {
		t.Fatal("expired claim resent")
	}
}

// Fail one COMMIT response after MySQL has either committed or rolled
// back the claim. The caller can learn which happened only by reading the row.
type tableEmailCommitResponsePool struct {
	*sql.DB
	commits        atomic.Int32
	loseResponseAt int32
	committed      bool
}

func (p *tableEmailCommitResponsePool) BeginTx(ctx context.Context, opts *sql.TxOptions) (gorm.ConnPool, error) {
	tx, err := p.DB.BeginTx(ctx, opts)
	if err != nil {
		return nil, err
	}
	return &tableEmailCommitResponseTx{Tx: tx, pool: p}, nil
}

type tableEmailCommitResponseTx struct {
	*sql.Tx
	pool *tableEmailCommitResponsePool
}

func (tx *tableEmailCommitResponseTx) Commit() error {
	if tx.pool.commits.Add(1) == tx.pool.loseResponseAt {
		if tx.pool.committed {
			if err := tx.Tx.Commit(); err != nil {
				return err
			}
		} else {
			if err := tx.Tx.Rollback(); err != nil {
				return err
			}
		}
		return mysqlDriver.ErrInvalidConn
	}
	return tx.Tx.Commit()
}
func TestTableEmailMySQLIndeterminateClaimChecksPersistedToken(t *testing.T) {
	for _, commit := range []bool{true, false} {
		name := "rolled back"
		if commit {
			name = "committed"
		}
		t.Run(name, func(t *testing.T) {
			db, s, p := tableEmailDeliveryFixture(t)
			pool, _ := db.DB()
			s.db = db.WithContext(t.Context())
			s.db.Statement.ConnPool = &tableEmailCommitResponsePool{DB: pool, committed: commit, loseResponseAt: 1}
			var calls int
			s.send = func(context.Context, []string, string, string) error {
				calls++
				d := storedTableEmail(t, db, p.DeliveryID)
				if d.Status != "sending" || d.AttemptToken == "" {
					t.Fatalf("sent without durable token: %+v", d)
				}
				return nil
			}
			err := s.Deliver(t.Context(), p, true)
			d := storedTableEmail(t, db, p.DeliveryID)
			if commit {
				if err != nil || d.Status != "sent" || calls != 1 {
					t.Fatalf("failed to reconcile committed claim %+v calls=%d err=%v", d, calls, err)
				}
			} else if err == nil || calls != 0 || d.Status != "queued" {
				t.Fatalf("sent on missing claim %+v calls=%d err=%v", d, calls, err)
			}
		})
	}
}

func TestTableEmailMySQLAcceptedConfirmationCommitResponseLost(t *testing.T) {
	db, s, p := tableEmailDeliveryFixture(t)
	pool, _ := db.DB()
	loss := &tableEmailCommitResponsePool{DB: pool, committed: true, loseResponseAt: 2}
	s.db = db.WithContext(t.Context())
	s.db.Statement.ConnPool = loss
	var calls int
	s.send = func(context.Context, []string, string, string) error { calls++; return nil }
	if err := s.Deliver(t.Context(), p, true); err != nil {
		t.Fatal(err)
	}
	if d := storedTableEmail(t, db, p.DeliveryID); d.Status != "sent" || d.SentAt == nil || loss.commits.Load() < 2 || calls != 1 {
		t.Fatalf("confirmation lost after COMMIT %+v sends=%d commits=%d", d, calls, loss.commits.Load())
	}
}

func TestTableEmailMySQLStaleClaimCannotConfirm(t *testing.T) {
	for _, changed := range []string{"attempt_token", "retry_version"} {
		t.Run(changed, func(t *testing.T) {
			db, s, p := tableEmailDeliveryFixture(t)
			var value any = "different-attempt"
			if changed == "retry_version" {
				value = 1
			}
			s.send = func(context.Context, []string, string, string) error {
				return db.Model(&model.TableEmailDelivery{}).Where("id=?", p.DeliveryID).Update(changed, value).Error
			}
			_ = s.Deliver(t.Context(), p, true)
			if d := storedTableEmail(t, db, p.DeliveryID); d.Status != "sending" || d.SentAt != nil {
				t.Fatalf("confirmed someone else's attempt: %+v", d)
			}
		})
	}
}
func TestTableEmailMySQLAcceptedButUnconfirmedRecoversToUnknown(t *testing.T) {
	db, s, p := tableEmailDeliveryFixture(t)
	var calls atomic.Int32
	s.send = func(context.Context, []string, string, string) error { calls.Add(1); return nil }
	var fail atomic.Bool
	fail.Store(true)
	if err := db.Callback().Update().Before("gorm:update").Register("test:unavailable_after_acceptance", func(tx *gorm.DB) {
		if fail.Load() && calls.Load() > 0 && tx.Statement.Table == "table_email_deliveries" {
			tx.AddError(mysqlDriver.ErrInvalidConn)
		}
	}); err != nil {
		t.Fatal(err)
	}
	if err := s.Deliver(t.Context(), p, true); err == nil {
		t.Fatal("confirmation failure swallowed")
	}
	fail.Store(false)
	_ = s.Deliver(t.Context(), p, true)
	d := storedTableEmail(t, db, p.DeliveryID)
	if d.Status != "sending" || calls.Load() != 1 {
		t.Fatalf("resubmitted unconfirmed delivery: %+v sends=%d", d, calls.Load())
	}
	if err := db.Model(&d).Update("attempt_expires_at", time.Now().Add(-time.Second)).Error; err != nil {
		t.Fatal(err)
	}
	if err := s.RecoverExpired(t.Context()); err != nil {
		t.Fatal(err)
	}
	if d = storedTableEmail(t, db, p.DeliveryID); d.Status != "unknown" || d.SentAt != nil {
		t.Fatalf("failed to surface unknown result: %+v", d)
	}
}

func TestTableEmailMySQLUnknownResendRollsBackOnOutboxFailure(t *testing.T) {
	db, s, p := tableEmailDeliveryFixture(t)
	if err := db.AutoMigrate(&model.AuthAudit{}); err != nil {
		t.Fatal(err)
	}
	if err := db.Model(&model.TableEmailDelivery{}).Where("id=?", p.DeliveryID).Update("status", "unknown").Error; err != nil {
		t.Fatal(err)
	}
	if err := db.Callback().Create().Before("gorm:create").Register("test:no_resend_outbox", func(tx *gorm.DB) {
		if tx.Statement.Table == "async_job_outbox" {
			tx.AddError(errors.New("injected outbox failure"))
		}
	}); err != nil {
		t.Fatal(err)
	}
	if err := s.ResendUnknown(t.Context(), 421, p.DeliveryID, 0, "已核对受理日志"); err == nil {
		t.Fatal("missing outbox failure")
	}
	if d := storedTableEmail(t, db, p.DeliveryID); d.Status != "unknown" || d.RetryVersion != 0 {
		t.Fatalf("advanced without outbox: %+v", d)
	}
	var audits int64
	if err := db.Model(&model.AuthAudit{}).Where("target_id=? AND actor_user_id=?", p.DeliveryID, 421).Count(&audits).Error; err != nil || audits != 0 {
		t.Fatalf("orphan resend audit=%d err=%v", audits, err)
	}
}
