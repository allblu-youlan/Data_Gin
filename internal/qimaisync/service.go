package qimaisync

import (
	"context"
	"errors"
	"fmt"
	"time"

	"gin-biz-web-api/internal/weather"

	"github.com/google/uuid"
)

type Source interface {
	Read(context.Context, Table, int, func([][]any) error) (int64, error)
}

type Store interface {
	Initialize(context.Context) error
	StartRun(context.Context, string) error
	WriteBatch(context.Context, string, Table, [][]any) error
	Publish(context.Context, string, map[string]int64) error
	FailRun(context.Context, string, error) error
	Cleanup(context.Context) error
}

// Service stages a complete scan before atomically publishing either table.
type Service struct {
	source     Source
	store      Store
	locker     weather.TaskLocker
	lockKey    string
	batchSize  int
	renewEvery time.Duration
}

func NewService(source Source, store Store, locker weather.TaskLocker, lockKey string, batchSize int) *Service {
	return &Service{source: source, store: store, locker: locker, lockKey: lockKey, batchSize: batchSize, renewEvery: 30 * time.Second}
}

func (s *Service) Run(parent context.Context) (resultErr error) {
	if s.source == nil || s.store == nil || s.locker == nil || s.batchSize < 1 || s.renewEvery <= 0 {
		return errors.New("invalid qimai sync service configuration")
	}
	lock, acquired, err := s.locker.Acquire(parent, s.lockKey)
	if err != nil {
		return fmt.Errorf("acquire qimai sync lock: %w", err)
	}
	if !acquired {
		return nil
	}
	defer func() {
		ctx, cancel := context.WithTimeout(context.WithoutCancel(parent), 5*time.Second)
		defer cancel()
		resultErr = errors.Join(resultErr, lock.Release(ctx))
	}()
	renewable, ok := lock.(weather.RenewableTaskLock)
	if !ok {
		return errors.New("qimai sync requires a renewable task lock")
	}
	ctx, cancel := context.WithCancelCause(parent)
	stopped := make(chan struct{})
	go func() {
		defer close(stopped)
		ticker := time.NewTicker(s.renewEvery)
		defer ticker.Stop()
		for {
			select {
			case <-ctx.Done():
				return
			case <-ticker.C:
				if err := renewable.Renew(ctx); err != nil {
					cancel(fmt.Errorf("renew qimai sync lock: %w", err))
					return
				}
			}
		}
	}()
	defer func() { cancel(nil); <-stopped }()
	if err := s.store.Initialize(ctx); err != nil {
		return err
	}
	if err := s.store.Cleanup(ctx); err != nil {
		return err
	}
	runID := uuid.NewString()
	if err := s.store.StartRun(ctx, runID); err != nil {
		return err
	}
	defer func() {
		if resultErr == nil {
			return
		}
		failureCtx, stop := context.WithTimeout(context.WithoutCancel(parent), 10*time.Second)
		defer stop()
		resultErr = errors.Join(resultErr, s.store.FailRun(failureCtx, runID, resultErr))
	}()
	counts := make(map[string]int64, 2)
	for _, table := range Tables() {
		count, err := s.source.Read(ctx, table, s.batchSize, func(rows [][]any) error {
			return s.store.WriteBatch(ctx, runID, table, rows)
		})
		if err != nil {
			return errors.Join(err, context.Cause(ctx))
		}
		counts[table.Target] = count
	}
	// Confirm ownership immediately before the only transaction that changes
	// business rows. The background renewal also cancels an in-flight publish.
	if err := renewable.Renew(ctx); err != nil {
		return fmt.Errorf("confirm qimai sync lock: %w", err)
	}
	if err := context.Cause(ctx); err != nil {
		return err
	}
	if err := s.store.Publish(ctx, runID, counts); err != nil {
		return errors.Join(err, context.Cause(ctx))
	}
	// This touches internal rows only. FailRun preserves a committed SUCCESS
	// marker if cleanup fails; retrying performs housekeeping before the next scan.
	return s.store.Cleanup(ctx)
}
