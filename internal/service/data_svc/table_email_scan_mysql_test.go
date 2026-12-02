package data_svc

import (
	"context"
	"database/sql"
	"errors"
	"os"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"gin-biz-web-api/internal/reportoracle"
	"gin-biz-web-api/model"
	mysqlDriver "github.com/go-sql-driver/mysql"
	"gorm.io/driver/mysql"
	"gorm.io/gorm"
	"gorm.io/gorm/logger"
)

// Each test owns its rule. The environment variable must point at an isolated
// MySQL 8 database used only by this suite, because Scan selects all due rules.
func tableEmailMySQL(t *testing.T) *gorm.DB {
	t.Helper()
	dsn := os.Getenv("TABLE_EMAIL_MYSQL_DSN")
	if dsn == "" {
		t.Skip("set TABLE_EMAIL_MYSQL_DSN to an isolated MySQL 8 test database")
	}
	cfg, err := mysqlDriver.ParseDSN(dsn)
	if err != nil || !strings.HasSuffix(cfg.DBName, "_test") {
		t.Fatal("dedicated _test database required")
	}
	db, err := gorm.Open(mysql.Open(dsn), &gorm.Config{Logger: logger.Default.LogMode(logger.Silent)})
	if err != nil {
		t.Fatal(err)
	}
	pool, err := db.DB()
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { pool.Close() })
	var version string
	if err := db.Raw("SELECT VERSION()").Scan(&version).Error; err != nil || !strings.HasPrefix(version, "8.") {
		t.Fatalf("MySQL 8 required, got %q (%v)", version, err)
	}
	if err := db.AutoMigrate(&model.TableEmailRule{}, &model.TableEmailDelivery{}, &model.AsyncJobOutbox{}); err != nil {
		t.Fatal(err)
	}
	return db
}

func tableEmailDueFixture(t *testing.T, db *gorm.DB) model.TableEmailRule {
	t.Helper()
	r := model.TableEmailRule{Name: "test", Owner: "ERP", TableNameValue: "ORDERS", CursorColumn: "ID", CursorValue: "10", Enabled: true, Generation: 1, LockVersion: 1, RecipientsTemplate: "{{EMAIL}}", SubjectTemplate: "test", BodyTemplate: "body", PollIntervalSeconds: 60, NextCheckAt: time.Now().UTC().Add(-time.Minute)}
	if err := db.Create(&r).Error; err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		db.Exec("DELETE o FROM async_job_outbox o JOIN table_email_deliveries d ON o.task_key = CONCAT('table-email:', d.id, ':', d.retry_version) WHERE d.rule_id = ?", r.ID)
		db.Where("rule_id = ?", r.ID).Delete(&model.TableEmailDelivery{})
		db.Unscoped().Delete(&r)
	})
	return r
}

type tableEmailIntegrationOracle struct {
	tableEmailTestOracle
	empty bool
}

func (o tableEmailIntegrationOracle) InspectResultTable(context.Context, reportoracle.ResultTableRef) ([]reportoracle.ResultColumn, error) {
	return []reportoracle.ResultColumn{{Name: "ID", DataType: "NUMBER"}, {Name: "EMAIL", DataType: "VARCHAR2"}}, nil
}
func (o tableEmailIntegrationOracle) QuerySelect(ctx context.Context, q string, _ ...any) (*sql.Rows, error) {
	// Only the Oracle boundary is substituted. A real local result set exercises
	// the production row iterator and template preparation outside the transaction.
	if strings.Contains(q, "COUNT(*)") {
		return o.db.QueryContext(ctx, "SELECT 1")
	}
	if strings.Contains(q, "MAX(") {
		return o.db.QueryContext(ctx, "SELECT '55'")
	}
	query := "SELECT '11', 'test@example.org'"
	if o.empty {
		query += " WHERE FALSE"
	}
	return o.db.QueryContext(ctx, query)
}
func tableEmailMySQLService(t *testing.T, db *gorm.DB) *TableEmailService {
	t.Helper()
	pool, err := db.DB()
	if err != nil {
		t.Fatal(err)
	}
	return &TableEmailService{db: db, now: func() time.Time { return time.Now().UTC() }, open: func(context.Context, uint) (tableEmailOracle, error) {
		return tableEmailIntegrationOracle{tableEmailTestOracle: tableEmailTestOracle{pool}}, nil
	}}
}

// Hold each caller at its Oracle boundary, so an editor or another worker can
// acquire a real MySQL connection and update the same rule before it resumes.
func holdTableEmailOracle(s *TableEmailService) (<-chan struct{}, func()) {
	open := s.open
	arrived := make(chan struct{}, 2)
	release := make(chan struct{})
	s.open = func(ctx context.Context, id uint) (tableEmailOracle, error) {
		select {
		case arrived <- struct{}{}:
		case <-ctx.Done():
			return nil, ctx.Err()
		}
		select {
		case <-release:
			return open(ctx, id)
		case <-ctx.Done():
			return nil, ctx.Err()
		}
	}
	var once sync.Once
	return arrived, func() { once.Do(func() { close(release) }) }
}
func waitTableEmailOracle(t *testing.T, arrived <-chan struct{}) {
	t.Helper()
	select {
	case <-arrived:
	case <-time.After(4 * time.Second):
		t.Fatal("Oracle stage did not start, possibly blocked on a MySQL lock")
	}
}
func startTableEmailScan(ctx context.Context, s *TableEmailService) <-chan error {
	done := make(chan error, 1)
	go func() { done <- s.Scan(ctx) }()
	return done
}
func assertTableEmailBatch(t *testing.T, db *gorm.DB, ruleID uint, cursor string, count int64) {
	t.Helper()
	var rule model.TableEmailRule
	if err := db.Unscoped().First(&rule, ruleID).Error; err != nil || rule.CursorValue != cursor {
		t.Fatalf("cursor %q, want %q, err %v", rule.CursorValue, cursor, err)
	}
	var snapshots, outbox int64
	if err := db.Model(&model.TableEmailDelivery{}).Where("rule_id = ?", ruleID).Count(&snapshots).Error; err != nil {
		t.Fatal(err)
	}
	if err := db.Raw("SELECT COUNT(*) FROM async_job_outbox o JOIN table_email_deliveries d ON o.task_key = CONCAT('table-email:',d.id,':0') WHERE d.rule_id = ?", ruleID).Scan(&outbox).Error; err != nil {
		t.Fatal(err)
	}
	if snapshots != count || outbox != count {
		t.Fatalf("snapshots=%d outbox=%d, want %d of each", snapshots, outbox, count)
	}
}

func TestTableEmailMySQLConcurrentScan(t *testing.T) {
	for _, empty := range []bool{false, true} {
		name := "records"
		if empty {
			name = "empty"
		}
		t.Run(name, func(t *testing.T) {
			db := tableEmailMySQL(t)
			rule := tableEmailDueFixture(t, db)
			s := tableEmailMySQLService(t, db)
			pool, _ := db.DB()
			s.open = func(context.Context, uint) (tableEmailOracle, error) {
				return tableEmailIntegrationOracle{tableEmailTestOracle: tableEmailTestOracle{pool}, empty: empty}, nil
			}
			arrived, release := holdTableEmailOracle(s)
			defer release()
			var updates atomic.Int32
			if err := db.Callback().Update().After("gorm:update").Register("test:count_cursor", func(tx *gorm.DB) {
				if tx.Statement.Table == rule.TableName() {
					updates.Add(1)
				}
			}); err != nil {
				t.Fatal(err)
			}
			first := startTableEmailScan(t.Context(), s)
			second := startTableEmailScan(t.Context(), s)
			waitTableEmailOracle(t, arrived)
			waitTableEmailOracle(t, arrived)
			if inUse := pool.Stats().InUse; inUse != 0 {
				t.Fatalf("Oracle wait holds %d MySQL connection(s)", inUse)
			}
			release()
			if err := <-first; err != nil {
				t.Fatal(err)
			}
			if err := <-second; err != nil {
				t.Fatal(err)
			}
			if updates.Load() != 1 {
				t.Fatalf("committed %d cursor/schedule updates", updates.Load())
			}
			if empty {
				assertTableEmailBatch(t, db, rule.ID, "10", 0)
			} else {
				assertTableEmailBatch(t, db, rule.ID, "11", 1)
			}
		})
	}
}

func TestTableEmailMySQLEditPreservesScanState(t *testing.T) {
	db := tableEmailMySQL(t)
	r := tableEmailDueFixture(t, db)
	edit := tableEmailMySQLService(t, db)
	arrived, release := holdTableEmailOracle(edit)
	defer release()
	result := make(chan error, 1)
	input := tableEmailInput(r)
	input.Name = "updated"
	go func() { _, err := edit.Save(t.Context(), 42, r.ID, input); result <- err }()
	waitTableEmailOracle(t, arrived)
	scan := tableEmailMySQLService(t, db)
	if err := scan.Scan(t.Context()); err != nil {
		t.Fatal(err)
	}
	var advanced, saved model.TableEmailRule
	if err := db.First(&advanced, r.ID).Error; err != nil {
		t.Fatal(err)
	}
	release()
	if err := <-result; err != nil {
		t.Fatal(err)
	}
	if err := db.First(&saved, r.ID).Error; err != nil {
		t.Fatal(err)
	}
	if saved.Name != input.Name || saved.LockVersion != 2 || saved.CursorValue != "11" || !saved.NextCheckAt.Equal(advanced.NextCheckAt) || saved.LastCheckedAt == nil || advanced.LastCheckedAt == nil || !saved.LastCheckedAt.Equal(*advanced.LastCheckedAt) || saved.Generation != advanced.Generation {
		t.Fatalf("scan state lost, before=%+v after=%+v", advanced, saved)
	}
}
func TestTableEmailMySQLOutboxRollback(t *testing.T) {
	db := tableEmailMySQL(t)
	r := tableEmailDueFixture(t, db)
	s := tableEmailMySQLService(t, db)
	var fail atomic.Bool
	fail.Store(true)
	if err := db.Callback().Create().Before("gorm:create").Register("test:fail_outbox", func(tx *gorm.DB) {
		if tx.Statement.Table == "async_job_outbox" && fail.Load() {
			tx.AddError(errors.New("injected outbox failure"))
		}
	}); err != nil {
		t.Fatal(err)
	}
	if err := s.Scan(t.Context()); err == nil {
		t.Fatal("missing Outbox error")
	}
	assertTableEmailBatch(t, db, r.ID, "10", 0)
	fail.Store(false)
	if err := s.Scan(t.Context()); err != nil {
		t.Fatal(err)
	}
	assertTableEmailBatch(t, db, r.ID, "11", 1)
}

type tableEmailLostCommitPool struct{ *sql.DB }

func (p tableEmailLostCommitPool) BeginTx(ctx context.Context, opts *sql.TxOptions) (gorm.ConnPool, error) {
	tx, err := p.DB.BeginTx(ctx, opts)
	if err != nil {
		return nil, err
	}
	return &tableEmailLostCommitTx{tx}, nil
}

type tableEmailLostCommitTx struct{ *sql.Tx }

func (tx *tableEmailLostCommitTx) Commit() error {
	if err := tx.Tx.Commit(); err != nil {
		return err
	}
	return mysqlDriver.ErrInvalidConn
}
func TestTableEmailMySQLRecoversFromLostCommitResponse(t *testing.T) {
	db := tableEmailMySQL(t)
	r := tableEmailDueFixture(t, db)
	s := tableEmailMySQLService(t, db)
	pool, _ := db.DB()
	s.db = db.WithContext(t.Context())
	s.db.Statement.ConnPool = tableEmailLostCommitPool{pool}
	if err := s.Scan(t.Context()); !errors.Is(err, mysqlDriver.ErrInvalidConn) {
		t.Fatalf("expected ambiguous commit, got %v", err)
	}
	s = tableEmailMySQLService(t, db)
	s.open = func(context.Context, uint) (tableEmailOracle, error) {
		t.Fatal("replayed an already committed scan")
		return nil, nil
	}
	if err := s.Scan(t.Context()); err != nil {
		t.Fatal(err)
	}
	assertTableEmailBatch(t, db, r.ID, "11", 1)
}
func TestTableEmailMySQLInFlightScanInvalidated(t *testing.T) {
	for _, mode := range []string{"pause", "delete", "reschedule", "advance cursor", "change generation", "edit during Oracle failure"} {
		t.Run(mode, func(t *testing.T) {
			db := tableEmailMySQL(t)
			r := tableEmailDueFixture(t, db)
			s := tableEmailMySQLService(t, db)
			if mode == "edit during Oracle failure" {
				s.open = func(context.Context, uint) (tableEmailOracle, error) {
					return nil, errors.New("injected Oracle failure")
				}
			}
			arrived, release := holdTableEmailOracle(s)
			defer release()
			done := startTableEmailScan(t.Context(), s)
			waitTableEmailOracle(t, arrived)
			var err error
			later := r.NextCheckAt.Add(time.Hour)
			expectedCursor := "10"
			switch mode {
			case "pause":
				input := tableEmailInput(r)
				input.Enabled = false
				pause := tableEmailMySQLService(t, db)
				pause.open = func(context.Context, uint) (tableEmailOracle, error) {
					t.Fatal("pause contacted Oracle")
					return nil, nil
				}
				_, err = pause.Save(t.Context(), 9, r.ID, input)
			case "delete":
				err = s.Delete(t.Context(), r.ID, r.LockVersion)
			case "advance cursor":
				expectedCursor = "12"
				err = db.Model(&r).Update("cursor_value", expectedCursor).Error
			case "change generation":
				err = db.Model(&r).Update("generation", 2).Error
			case "reschedule":
				err = db.Model(&r).Update("next_check_at", later).Error
			default:
				err = db.Model(&r).Updates(map[string]any{"lock_version": 2, "last_error": "newer"}).Error
			}
			if err != nil {
				t.Fatal(err)
			}
			release()
			if err := <-done; err != nil {
				t.Fatal(err)
			}
			assertTableEmailBatch(t, db, r.ID, expectedCursor, 0)
			var saved model.TableEmailRule
			if err := db.Unscoped().First(&saved, r.ID).Error; err != nil {
				t.Fatal(err)
			}
			if saved.LastCheckedAt != nil || (mode == "edit during Oracle failure" && saved.LastError != "newer") {
				t.Fatalf("stale scan overwrote state: %+v", saved)
			}
		})
	}
}

func TestTableEmailMySQLSaveValidatesBaselineBeforeCommit(t *testing.T) {
	db := tableEmailMySQL(t)
	s := tableEmailMySQLService(t, db)
	input := TableEmailRuleInput{Name: "baseline", Owner: "ERP", TableName: "ORDERS", CursorColumn: "ID", RecipientsTemplate: "{{EMAIL}}", SubjectTemplate: "subject", BodyTemplate: "body", Enabled: true, PollIntervalSeconds: 60}
	r, err := s.Save(t.Context(), 7, 0, input)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { db.Unscoped().Delete(r) })
	if r.Generation != 1 || r.CursorValue != "55" {
		t.Fatalf("initial high water %+v", r)
	}
	input = tableEmailInput(*r)
	input.Enabled = false
	paused, err := s.Save(t.Context(), 7, r.ID, input)
	if err != nil {
		t.Fatal(err)
	}
	input = tableEmailInput(*paused)
	input.Enabled = true
	resumed, err := s.Save(t.Context(), 7, r.ID, input)
	if err != nil {
		t.Fatal(err)
	}
	if resumed.Generation != 2 || resumed.CursorValue != "55" {
		t.Fatalf("resume high water %+v", resumed)
	}

	edit := tableEmailMySQLService(t, db)
	arrived, release := holdTableEmailOracle(edit)
	defer release()
	done := make(chan error, 1)
	editInput := tableEmailInput(*resumed)
	editInput.Name = "stale"
	go func() { _, err := edit.Save(t.Context(), 7, r.ID, editInput); done <- err }()
	waitTableEmailOracle(t, arrived)
	currentInput := tableEmailInput(*resumed)
	currentInput.Name = "new"
	if _, err := s.Save(t.Context(), 7, r.ID, currentInput); err != nil {
		t.Fatal(err)
	}
	release()
	if err := <-done; !errors.Is(err, ErrTableEmailConflict) {
		t.Fatalf("concurrent edit did not conflict: %v", err)
	}
}

func TestTableEmailScanYieldsBeforeStartingOracle(t *testing.T) {
	state := &tableEmailScanConnectionState{fixture: &tableEmailSQLFixture{mode: "scan", ruleEnabled: true}}
	service := newTableEmailScanConnectionService(t, state)
	ctx, cancel := context.WithTimeout(t.Context(), time.Second)
	defer cancel()
	if err := service.Scan(ctx); err != nil {
		t.Fatal(err)
	}
	if state.oracleCalls != 0 || state.begins != 0 || state.writes != 0 {
		t.Fatalf("started a batch without time to finish: %+v", state)
	}
}
