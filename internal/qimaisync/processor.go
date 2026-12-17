package qimaisync

import (
	"context"
	"crypto/sha256"
	"errors"
	"fmt"
	"strings"

	"gin-biz-web-api/config"
	"gin-biz-web-api/internal/reportoracle"
	"gin-biz-web-api/internal/weather"
)

type Processor struct {
	config config.QimaiSyncConfig
	locker weather.TaskLocker
}

func NewProcessor(cfg config.QimaiSyncConfig, locker weather.TaskLocker) *Processor {
	return &Processor{config: cfg, locker: locker}
}

func (p *Processor) Process(parent context.Context) (resultErr error) {
	if !p.config.Enabled {
		return nil
	}
	ctx, cancel := context.WithTimeout(parent, p.config.Timeout)
	defer cancel()
	store := &lazyOracleStore{config: p.config.Oracle, deliveryEnabled: p.config.DeliveryEnabled}
	defer func() { resultErr = errors.Join(resultErr, store.Close()) }()
	source := &lazySQLServerSource{config: p.config.SQLServer}
	defer func() { resultErr = errors.Join(resultErr, source.Close()) }()
	// The lock is scoped to the destination schema, independently of credentials
	// and application instance names. Passwords never enter task payloads or keys.
	oracle := p.config.Oracle
	identity := fmt.Sprintf("%s:%d/%s/%s", strings.ToLower(oracle.Host), oracle.Port, strings.ToLower(oracle.ServiceName), strings.ToUpper(oracle.Username))
	key := fmt.Sprintf("qimai:%x", sha256.Sum256([]byte(identity)))
	return NewService(source, store, p.locker, key, p.config.BatchSize).Run(ctx)
}

// Open only inside the renewable lock, keeping contending workers away from
// both databases and allowing Oracle setup while the source is unavailable.
type lazyOracleStore struct {
	*OracleStore
	config          reportoracle.Config
	deliveryEnabled bool
}

func (s *lazyOracleStore) Initialize(ctx context.Context) error {
	store, err := OpenOracleStore(ctx, s.config)
	if err != nil {
		return err
	}
	store.deliveryEnabled = s.deliveryEnabled
	s.OracleStore = store
	return store.Initialize(ctx)
}

type lazySQLServerSource struct {
	*SQLServerSource
	config config.QimaiSQLServerConfig
}

func (s *lazySQLServerSource) Read(ctx context.Context, table Table, batchSize int, consume func([][]any) error) (int64, error) {
	if s.SQLServerSource == nil {
		source, err := OpenSQLServerSource(ctx, s.config)
		if err != nil {
			return 0, err
		}
		s.SQLServerSource = source
	}
	return s.SQLServerSource.Read(ctx, table, batchSize, consume)
}
