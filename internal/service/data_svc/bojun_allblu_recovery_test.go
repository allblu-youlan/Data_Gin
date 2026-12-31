package data_svc

import (
	"context"
	"errors"
	"fmt"
	"slices"
	"sort"
	"testing"
	"time"

	"gin-biz-web-api/internal/dao/data_dao"
	"gin-biz-web-api/internal/reportoracle"
	"gin-biz-web-api/model"
	"gin-biz-web-api/pkg/orderpush"
)

type allbluPendingTestStore struct{ *fakeBojunOracleRetailStore }

type allbluTestPusher func(context.Context, *model.BojunRetailOrder, int, OrderPushSkipPolicy) bojunOrderPushResult

func (push allbluTestPusher) pushRoutedOrder(ctx context.Context, order *model.BojunRetailOrder, _ bojunOrderPushTarget, position int, policy OrderPushSkipPolicy) bojunOrderPushResult {
	return push(ctx, order, position, policy)
}

func (store *allbluPendingTestStore) FindPendingBojunOrders(_ context.Context, _, _ string, _, _ time.Time, afterID uint, _ uint64, limit int) ([]model.BojunRetailOrder, error) {
	var rows []model.BojunRetailOrder
	for _, order := range store.orders {
		if order.ID > afterID {
			rows = append(rows, *order)
		}
	}
	sort.Slice(rows, func(i, j int) bool { return rows[i].ID < rows[j].ID })
	if len(rows) > limit {
		rows = rows[:limit]
	}
	return rows, nil
}

type allbluRecoveryTestConnection struct{ *bojunRecoveryConnection }

func (connection *allbluRecoveryTestConnection) QueryBojunRetailByIDs(_ context.Context, ids []uint64) ([]reportoracle.BojunRetailRow, error) {
	var rows []reportoracle.BojunRetailRow
	for _, row := range connection.rows {
		if slices.Contains(ids, row.RetailID) {
			rows = append(rows, row)
		}
	}
	return rows, nil
}

func newAllbluRecoveryFixture(t *testing.T) (*BojunOracleOrderService, *allbluPendingTestStore, *allbluRecoveryTestConnection, *fakeBojunOracleStateStore) {
	t.Helper()
	connection := &allbluRecoveryTestConnection{&bojunRecoveryConnection{fakeBojunOracleConnection: &fakeBojunOracleConnection{maxID: 10}}}
	state := &fakeBojunOracleStateStore{state: model.BojunOracleSyncState{SourceCode: bojunOracleDatasourceCode, LastRetailID: 10, Initialized: true}, leaseAcquired: true}
	service := newTestBojunOracleOrderService(connection, state)
	store := &allbluPendingTestStore{&fakeBojunOracleRetailStore{orders: map[string]*model.BojunRetailOrder{}}}
	service.retailOrderDAO = store
	service.now = func() time.Time { return time.Date(2026, 12, 17, 1, 0, 0, 0, time.UTC) }
	service.batchSize = 2
	return service, store, connection, state
}

func addAllbluRecoveryRow(t *testing.T, store *allbluPendingTestStore, connection *allbluRecoveryTestConnection, id uint64, edit func(*reportoracle.BojunRetailRow, *model.BojunRetailOrder)) {
	t.Helper()
	row := reportoracle.BojunRetailRow{RetailID: id, StoreCode: "ABCN002A002", DocNo: fmt.Sprintf("ALLBLU-%d", id), RetailSaleType: "CMR", StatusTime: time.Date(2026, 12, 17, 0, 30, 0, 0, time.FixedZone("CST", 8*60*60)), IsToShop: "Y", PaidAmount: 100, PushAmount: 90}
	order, err := buildBojunRetailOrderFromOracle(row)
	if err != nil {
		t.Fatal(err)
	}
	order.ID = uint(id)
	if edit != nil {
		edit(&row, order)
	}
	connection.rows = append(connection.rows, row)
	store.orders[order.DocNo] = order
}

func TestBojunAllbluRecoveryBeforeWatermarkKeepsOriginalEligibilityAndPolicy(t *testing.T) {
	service, store, connection, _ := newAllbluRecoveryFixture(t)
	addAllbluRecoveryRow(t, store, connection, 1, nil)
	addAllbluRecoveryRow(t, store, connection, 2, func(_ *reportoracle.BojunRetailRow, order *model.BojunRetailOrder) { order.Synced = 2 })
	addAllbluRecoveryRow(t, store, connection, 3, func(row *reportoracle.BojunRetailRow, _ *model.BojunRetailOrder) { row.IsToShop = "N" })
	addAllbluRecoveryRow(t, store, connection, 4, func(row *reportoracle.BojunRetailRow, _ *model.BojunRetailOrder) { row.PushStatus = 1 })
	addAllbluRecoveryRow(t, store, connection, 5, func(_ *reportoracle.BojunRetailRow, order *model.BojunRetailOrder) { order.Synced = 1 })
	addAllbluRecoveryRow(t, store, connection, 6, func(row *reportoracle.BojunRetailRow, order *model.BojunRetailOrder) {
		row.StoreCode, order.StoreCode = "ABCN001A004", "ABCN001A004"
	})
	addAllbluRecoveryRow(t, store, connection, 7, func(_ *reportoracle.BojunRetailRow, order *model.BojunRetailOrder) { order.IsToShop = "N" })
	addAllbluRecoveryRow(t, store, connection, 8, func(row *reportoracle.BojunRetailRow, order *model.BojunRetailOrder) {
		row.StatusTime = row.StatusTime.AddDate(0, 0, -1)
		order.CompletedAt = &row.StatusTime
	})
	addAllbluRecoveryRow(t, store, connection, 9, func(_ *reportoracle.BojunRetailRow, order *model.BojunRetailOrder) { order.Synced = 3 })
	addAllbluRecoveryRow(t, store, connection, 10, nil)
	// Oracle's master status/active filters can remove a formerly eligible row.
	connection.rows = connection.rows[:len(connection.rows)-1]
	service.skipPolicy = bojunPageTestSkipConfig{config: OrderPushSkipConfig{Targets: []orderpush.TargetSkipPolicy{{TargetCode: "hangzhou_kerry_allblu", Cycle: 2, Skip: 1}}}}
	var sent, skipped []string
	service.pushService = allbluTestPusher(func(ctx context.Context, order *model.BojunRetailOrder, position int, policy OrderPushSkipPolicy) bojunOrderPushResult {
		if policy.ShouldSkip(position) {
			skipped = append(skipped, order.DocNo)
		} else {
			sent = append(sent, order.DocNo)
		}
		_ = store.UpdateSyncStatus(ctx, order.ID, 1)
		return bojunOrderPushResult{Success: true, Skipped: policy.ShouldSkip(position), SyncStatusSaved: true}
	})
	if _, err := service.SyncIncremental(t.Context()); err != nil {
		t.Fatal(err)
	}
	if !slices.Equal(sent, []string{"ALLBLU-1"}) || !slices.Equal(skipped, []string{"ALLBLU-2"}) {
		t.Fatalf("sent=%v skipped=%v; want eligible old pending orders with the configured skip policy", sent, skipped)
	}
	if _, err := service.SyncIncremental(t.Context()); err != nil {
		t.Fatal(err)
	}
	if len(sent) != 1 || len(skipped) != 1 {
		t.Fatal("successful or policy-skipped recovery was sent again")
	}
}

func TestBojunAllbluRecoveryFailureDoesNotFreezeRegularIncrement(t *testing.T) {
	service, store, connection, state := newAllbluRecoveryFixture(t)
	addAllbluRecoveryRow(t, store, connection, 1, nil)
	connection.rows = append(connection.rows, reportoracle.BojunRetailRow{RetailID: 11, StoreCode: "ABCN001A004", DocNo: "NEW-SHANGHAI", StatusTime: service.now(), IsToShop: "Y"})
	connection.maxID = 11
	var attempts []string
	service.pushService = allbluTestPusher(func(ctx context.Context, order *model.BojunRetailOrder, position int, _ OrderPushSkipPolicy) bojunOrderPushResult {
		attempts = append(attempts, order.DocNo)
		if order.DocNo == "ALLBLU-1" {
			return bojunOrderPushResult{Error: errors.New("mall rejected recovery")}
		}
		if position != 1 {
			t.Error("old recovery changed the normal increment's skip-policy position")
		}
		_ = store.UpdateSyncStatus(ctx, order.ID, 1)
		return bojunOrderPushResult{Success: true, SyncStatusSaved: true}
	})
	result, err := service.SyncIncremental(t.Context())
	if err == nil || !slices.Equal(attempts, []string{"ALLBLU-1", "NEW-SHANGHAI"}) || result.WatermarkAfter != 11 || state.advancedTo != 11 {
		t.Fatalf("attempts=%v result=%+v error=%v; want reported recovery failure and committed new-order watermark", attempts, result, err)
	}
	if !slices.Equal(connection.writeBackIDs, []uint64{1, 11}) || !slices.Equal(connection.writeBackOK, []bool{false, true}) {
		t.Fatalf("write-back ids=%v success=%v; want the original failure/success write-back flow", connection.writeBackIDs, connection.writeBackOK)
	}
}

func TestBojunAllbluRecoveryStopsBeforeSendingWhenLeaseRenewalFails(t *testing.T) {
	service, store, connection, state := newAllbluRecoveryFixture(t)
	addAllbluRecoveryRow(t, store, connection, 1, nil)
	state.renewErr = data_dao.ErrBojunOracleSyncLeaseLost
	startedAt := service.now()
	clockCalls := 0
	service.now = func() time.Time {
		clockCalls++
		if clockCalls == 1 {
			return startedAt
		}
		return startedAt.Add(service.leaseTTL / 3)
	}
	service.pushService = allbluTestPusher(func(context.Context, *model.BojunRetailOrder, int, OrderPushSkipPolicy) bojunOrderPushResult {
		t.Fatal("recovery sent an order after losing the shared lease")
		return bojunOrderPushResult{}
	})
	result, err := service.SyncIncremental(t.Context())
	if !errors.Is(err, data_dao.ErrBojunOracleSyncLeaseLost) || result.WatermarkAfter != 10 || len(connection.afterIDs) != 0 || state.releaseCalls != 1 {
		t.Fatalf("result=%+v error=%v incremental queries=%v releases=%d", result, err, connection.afterIDs, state.releaseCalls)
	}
}
