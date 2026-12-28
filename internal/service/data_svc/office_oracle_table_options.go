package data_svc

import (
	"context"
	"crypto/sha256"
	"encoding/json"
	"fmt"
	"slices"
	"time"

	"gin-biz-web-api/internal/reportoracle"
)

// OfficeResultTableOption omits column counts until the user selects a table.
type OfficeResultTableOption struct {
	Owner string `json:"owner"`
	Name  string `json:"name"`
}

type officeTableOptionsCacheKey struct {
	Connection [sha256.Size]byte
	Query      reportoracle.ResultTableCatalogQuery
}

// ListResultTableOptions reads the lightweight table picker catalog.
func (service *OfficeOracleMetadataService) ListResultTableOptions(ctx context.Context, owner, search string, limit int) ([]OfficeResultTableOption, error) {
	if service == nil || service.open == nil || ctx == nil {
		return nil, fmt.Errorf("office message metadata: invalid request")
	}
	query, err := reportoracle.NormalizeResultTableCatalogQuery(reportoracle.ResultTableCatalogQuery{
		Owner: owner, Search: search, Limit: normalizeOfficeMetadataLimit(limit), SkipColumnCount: true,
	})
	if err != nil {
		return nil, err
	}
	config, queryTimeout, err := service.readConfiguration()
	if err != nil {
		return nil, err
	}
	// Bind the cache to the exact connection settings, including credentials,
	// without retaining a printable secret in its key. Load with this same config.
	encoded, err := json.Marshal(struct {
		Oracle       reportoracle.Config
		QueryTimeout time.Duration
	}{config, queryTimeout})
	if err != nil {
		return nil, fmt.Errorf("office message metadata: encode connection identity: %w", err)
	}
	key := officeTableOptionsCacheKey{Connection: sha256.Sum256(encoded), Query: query}
	load := func(loadCtx context.Context) ([]OfficeResultTableOption, error) {
		var result []OfficeResultTableOption
		err := service.withConfiguredConnection(loadCtx, config, queryTimeout, func(queryCtx context.Context, connection officeOracleMetadataConnection) error {
			items, err := connection.ListResultTables(queryCtx, query)
			if err != nil {
				return err
			}
			result = make([]OfficeResultTableOption, 0, len(items))
			for _, item := range items {
				result = append(result, OfficeResultTableOption{Owner: item.Owner, Name: item.Name})
			}
			return nil
		})
		return result, err
	}
	items, err := service.tableOptionsCache.GetOrLoad(ctx, key, load)
	if err != nil {
		return nil, err
	}
	return slices.Clone(items), nil
}
