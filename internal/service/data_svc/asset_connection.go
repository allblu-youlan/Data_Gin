package data_svc

import (
	"context"
	"database/sql"
	"errors"
	"os"
	"strconv"
	"strings"

	"gin-biz-web-api/internal/reportrepo"
	"gin-biz-web-api/internal/reportsecret"
)

func AcquireAssetSource(ctx context.Context, id string) (*sql.DB, func(), error) {
	n, err := strconv.ParseUint(id, 10, 64)
	if err != nil || n == 0 {
		return nil, nil, ErrReportDatasourceNotFound
	}
	ds, err := reportrepo.New().GetReportDatasource(ctx, uint(n))
	if err != nil {
		return nil, nil, err
	}
	if !ds.Enabled {
		return nil, nil, ErrReportDatasourceNotFound
	}
	pass, err := (reportsecret.EnvironmentKeyring{}).Decrypt(ds.CredentialKeyVersion, ds.PasswordCiphertext)
	if err != nil {
		return nil, nil, err
	}
	a, close, err := acquireSelectOracle(ctx, *ds, pass)
	if err != nil {
		return nil, nil, err
	}
	return a.Pool(), close, nil
}
func AcquireAssetCatalog(ctx context.Context) (*sql.DB, func(), error) {
	id := os.Getenv("DATA_ASSET_DATASOURCE_ID")
	db, close, err := AcquireAssetSource(ctx, id)
	if err != nil {
		return nil, nil, err
	}
	schema := os.Getenv("DATA_ASSET_SCHEMA")
	if schema == "" {
		schema = "DATA_ASSET"
	}
	var current, user string
	err = db.QueryRowContext(ctx, "SELECT SYS_CONTEXT('USERENV','CURRENT_SCHEMA'),SYS_CONTEXT('USERENV','SESSION_USER') FROM dual").Scan(&current, &user)
	if err != nil || current != strings.ToUpper(schema) || user != current {
		close()
		return nil, nil, errors.New("资产连接与配置的独立 Schema 不符")
	}
	return db, close, nil
}
