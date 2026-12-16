package qimaisync

import (
	"context"
	"errors"
	"reflect"
	"testing"
	"time"

	"gin-biz-web-api/internal/weather"
)

type serviceSource struct {
	fail   string
	events *[]string
}

func (s serviceSource) Read(ctx context.Context, table Table, _ int, consume func([][]any) error) (int64, error) {
	*s.events = append(*s.events, "read:"+table.Target)
	if table.Target == s.fail {
		return 0, errors.New("source interrupted")
	}
	if err := consume([][]any{{"fixture"}}); err != nil {
		return 0, err
	}
	return 1, ctx.Err()
}

type serviceStore struct {
	events    *[]string
	published bool
	failed    bool
	counts    map[string]int64
}

func (s *serviceStore) Initialize(context.Context) error {
	*s.events = append(*s.events, "initialize")
	return nil
}
func (s *serviceStore) StartRun(context.Context, string) error {
	*s.events = append(*s.events, "start")
	return nil
}
func (s *serviceStore) WriteBatch(_ context.Context, _ string, t Table, _ [][]any) error {
	*s.events = append(*s.events, "stage:"+t.Target)
	return nil
}
func (s *serviceStore) Publish(ctx context.Context, _ string, counts map[string]int64) error {
	if err := ctx.Err(); err != nil {
		return err
	}
	s.published = true
	s.counts = counts
	*s.events = append(*s.events, "publish")
	return nil
}
func (s *serviceStore) FailRun(ctx context.Context, _ string, _ error) error {
	if ctx.Err() != nil {
		return ctx.Err()
	}
	s.failed = true
	return nil
}
func (s *serviceStore) Cleanup(context.Context) error {
	*s.events = append(*s.events, "cleanup")
	return nil
}

type serviceLocker struct {
	acquired bool
	err      error
	lock     *serviceLock
}

func (l serviceLocker) Acquire(context.Context, string) (weather.TaskLock, bool, error) {
	return l.lock, l.acquired, l.err
}

type serviceLock struct {
	released bool
	renewErr error
}

func (l *serviceLock) Release(context.Context) error { l.released = true; return nil }
func (l *serviceLock) Renew(context.Context) error   { return l.renewErr }

func TestServiceStagesBothTablesBeforePublishing(t *testing.T) {
	events := []string{}
	store := &serviceStore{events: &events}
	lock := &serviceLock{}
	svc := NewService(serviceSource{events: &events}, store, serviceLocker{acquired: true, lock: lock}, "qimai:test", 1000)
	if err := svc.Run(t.Context()); err != nil {
		t.Fatal(err)
	}
	want := []string{"initialize", "cleanup", "start", "read:QIMAI_01_SALES_ORDER", "stage:QIMAI_01_SALES_ORDER", "read:QIMAI_05_REFUND_ORDER", "stage:QIMAI_05_REFUND_ORDER", "publish", "cleanup"}
	if !reflect.DeepEqual(events, want) || !store.published || !lock.released || store.counts["QIMAI_05_REFUND_ORDER"] != 1 {
		t.Fatalf("events=%v published=%t released=%t counts=%v", events, store.published, lock.released, store.counts)
	}
}

func TestServiceSourceFailureLeavesPublishedDataUntouched(t *testing.T) {
	events := []string{}
	store := &serviceStore{events: &events}
	lock := &serviceLock{}
	svc := NewService(serviceSource{events: &events, fail: "QIMAI_05_REFUND_ORDER"}, store, serviceLocker{acquired: true, lock: lock}, "qimai:test", 1000)
	if err := svc.Run(t.Context()); err == nil {
		t.Fatal("missing source failure")
	}
	if store.published || !store.failed || !lock.released {
		t.Fatalf("published=%t failed=%t released=%t", store.published, store.failed, lock.released)
	}
}

func TestServiceContendingInstanceDoesNotTouchDatabases(t *testing.T) {
	events := []string{}
	store := &serviceStore{events: &events}
	svc := NewService(serviceSource{events: &events}, store, serviceLocker{}, "qimai:test", 1000)
	if err := svc.Run(t.Context()); err != nil {
		t.Fatal(err)
	}
	if len(events) != 0 {
		t.Fatalf("contending task accessed data: %v", events)
	}
}

func TestServiceLostLeaseCannotPublish(t *testing.T) {
	events := []string{}
	store := &serviceStore{events: &events}
	lock := &serviceLock{renewErr: weather.ErrTaskLockLeaseLost}
	svc := NewService(serviceSource{events: &events}, store, serviceLocker{acquired: true, lock: lock}, "qimai:test", 1000)
	svc.renewEvery = time.Hour // Final ownership check must protect even a short run.
	if err := svc.Run(t.Context()); !errors.Is(err, weather.ErrTaskLockLeaseLost) {
		t.Fatalf("error=%v", err)
	}
	if store.published || !store.failed || !lock.released {
		t.Fatalf("lost lease published=%t failed=%t released=%t", store.published, store.failed, lock.released)
	}
}
