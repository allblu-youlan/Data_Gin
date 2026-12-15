package data_svc

import (
	"context"
	"encoding/json"
	"errors"
	"io"
	"net"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"gin-biz-web-api/pkg/config"
	projectredis "gin-biz-web-api/pkg/redis"

	"github.com/go-redis/redis/v8"
	"github.com/google/uuid"
)

func TestBoardSnapshotUnavailableIncludesOperationDiagnostics(t *testing.T) {
	id := uuid.NewString()
	_, _, err := loadBoardCalculation(t.Context(), nil, 41, 7, id)
	if err == nil {
		t.Fatal("missing Redis must not look like a successful load")
	}
	for _, field := range []string{"operation=get", "board_id=7", "calculation_id=" + id, "elapsed=", "parent_context=", "remaining="} {
		if !strings.Contains(err.Error(), field) {
			t.Errorf("missing %s in diagnostics: %v", field, err)
		}
	}
}

type boardSnapshotRedisStub struct {
	set func(context.Context, string, interface{}, time.Duration) *redis.StatusCmd
	get func(context.Context, string) *redis.StringCmd
}

func (client boardSnapshotRedisStub) Set(ctx context.Context, key string, value interface{}, ttl time.Duration) *redis.StatusCmd {
	return client.set(ctx, key, value, ttl)
}

func (client boardSnapshotRedisStub) Get(ctx context.Context, key string) *redis.StringCmd {
	return client.get(ctx, key)
}

func initBoardSnapshotTestConfig(t *testing.T) {
	t.Helper()
	if config.Instance() != nil {
		return
	}
	directory := t.TempDir()
	if err := os.WriteFile(filepath.Join(directory, "config.yaml"), []byte("cfg:\n  app:\n    name: board-snapshot-unit-test\n"), 0600); err != nil {
		t.Fatal(err)
	}
	config.NewConfig("", directory+string(os.PathSeparator))
}

func TestBoardSnapshotLoadDistinguishesCacheMissFromFailure(t *testing.T) {
	initBoardSnapshotTestConfig(t)
	timeout := errors.New("write tcp: i/o timeout")
	for _, test := range []struct {
		name  string
		cause error
		want  error
	}{
		{"missing", redis.Nil, ErrBoardSnapshotExpired},
		{"transport", timeout, ErrBoardSnapshotUnavailable},
		{"cancelled", context.Canceled, ErrBoardSnapshotUnavailable},
		{"deadline", context.DeadlineExceeded, ErrBoardSnapshotUnavailable},
	} {
		t.Run(test.name, func(t *testing.T) {
			client := boardSnapshotRedisStub{get: func(context.Context, string) *redis.StringCmd {
				return redis.NewStringResult("", test.cause)
			}}
			_, _, err := loadBoardCalculation(t.Context(), client, 41, 7, uuid.NewString())
			if !errors.Is(err, test.want) {
				t.Fatalf("load error = %v, want %v", err, test.want)
			}
			if test.want == ErrBoardSnapshotUnavailable && !errors.Is(err, test.cause) {
				t.Fatalf("lost underlying cause: %v", err)
			}
		})
	}
}

func TestBoardSnapshotStoreFailureRetainsCauseWithoutPayload(t *testing.T) {
	initBoardSnapshotTestConfig(t)
	cause := errors.New("write tcp: i/o timeout")
	client := boardSnapshotRedisStub{set: func(context.Context, string, interface{}, time.Duration) *redis.StatusCmd {
		return redis.NewStatusResult("", cause)
	}}
	calculation := BoardCalculation{CalculationID: uuid.NewString(), Cells: []BoardCellResult{{Display: "confidential-report-value"}}}
	err := storeBoardCalculation(t.Context(), client, 41, 7, "private-access-stamp", calculation)
	if !errors.Is(err, ErrBoardSnapshotUnavailable) || !errors.Is(err, cause) {
		t.Fatalf("store error does not classify and retain cause: %v", err)
	}
	if strings.Contains(err.Error(), "confidential-report-value") || strings.Contains(err.Error(), "private-access-stamp") {
		t.Fatalf("snapshot diagnostics disclose payload: %v", err)
	}
	for _, field := range []string{"operation=set", "payload_bytes=", "operation_context="} {
		if !strings.Contains(err.Error(), field) {
			t.Errorf("missing diagnostic %s: %v", field, err)
		}
	}
}

func TestBoardSnapshotIOHasIndependentBudgetAndKeepsParentDeadline(t *testing.T) {
	initBoardSnapshotTestConfig(t)
	for _, parentBudget := range []time.Duration{time.Minute, time.Second} {
		t.Run(parentBudget.String(), func(t *testing.T) {
			ctx, cancel := context.WithTimeout(t.Context(), parentBudget)
			defer cancel()
			parentDeadline, _ := ctx.Deadline()
			calls := 0
			check := func(operationCtx context.Context) {
				calls++
				deadline, ok := operationCtx.Deadline()
				expected := min(time.Until(parentDeadline), 10*time.Second)
				remaining := time.Until(deadline)
				if !ok || remaining > expected+20*time.Millisecond || remaining < expected-100*time.Millisecond || deadline.After(parentDeadline) {
					t.Errorf("Redis operation deadline is not bounded: %v", deadline)
				}
			}
			client := boardSnapshotRedisStub{
				set: func(ctx context.Context, _ string, _ interface{}, _ time.Duration) *redis.StatusCmd {
					check(ctx)
					return redis.NewStatusResult("OK", nil)
				},
				get: func(ctx context.Context, _ string) *redis.StringCmd {
					check(ctx)
					return redis.NewStringResult("", redis.Nil)
				},
			}
			id := uuid.NewString()
			if err := storeBoardCalculation(ctx, client, 41, 7, "stamp", BoardCalculation{CalculationID: id}); err != nil {
				t.Fatal(err)
			}
			if _, _, err := loadBoardCalculation(ctx, client, 41, 7, id); !errors.Is(err, ErrBoardSnapshotExpired) {
				t.Fatal(err)
			}
			if calls != 2 || ctx.Err() != nil {
				t.Fatalf("operation added retries or cancelled caller: calls=%d parent=%v", calls, ctx.Err())
			}
		})
	}
}

func TestBoardSnapshotCancelledRequestDoesNotStartRedisIO(t *testing.T) {
	ctx, cancel := context.WithCancel(t.Context())
	cancel()
	client := boardSnapshotRedisStub{
		set: func(context.Context, string, interface{}, time.Duration) *redis.StatusCmd {
			t.Error("cancelled request must not start snapshot write")
			return redis.NewStatusResult("OK", nil)
		},
		get: func(context.Context, string) *redis.StringCmd {
			t.Error("cancelled request must not start snapshot read")
			return redis.NewStringResult("", redis.Nil)
		},
	}
	id := uuid.NewString()
	storeErr := storeBoardCalculation(ctx, client, 41, 7, "stamp", BoardCalculation{CalculationID: id})
	_, _, loadErr := loadBoardCalculation(ctx, client, 41, 7, id)
	for _, err := range []error{storeErr, loadErr} {
		if !errors.Is(err, context.Canceled) || !errors.Is(err, ErrBoardSnapshotUnavailable) {
			t.Errorf("cancelled request loses classified cause: %v", err)
		}
	}
}

func TestBoardSnapshotSlowRedisReadStopsAtParentDeadline(t *testing.T) {
	initBoardSnapshotTestConfig(t)
	clientConn, serverConn := net.Pipe()
	serverDone := make(chan struct{})
	go func() {
		defer close(serverDone)
		// Accept the command but never respond, like a stalled Redis connection.
		_, _ = io.Copy(io.Discard, serverConn)
	}()
	client := redis.NewClient(&redis.Options{
		Dialer:     func(context.Context, string, string) (net.Conn, error) { return clientConn, nil },
		MaxRetries: -1,
	})
	t.Cleanup(func() {
		_ = client.Close()
		_ = serverConn.Close()
		<-serverDone
	})
	ctx, cancel := context.WithTimeout(t.Context(), 50*time.Millisecond)
	defer cancel()
	started := time.Now()
	_, _, err := loadBoardCalculation(ctx, client, 41, 7, uuid.NewString())
	if !errors.Is(err, ErrBoardSnapshotUnavailable) || errors.Is(err, ErrBoardSnapshotExpired) {
		t.Fatalf("stalled Redis was not classified as unavailable: %v", err)
	}
	// The context timer and socket deadline can race, so either original cause
	// is valid. Neither may be replaced with a cache-miss error.
	if !errors.Is(err, context.DeadlineExceeded) {
		var timeout net.Error
		if !errors.As(err, &timeout) || !timeout.Timeout() {
			t.Fatalf("stalled Redis lost its timeout cause: %v", err)
		}
	}
	if elapsed := time.Since(started); elapsed > time.Second {
		t.Fatalf("short request waited for Redis's 3s default: %v", elapsed)
	}
}

func TestBoardSnapshotStoreKeepsSerializationErrorsSeparate(t *testing.T) {
	client := boardSnapshotRedisStub{set: func(context.Context, string, interface{}, time.Duration) *redis.StatusCmd {
		t.Error("invalid snapshot must not reach Redis")
		return redis.NewStatusResult("OK", nil)
	}}
	err := storeBoardCalculation(t.Context(), client, 41, 7, "stamp", BoardCalculation{AsOf: time.Date(10000, 1, 1, 0, 0, 0, 0, time.UTC)})
	if err == nil || errors.Is(err, ErrBoardSnapshotUnavailable) {
		t.Fatalf("serialization error must not become cache fallback: %v", err)
	}
}

func TestBoardSnapshotRoundTripKeepsTTLAndIdentityGuards(t *testing.T) {
	initBoardSnapshotTestConfig(t)
	var raw []byte
	var storedKey string
	client := boardSnapshotRedisStub{
		set: func(_ context.Context, key string, value interface{}, ttl time.Duration) *redis.StatusCmd {
			storedKey = key
			raw = value.([]byte)
			if ttl != 30*time.Minute {
				t.Errorf("snapshot TTL = %v", ttl)
			}
			return redis.NewStatusResult("OK", nil)
		},
		get: func(_ context.Context, key string) *redis.StringCmd {
			if key != storedKey {
				return redis.NewStringResult("", redis.Nil)
			}
			return redis.NewStringResult(string(raw), nil)
		},
	}
	id := uuid.NewString()
	calculation := BoardCalculation{CalculationID: id, Revision: 3, AsOf: time.Now(), Cells: []BoardCellResult{{Address: "A1", Display: "123.00"}}, Export: BoardExport{Sections: []BoardExportSheet{{Title: "GMV", Rows: [][]string{{"123.00"}}}}}}
	if err := storeBoardCalculation(t.Context(), client, 41, 7, "policy-v1", calculation); err != nil {
		t.Fatal(err)
	}
	got, stamp, err := loadBoardCalculation(t.Context(), client, 41, 7, id)
	if err != nil || stamp != "policy-v1" || got.Revision != 3 || len(got.Cells) != 1 || got.Cells[0].Display != "123.00" || got.Export.Sections[0].Rows[0][0] != "123.00" {
		t.Fatalf("snapshot round trip: %+v, stamp=%s, err=%v", got, stamp, err)
	}
	var stored storedBoardCalculation
	if err := json.Unmarshal(raw, &stored); err != nil {
		t.Fatal(err)
	}
	for _, mutate := range []func(*storedBoardCalculation){
		func(s *storedBoardCalculation) { s.Owner++ },
		func(s *storedBoardCalculation) { s.BoardID++ },
		func(s *storedBoardCalculation) { s.CalculationID = uuid.NewString() },
		func(s *storedBoardCalculation) { s.AsOf = time.Now().Add(-31 * time.Minute) },
	} {
		invalid := stored
		mutate(&invalid)
		raw, err = json.Marshal(invalid)
		if err != nil {
			t.Fatal(err)
		}
		if _, _, err = loadBoardCalculation(t.Context(), client, 41, 7, id); !errors.Is(err, ErrBoardSnapshotExpired) {
			t.Errorf("invalid snapshot accepted: %v", err)
		}
	}
}

func TestBoardSnapshotRedisReadsSlowReplyOnExistingPool(t *testing.T) {
	clientConn, serverConn := net.Pipe()
	dials := 0
	base := redis.NewClient(&redis.Options{Dialer: func(context.Context, string, string) (net.Conn, error) {
		dials++
		if dials > 1 {
			return nil, errors.New("snapshot opened a second connection")
		}
		return clientConn, nil
	}, MaxRetries: -1})
	done := make(chan struct{})
	go func() {
		defer close(done)
		// The usual client first returns a live connection to the shared pool.
		if _, e := io.CopyN(io.Discard, serverConn, int64(len("*1\r\n$4\r\nping\r\n"))); e != nil {
			return
		}
		if _, e := io.WriteString(serverConn, "+PONG\r\n"); e != nil {
			return
		}
		if _, e := io.CopyN(io.Discard, serverConn, int64(len("*2\r\n$3\r\nget\r\n$3\r\nkey\r\n"))); e != nil {
			return
		}
		// The reply arrives after the default three-second socket timeout.
		select {
		case <-time.After(3200 * time.Millisecond):
		case <-t.Context().Done():
			return
		}
		_, _ = io.WriteString(serverConn, "$5\r\nvalue\r\n")
	}()
	t.Cleanup(func() { _ = serverConn.Close(); _ = base.Close(); <-done })
	if err := base.Ping(t.Context()).Err(); err != nil {
		t.Fatal(err)
	}
	snapshot := boardSnapshotClient(&projectredis.RdsClient{Client: base})
	if got, err := snapshot.Get(t.Context(), "key").Result(); err != nil || got != "value" {
		t.Fatalf("slow snapshot read=%q, error=%v", got, err)
	}
	opts := snapshot.(*redis.Client).Options()
	if dials != 1 || opts.ReadTimeout != 10*time.Second || opts.WriteTimeout != 10*time.Second || base.Options().ReadTimeout != 3*time.Second || base.Options().WriteTimeout != 3*time.Second {
		t.Fatalf("dials=%d, snapshot read/write=%v/%v regular read/write=%v/%v", dials, opts.ReadTimeout, opts.WriteTimeout, base.Options().ReadTimeout, base.Options().WriteTimeout)
	}
}
