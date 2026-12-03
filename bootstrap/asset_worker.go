package bootstrap

import (
	"context"
	"os"
	"sync/atomic"
	"time"

	"gin-biz-web-api/global"
	"gin-biz-web-api/internal/dataasset"
	"gin-biz-web-api/internal/service/data_svc"
	"gin-biz-web-api/pkg/logger"
	"go.uber.org/zap"
)

type assetWorker struct {
	ctx     context.Context
	write   bool
	running atomic.Bool
}

func (w *assetWorker) Run() {
	if !w.running.CompareAndSwap(false, true) {
		return
	}
	defer w.running.Store(false)
	timeout := 30 * time.Minute
	if w.write {
		timeout = 30 * time.Second
	}
	ctx, cancel := context.WithTimeout(w.ctx, timeout)
	defer cancel()
	db, release, e := data_svc.AcquireAssetCatalog(ctx)
	if e == nil {
		defer release()
		if w.write {
			_, e = dataasset.ProcessNextWrite(ctx, db, func(ctx context.Context, id string) (*dataasset.Session, error) {
				return data_svc.AssetWriterSession(ctx, db, id)
			})
		} else {
			_, e = dataasset.ProcessNextPull(ctx, db, data_svc.AcquireAssetSource)
		}
	}
	if e != nil && ctx.Err() == nil {
		logger.Error("Oracle 资产后台任务失败", zap.Error(e))
	}
}
func registerAssetWorkers(ctx context.Context) {
	if os.Getenv("DATA_ASSET_DATASOURCE_ID") == "" {
		return
	}
	for _, write := range []bool{false, true} {
		id, e := global.Crontab.AddJob("@every 3s", &assetWorker{ctx: ctx, write: write})
		ifError(e, int(id), "Oracle 数据资产")
	}
}
