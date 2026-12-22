package data_svc

import (
	"bytes"
	"compress/gzip"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"maps"
	"slices"
	"time"

	"gin-biz-web-api/internal/reportdataset"
	"gin-biz-web-api/internal/tableboard"
	"gin-biz-web-api/model"
	"gin-biz-web-api/pkg/compressutil"
	"gin-biz-web-api/pkg/database"
	projectredis "gin-biz-web-api/pkg/redis"

	"github.com/go-redis/redis/v8"
	"github.com/google/uuid"
	"gorm.io/gorm"
)

const BoardSnapshotTTL = 30 * time.Minute
const boardSnapshotIOTimeout = 10 * time.Second
const boardSnapshotCompressThreshold = 256 << 10
const maxDecodedSnapshotBytes = 128 << 20

var ErrBoardSnapshotExpired = errors.New("计算快照已过期，请刷新看板")
var ErrBoardSnapshotUnavailable = errors.New("计算快照缓存暂不可用")

type BoardCalculation struct {
	Revision          uint64            `json:"revision"`
	CalculationID     string            `json:"calculationId"`
	AsOf              time.Time         `json:"asOf"`
	Cells             []BoardCellResult `json:"cells"`
	Export            BoardExport       `json:"-"`
	ExportUnavailable bool              `json:"exportUnavailable,omitempty"`
}

type boardSnapshotRedisClient interface {
	Set(context.Context, string, interface{}, time.Duration) *redis.StatusCmd
	Get(context.Context, string) *redis.StringCmd
}

type storedBoardCalculation struct {
	BoardCalculation
	Export      BoardExport `json:"export"`
	AccessStamp string      `json:"accessStamp"`
	Owner       uint        `json:"owner"`
	BoardID     uint        `json:"boardId"`
}

// Capture the effective source policy from the configuration database. This
// includes revoked and disabled catalog entries and each user's data scope.
// Export rechecks this stamp without reading business rows again.
func BoardAccessStamp(ctx context.Context, db *gorm.DB, layout tableboard.Layout) (string, error) {
	ids := map[uint]bool{}
	owners, names := map[string]bool{}, map[string]bool{}
	managedIDs := map[uint]bool{}
	add := func(ds uint, owner, name string, table uint) {
		ids[ds] = true
		owners[owner] = true
		names[name] = true
		if table != 0 {
			managedIDs[table] = true
		}
	}
	for _, s := range layout.Sources {
		add(s.DatasourceID, s.Owner, s.TableName, 0)
	}
	for _, m := range layout.Metrics {
		add(m.DatasourceID, m.Owner, m.TableName, m.BojunTableID)
	}
	for _, section := range layout.Sections {
		for _, row := range section.Cells {
			for _, cell := range row {
				// Unmodified cells already use a source collected from the shared metrics.
				if cell.Kind != "formula" || len(cell.Overrides) == 0 {
					continue
				}
				for _, m := range layout.Metrics {
					if m.ID != cell.MetricID {
						continue
					}
					effective, err := m.Effective(cell.Overrides)
					if err != nil {
						return "", err
					}
					add(effective.DatasourceID, effective.Owner, effective.TableName, effective.BojunTableID)
				}
			}
		}
	}
	dsIDs := slices.Sorted(maps.Keys(ids))
	if len(dsIDs) == 0 {
		return reportdataset.Hash(layout), nil
	}
	var sources []model.ReportDatasource
	if err := db.WithContext(ctx).Where("id IN ?", dsIDs).Order("id").Find(&sources).Error; err != nil {
		return "", err
	}
	ownerNames, tableNames := slices.Sorted(maps.Keys(owners)), slices.Sorted(maps.Keys(names))
	var tables []model.ReportBojunTable
	if err := db.WithContext(ctx).Where("datasource_id IN ?", dsIDs).
		Where("(resolved_owner IN ? AND (resolved_table IN ? OR logical_name IN ?)) OR id IN ?", ownerNames, tableNames, tableNames, slices.Sorted(maps.Keys(managedIDs))).
		Order("id").Find(&tables).Error; err != nil {
		return "", err
	}
	tableIDs := make([]uint, 0, len(tables))
	for _, t := range tables {
		tableIDs = append(tableIDs, t.ID)
	}
	var configs []model.ReportBojunTableConfig
	if len(tableIDs) > 0 {
		if err := db.WithContext(ctx).Where("table_id IN ?", tableIDs).Order("id").Find(&configs).Error; err != nil {
			return "", err
		}
	}
	type policyTable struct {
		ID                              uint
		DatasourceID                    uint
		Active                          bool
		Validation                      string
		Owner, Name, Link, SourceFilter string
		Metadata                        model.JSONText
	}
	policies := make([]policyTable, 0, len(tables))
	for _, table := range tables {
		policies = append(policies, policyTable{table.ID, table.DatasourceID, table.SourceActive, table.ValidationStatus, table.ResolvedOwner, table.ResolvedTable, table.DBLink, table.SourceFilter, table.MetadataJSON})
	}
	return reportdataset.Hash(struct {
		Sources []model.ReportDatasource
		Tables  []policyTable
		Configs []model.ReportBojunTableConfig
	}{sources, policies, configs}), nil
}

func boardCalculationKey(owner, board uint, id string) string {
	return projectredis.GenNamespace(fmt.Sprintf("table-board:calculation:%d:%d:%s", owner, board, id))
}

// Leave small values and values larger than the decoder budget in the existing JSON format.
func compressBoardSnapshot(raw []byte) ([]byte, error) {
	if len(raw) < boardSnapshotCompressThreshold || len(raw) > maxDecodedSnapshotBytes {
		return raw, nil
	}
	compressed, err := compressutil.Gzip(raw)
	if err != nil {
		return nil, err
	}
	if len(compressed) < len(raw) {
		return compressed, nil
	}
	return raw, nil
}

func decodeBoardSnapshot(payload []byte, limit int64, stored *storedBoardCalculation) error {
	if bytes.HasPrefix(payload, []byte{0x1f, 0x8b}) {
		reader, err := gzip.NewReader(bytes.NewReader(payload))
		if err != nil {
			return err
		}
		defer reader.Close()
		payload, err = io.ReadAll(io.LimitReader(reader, limit+1))
		if err != nil {
			return err
		}
		if int64(len(payload)) > limit {
			return errors.New("看板压缩快照超过解码上限")
		}
	}
	return json.Unmarshal(payload, stored)
}

func StoreBoardCalculation(ctx context.Context, owner, board uint, stamp string, calculation BoardCalculation) error {
	return storeBoardCalculation(ctx, boardSnapshotClient(projectredis.Instance()), owner, board, stamp, calculation)
}

func storeBoardCalculation(ctx context.Context, client boardSnapshotRedisClient, owner, board uint, stamp string, calculation BoardCalculation) error {
	started := time.Now()
	operationCtx, cancel := context.WithTimeout(ctx, boardSnapshotIOTimeout)
	defer cancel()
	if err := operationCtx.Err(); err != nil {
		return boardSnapshotOperationError(ctx, operationCtx, "set", board, calculation.CalculationID, 0, started, err)
	}
	if client == nil {
		return boardSnapshotOperationError(ctx, operationCtx, "set", board, calculation.CalculationID, 0, started, errors.New("redis client is not initialized"))
	}
	raw, err := json.Marshal(storedBoardCalculation{BoardCalculation: calculation, Export: calculation.Export, AccessStamp: stamp, Owner: owner, BoardID: board})
	if err != nil {
		return err
	}
	raw, err = compressBoardSnapshot(raw)
	if err != nil {
		return err
	}
	if err = operationCtx.Err(); err == nil {
		err = client.Set(operationCtx, boardCalculationKey(owner, board, calculation.CalculationID), raw, BoardSnapshotTTL).Err()
	}
	if err != nil {
		return boardSnapshotOperationError(ctx, operationCtx, "set", board, calculation.CalculationID, len(raw), started, err)
	}
	return nil
}

func LoadBoardCalculation(ctx context.Context, owner, board uint, id string) (BoardCalculation, string, error) {
	return loadBoardCalculation(ctx, boardSnapshotClient(projectredis.Instance()), owner, board, id)
}

func loadBoardCalculation(ctx context.Context, client boardSnapshotRedisClient, owner, board uint, id string) (BoardCalculation, string, error) {
	started := time.Now()
	if _, err := uuid.Parse(id); err != nil {
		return BoardCalculation{}, "", ErrBoardSnapshotExpired
	}
	operationCtx, cancel := context.WithTimeout(ctx, boardSnapshotIOTimeout)
	defer cancel()
	if err := operationCtx.Err(); err != nil {
		return BoardCalculation{}, "", boardSnapshotOperationError(ctx, operationCtx, "get", board, id, 0, started, err)
	}
	if client == nil {
		return BoardCalculation{}, "", boardSnapshotOperationError(ctx, operationCtx, "get", board, id, 0, started, errors.New("redis client is not initialized"))
	}
	raw, err := client.Get(operationCtx, boardCalculationKey(owner, board, id)).Bytes()
	if errors.Is(err, redis.Nil) {
		return BoardCalculation{}, "", ErrBoardSnapshotExpired
	}
	if err != nil {
		return BoardCalculation{}, "", boardSnapshotOperationError(ctx, operationCtx, "get", board, id, 0, started, err)
	}
	var stored storedBoardCalculation
	if err = decodeBoardSnapshot(raw, maxDecodedSnapshotBytes, &stored); err != nil {
		return BoardCalculation{}, "", err
	}
	if stored.Owner != owner || stored.BoardID != board || stored.CalculationID != id || time.Since(stored.AsOf) > BoardSnapshotTTL {
		return BoardCalculation{}, "", ErrBoardSnapshotExpired
	}
	stored.BoardCalculation.Export = stored.Export
	return stored.BoardCalculation, stored.AccessStamp, nil
}

func boardSnapshotClient(instance *projectredis.RdsClient) boardSnapshotRedisClient {
	if instance == nil || instance.Client == nil {
		return nil
	}
	// WithTimeout shares the original pool and changes only this client’s socket deadlines.
	return instance.Client.WithTimeout(boardSnapshotIOTimeout)
}

func boardSnapshotOperationError(ctx, operationCtx context.Context, operation string, board uint, id string, payloadBytes int, started time.Time, err error) error {
	remaining := "none"
	if deadline, ok := ctx.Deadline(); ok {
		remaining = time.Until(deadline).Round(time.Millisecond).String()
	}
	return fmt.Errorf("%w: operation=%s board_id=%d calculation_id=%s payload_bytes=%d elapsed=%s parent_context=%v operation_context=%v parent_remaining=%s: %w",
		ErrBoardSnapshotUnavailable, operation, board, id, payloadBytes, time.Since(started).Round(time.Millisecond), ctx.Err(), operationCtx.Err(), remaining, err)
}

func CurrentBoardAccessStamp(ctx context.Context, layout tableboard.Layout) (string, error) {
	return BoardAccessStamp(ctx, database.DB, layout)
}
