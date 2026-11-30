package data_svc

import (
	"context"
	"errors"
	"strings"
	"testing"
	"time"

	"gin-biz-web-api/connector/caiyun"
	"gin-biz-web-api/internal/dao/data_dao"
	"gin-biz-web-api/pkg/providerhttp"
)

func TestMallWeatherFailureFinalizationSurvivesParentCancellation(t *testing.T) {
	type traceKey struct{}
	parent, cancel := context.WithCancel(context.WithValue(context.Background(), traceKey{}, "weather-attempt"))
	defer cancel()
	store := &weatherFailureContextStore{fakeMallWeatherTaskStore: newFakeMallWeatherTaskStore(data_dao.FetchAttemptDispositionAcquired)}
	store.finalize = func(ctx context.Context) error {
		// Cancellation after Fail starts must not roll back the failure audit.
		cancel()
		if got := ctx.Value(traceKey{}); got != "weather-attempt" {
			t.Errorf("failure context trace value = %v", got)
		}
		return ctx.Err()
	}
	processor := newTestMallWeatherProcessor(t, &fakeMallWeatherProvider{}, store)
	cause := &caiyun.ProviderError{Class: providerhttp.ErrorClassTransport, Retryable: true}
	err := processor.finishFailure(parent, store.execution, weatherFailureContextInput(), cause, true)
	if store.failure.ErrorCode != "PROVIDER_REQUEST_FAILED" {
		t.Fatalf("failure audit was not persisted after parent cancellation: error=%v", err)
	}
	var processError *MallWeatherProcessError
	if !errors.As(err, &processError) || processError.Code != "PROVIDER_REQUEST_FAILED" || !errors.Is(err, cause) {
		t.Fatalf("original provider failure was replaced: %v", err)
	}
}

func TestMallWeatherFailureFinalizationHasIndependentDeadline(t *testing.T) {
	parentDeadline := time.Now().Add(time.Minute)
	parent, cancel := context.WithDeadline(context.Background(), parentDeadline)
	defer cancel()
	store := &weatherFailureContextStore{fakeMallWeatherTaskStore: newFakeMallWeatherTaskStore(data_dao.FetchAttemptDispositionAcquired)}
	processor := newTestMallWeatherProcessor(t, &fakeMallWeatherProvider{}, store)
	processor.config.FailureFinalizeTimeout = 5 * time.Minute
	startedAt := time.Now()
	store.finalize = func(ctx context.Context) error {
		deadline, ok := ctx.Deadline()
		if !ok || deadline.Before(startedAt.Add(processor.config.FailureFinalizeTimeout)) || !deadline.After(parentDeadline) {
			t.Errorf("failure deadline=%v, parent=%v: audit budget was shortened", deadline, parentDeadline)
		}
		if deadline.After(time.Now().Add(processor.config.FailureFinalizeTimeout)) {
			t.Error("failure deadline exceeds its configured bound")
		}
		return ctx.Err()
	}
	cause := errors.New("provider unavailable")
	if err := processor.finishFailure(parent, store.execution, weatherFailureContextInput(), cause, true); !errors.Is(err, cause) {
		t.Fatalf("failure error = %v, want original cause", err)
	}
	if store.failure.ErrorCode != "PROVIDER_REQUEST_FAILED" {
		t.Fatal("failure audit was not persisted")
	}
}

func TestMallWeatherFailureFinalizationStillTimesOut(t *testing.T) {
	store := &weatherFailureContextStore{fakeMallWeatherTaskStore: newFakeMallWeatherTaskStore(data_dao.FetchAttemptDispositionAcquired)}
	store.finalize = func(ctx context.Context) error {
		select {
		case <-ctx.Done():
			return ctx.Err()
		case <-time.After(time.Second):
			t.Error("failure audit has no effective timeout")
			return errors.New("test watchdog expired")
		}
	}
	processor := newTestMallWeatherProcessor(t, &fakeMallWeatherProvider{}, store)
	processor.config.FailureFinalizeTimeout = 10 * time.Millisecond
	err := processor.finishFailure(context.Background(), store.execution, weatherFailureContextInput(), errors.New("provider unavailable"), true)
	var processError *MallWeatherProcessError
	if !errors.As(err, &processError) || processError.Code != "FAILURE_AUDIT_FAILED" || !processError.Retryable || !errors.Is(err, context.DeadlineExceeded) {
		t.Fatalf("unbounded or incorrectly classified failure finalization: %v", err)
	}
	if store.failure.ErrorCode != "" {
		t.Fatal("timed out audit was reported as persisted")
	}
}

func TestMallWeatherFailureFinalizationPreservesBothCauses(t *testing.T) {
	auditErr := errors.New("failure transaction could not commit")
	store := newFakeMallWeatherTaskStore(data_dao.FetchAttemptDispositionAcquired)
	store.failErr = auditErr
	processor := newTestMallWeatherProcessor(t, &fakeMallWeatherProvider{}, store)
	providerErr := &caiyun.ProviderError{Class: providerhttp.ErrorClassProvider, HTTPStatus: 503, Retryable: true}
	err := processor.finishFailure(context.Background(), store.execution, weatherFailureContextInput(), providerErr, true)
	var processError *MallWeatherProcessError
	if !errors.As(err, &processError) || processError.Code != "FAILURE_AUDIT_FAILED" || !processError.Retryable {
		t.Fatalf("failure audit error = %v", err)
	}
	if !errors.Is(err, auditErr) || !errors.Is(err, providerErr) {
		t.Fatalf("error chain lost audit or provider failure: %v", err)
	}
}

func TestMallWeatherFailureFinalizationLogsOriginalStageSafely(t *testing.T) {
	store := newFakeMallWeatherTaskStore(data_dao.FetchAttemptDispositionAcquired)
	store.failErr = errors.New("database failure containing private SQL parameters")
	processor := newTestMallWeatherProcessor(t, &fakeMallWeatherProvider{}, store)
	failure := weatherFailureContextInput()
	failure.ErrorCode = "SNAPSHOT_RECORD_FAILED"
	err := processor.finishFailure(context.Background(), store.execution, failure, errors.New("private snapshot contents"), true)
	if err == nil || !strings.Contains(err.Error(), "code=FAILURE_AUDIT_FAILED original_failure_code=SNAPSHOT_RECORD_FAILED") {
		t.Fatalf("failure log lost the original stage: %v", err)
	}
	if strings.Contains(err.Error(), "private") {
		t.Fatalf("failure log exposed an unsafe cause: %v", err)
	}
}

type weatherFailureContextStore struct {
	*fakeMallWeatherTaskStore
	finalize func(context.Context) error
}

func (store *weatherFailureContextStore) Fail(ctx context.Context, execution *mallWeatherExecution, failure mallWeatherFailure) error {
	if err := store.finalize(ctx); err != nil {
		return err
	}
	return store.fakeMallWeatherTaskStore.Fail(ctx, execution, failure)
}

func weatherFailureContextInput() mallWeatherFailure {
	return mallWeatherFailure{
		AttemptStatus: "provider_failed", ErrorClass: "provider_unavailable", ErrorCode: "PROVIDER_REQUEST_FAILED",
		ErrorMessageSafe: "weather provider unavailable", FinishedAt: time.Date(2026, 11, 30, 6, 1, 32, 0, time.UTC),
	}
}
