package data_svc

import (
	"context"
	"encoding/json"
	"errors"
	"sync/atomic"
	"testing"
	"time"

	"gin-biz-web-api/internal/reportoracle"
)

type officeTableOptionsTestConnection struct {
	officeOracleMetadataConnection
	list   func(context.Context, reportoracle.ResultTableCatalogQuery) ([]reportoracle.ResultTableSummary, error)
	closed *atomic.Int32
}

func (connection *officeTableOptionsTestConnection) ListResultTables(ctx context.Context, query reportoracle.ResultTableCatalogQuery) ([]reportoracle.ResultTableSummary, error) {
	return connection.list(ctx, query)
}

func (connection *officeTableOptionsTestConnection) Close() error {
	connection.closed.Add(1)
	return nil
}

func newOfficeTableOptionsTestService(t *testing.T, list func(context.Context, reportoracle.ResultTableCatalogQuery) ([]reportoracle.ResultTableSummary, error)) (*OfficeOracleMetadataService, *atomic.Int32, *atomic.Int32) {
	t.Helper()
	service := NewOfficeOracleMetadataService()
	service.configuration = func() (reportoracle.Config, time.Duration, error) {
		return reportoracle.Config{Host: "oracle.test", Port: 1521, ServiceName: "DEMO", Username: "reader", Password: "test-only", ConnectTimeout: time.Second}, time.Second, nil
	}
	opens, closes := new(atomic.Int32), new(atomic.Int32)
	service.open = func(context.Context, reportoracle.Config) (officeOracleMetadataConnection, error) {
		opens.Add(1)
		return &officeTableOptionsTestConnection{list: list, closed: closes}, nil
	}
	return service, opens, closes
}

func TestOfficeTableOptionsCacheNormalizesFiltersAndCopiesResults(t *testing.T) {
	service, opens, closes := newOfficeTableOptionsTestService(t, func(ctx context.Context, query reportoracle.ResultTableCatalogQuery) ([]reportoracle.ResultTableSummary, error) {
		if !query.SkipColumnCount || query.Owner != "DEMO" || query.Search != "SALES" || query.Limit != 100 {
			t.Fatalf("unexpected table picker query: %+v", query)
		}
		if _, ok := ctx.Deadline(); !ok {
			t.Fatal("metadata query lost its deadline")
		}
		return []reportoracle.ResultTableSummary{{ResultTableRef: reportoracle.ResultTableRef{Owner: "DEMO", Name: "SALES"}, ColumnCount: 0}}, nil
	})
	first, err := service.ListResultTableOptions(t.Context(), " demo ", " sales ", 100)
	if err != nil || len(first) != 1 {
		t.Fatalf("first result = %+v, error = %v", first, err)
	}
	encoded, err := json.Marshal(first)
	if err != nil || string(encoded) != `[{"owner":"DEMO","name":"SALES"}]` {
		t.Fatalf("unknown column count must be omitted: %s, %v", encoded, err)
	}
	first[0].Name = "MUTATED"
	second, err := service.ListResultTableOptions(t.Context(), "DEMO", "SALES", 100)
	if err != nil || len(second) != 1 || second[0].Name != "SALES" || opens.Load() != 1 || closes.Load() != 1 {
		t.Fatalf("cache miss or mutable result: %+v, %v; opens=%d closes=%d", second, err, opens.Load(), closes.Load())
	}
}

func TestOfficeTableOptionsCacheSeparatesConnectionAndQuery(t *testing.T) {
	service, opens, _ := newOfficeTableOptionsTestService(t, func(context.Context, reportoracle.ResultTableCatalogQuery) ([]reportoracle.ResultTableSummary, error) {
		return []reportoracle.ResultTableSummary{}, nil
	})
	config, timeout, _ := service.configuration()
	service.configuration = func() (reportoracle.Config, time.Duration, error) { return config, timeout, nil }
	read := func(owner, search string, limit int, want int32) {
		t.Helper()
		items, err := service.ListResultTableOptions(t.Context(), owner, search, limit)
		if err != nil || items == nil || opens.Load() != want {
			t.Fatalf("items = %+v, error = %v, opens = %d, want %d", items, err, opens.Load(), want)
		}
	}
	read("DEMO", "SALES", 10, 1)
	read("DEMO", "SALES", 10, 1)
	for index, change := range []func(){
		func() { config.Username = "other_reader" },
		func() { config.Password = "rotated-test-only" },
		func() { config.ServiceName = "OTHER" },
		func() { config.Host = "other.test" },
	} {
		change()
		read("DEMO", "SALES", 10, int32(index+2))
	}
	read("OTHER", "SALES", 10, 6)
	read("OTHER", "ORDER", 10, 7)
	read("OTHER", "ORDER", 20, 8)
}

func TestOfficeTableOptionsDoesNotCacheFailuresOrIgnoreCancellation(t *testing.T) {
	var calls atomic.Int32
	service, opens, closes := newOfficeTableOptionsTestService(t, func(context.Context, reportoracle.ResultTableCatalogQuery) ([]reportoracle.ResultTableSummary, error) {
		if calls.Add(1) == 1 {
			return nil, context.DeadlineExceeded
		}
		return []reportoracle.ResultTableSummary{}, nil
	})
	if _, err := service.ListResultTableOptions(t.Context(), "", "", 100); !errors.Is(err, context.DeadlineExceeded) {
		t.Fatalf("deadline cause lost: %v", err)
	}
	if _, err := service.ListResultTableOptions(t.Context(), "", "", 100); err != nil || opens.Load() != 2 || closes.Load() != 2 {
		t.Fatalf("failure was cached: %v, opens=%d closes=%d", err, opens.Load(), closes.Load())
	}
	ctx, cancel := context.WithCancel(t.Context())
	cancel()
	if _, err := service.ListResultTableOptions(ctx, "", "", 100); !errors.Is(err, context.Canceled) || opens.Load() != 2 {
		t.Fatalf("canceled request reused cache or opened Oracle: %v, opens=%d", err, opens.Load())
	}
}

func TestOfficeTableOptionsSharesConcurrentLoads(t *testing.T) {
	started, release := make(chan struct{}), make(chan struct{})
	var calls atomic.Int32
	service, opens, _ := newOfficeTableOptionsTestService(t, func(ctx context.Context, _ reportoracle.ResultTableCatalogQuery) ([]reportoracle.ResultTableSummary, error) {
		if calls.Add(1) == 1 {
			close(started)
		}
		select {
		case <-release:
			return []reportoracle.ResultTableSummary{}, nil
		case <-ctx.Done():
			return nil, ctx.Err()
		}
	})
	results := make(chan error, 8)
	for range 8 {
		go func() {
			_, err := service.ListResultTableOptions(t.Context(), "DEMO", "SALES", 100)
			results <- err
		}()
	}
	<-started
	close(release)
	for range 8 {
		if err := <-results; err != nil {
			t.Fatal(err)
		}
	}
	if opens.Load() != 1 {
		t.Fatalf("concurrent identical search opened %d connections", opens.Load())
	}
}
