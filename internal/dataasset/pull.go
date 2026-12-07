package dataasset

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"maps"
	"sort"
	"strings"
	"time"

	"github.com/godror/godror"
	"github.com/google/uuid"
)

// EnqueuePull persists intent before a worker can see it. A scope has at most
// one unfinished pull, including a worker whose lease is awaiting recovery.
func EnqueuePull(ctx context.Context, db *sql.DB, scopeID, tableID, actorID, requestKey string) (string, error) {
	return enqueuePull(ctx, db, scopeID, tableID, actorID, requestKey, 0)
}

// EnqueueConfirmedEmptyPull is for administrators who reviewed a failed full
// scan at the current generation. The worker still reads and verifies the owner.
func EnqueueConfirmedEmptyPull(ctx context.Context, db *sql.DB, scopeID, actorID, requestKey string) (string, error) {
	return enqueuePull(ctx, db, scopeID, "", actorID, requestKey, 1)
}

func enqueuePull(ctx context.Context, db *sql.DB, scopeID, tableID, actorID, requestKey string, confirm int) (string, error) {
	if strings.TrimSpace(requestKey) == "" || len(requestKey) > 128 {
		return "", invalid("请求键不能为空或超过128字节")
	}
	var id string
	err := inTx(ctx, db, func(tx *sql.Tx) error {
		var generation int64
		if err := tx.QueryRowContext(ctx, "SELECT generation FROM asset_scopes WHERE id=:1 AND enabled=1 FOR UPDATE", scopeID).Scan(&generation); err != nil {
			return err
		}
		var scope string
		var table sql.NullString
		var priorConfirm int
		err := tx.QueryRowContext(ctx, "SELECT id,scope_id,table_id,confirm_empty FROM asset_runs WHERE actor_id=:1 AND kind='PULL' AND request_key=:2", actorID, requestKey).Scan(&id, &scope, &table, &priorConfirm)
		if err == nil {
			if scope != scopeID || table.String != tableID || confirm != priorConfirm {
				return stale("请求键已用于其他采集范围")
			}
			return nil
		}
		if !errors.Is(err, sql.ErrNoRows) {
			return err
		}
		if tableID != "" {
			var n int
			if err := tx.QueryRowContext(ctx, "SELECT 1 FROM asset_tables WHERE id=:1 AND scope_id=:2 AND identity_slot=0", tableID, scopeID).Scan(&n); err != nil {
				return err
			}
		}
		var count int
		if err := tx.QueryRowContext(ctx, "SELECT COUNT(*) FROM asset_runs WHERE scope_id=:1 AND kind IN ('PULL','WRITEBACK') AND status IN ('QUEUED','RUNNING')", scopeID).Scan(&count); err != nil {
			return err
		}
		if count > 0 {
			return stale("该范围有任务正在执行")
		}
		if confirm == 1 {
			var code sql.NullString
			e := tx.QueryRowContext(ctx, "SELECT error_code FROM asset_runs WHERE scope_id=:1 AND generation=:2 AND kind='PULL' AND table_id IS NULL ORDER BY id DESC FETCH FIRST 1 ROW ONLY", scopeID, generation).Scan(&code)
			if e != nil && !errors.Is(e, sql.ErrNoRows) {
				return e
			}
			if code.String != "EMPTY_REVIEW" {
				return stale("请先运行全量同步并复核意外空清单")
			}
		}
		var newID int64
		var member any
		if tableID != "" {
			member = tableID
		}
		_, err = tx.ExecContext(ctx, "INSERT INTO asset_runs(scope_id,table_id,actor_id,kind,request_key,generation,confirm_empty) VALUES(:1,:2,:3,'PULL',:4,:5,:6) RETURNING id INTO :7", scopeID, member, actorID, requestKey, generation, confirm, sql.Out{Dest: &newID})
		id = fmt.Sprint(newID)
		return err
	})
	return id, err
}

type pullJob struct {
	id, scope, tableID, table, actor, reader, owner, path, fingerprint, token string
	generation                                                                int64
	confirm                                                                   int
}

const claimablePull = `kind='PULL' AND (status='QUEUED' OR (status='RUNNING' AND lease_until<SYSTIMESTAMP))`

func ProcessNextPull(ctx context.Context, db *sql.DB, acquire func(context.Context, string) (*sql.DB, func(), error)) (bool, error) {
	var j pullJob
	err := db.QueryRowContext(ctx, "SELECT id FROM asset_runs WHERE "+claimablePull+" ORDER BY id FETCH FIRST 1 ROW ONLY").Scan(&j.id)
	if errors.Is(err, sql.ErrNoRows) {
		return false, nil
	}
	if err != nil {
		return false, err
	}
	j.token = uuid.NewString()
	res, err := db.ExecContext(ctx, `UPDATE asset_runs SET status='RUNNING', lease_token=:1,lease_until=SYSTIMESTAMP+INTERVAL '90' SECOND,
started_at=COALESCE(started_at,SYSTIMESTAMP),attempt=attempt+1 WHERE id=:2 AND `+claimablePull, j.token, j.id)
	if err != nil {
		return false, err
	}
	n, err := res.RowsAffected()
	if err != nil || n == 0 {
		return false, err
	}
	work, cancel := context.WithCancel(ctx)
	done := make(chan struct{})
	go func() {
		defer close(done)
		ticker := time.NewTicker(25 * time.Second)
		defer ticker.Stop()
		for {
			select {
			case <-work.Done():
				return
			case <-ticker.C:
				hb, stop := context.WithTimeout(work, 15*time.Second)
				r, e := db.ExecContext(hb, "UPDATE asset_runs SET lease_until=SYSTIMESTAMP+INTERVAL '90' SECOND WHERE id=:1 AND lease_token=:2 AND status='RUNNING'", j.id, j.token)
				stop()
				if e != nil {
					cancel()
					return
				}
				n, e := r.RowsAffected()
				if e != nil || n == 0 {
					cancel()
					return
				}
			}
		}
	}()
	err = j.execute(work, db, acquire)
	cancel()
	<-done
	if err != nil && ctx.Err() == nil {
		code := "PULL_FAILED"
		note := "采集或目录核对失败，请检查读取授权与任务日志"
		if errors.Is(err, errCatalogChanged) {
			note = "源端表或字段身份发生变化，请重新同步"
		} else if errors.Is(err, errEmptyCatalog) {
			code = "EMPTY_REVIEW"
			note = "未发现预期表，请复核范围与源账号权限"
		}
		args := params{note, code}
		update := "UPDATE asset_runs SET status='FAILED',error_message=:1,error_code=:2,finished_at=SYSTIMESTAMP,lease_until=NULL"
		var difference *catalogDifference
		if errors.As(err, &difference) {
			b, marshalErr := json.Marshal(difference)
			if marshalErr != nil {
				return true, errors.Join(err, marshalErr)
			}
			update += ",counts_json=" + args.bind(textLob(string(b)))
		}
		idBind, tokenBind := args.bind(j.id), args.bind(j.token)
		_, reportErr := db.ExecContext(ctx, update+" WHERE id="+idBind+" AND lease_token="+tokenBind+" AND status='RUNNING'", args...)
		return true, errors.Join(err, reportErr)
	}
	return true, err
}

var errEmptyCatalog = errors.New("意外空清单")
var errCatalogChanged = errors.New("字典或范围已变化")

func (j *pullJob) execute(ctx context.Context, db *sql.DB, acquire func(context.Context, string) (*sql.DB, func(), error)) error {
	var tid, tname sql.NullString
	err := db.QueryRowContext(ctx, `SELECT s.id,r.table_id,t.table_name,r.actor_id,s.read_ds_id,s.owner,s.access_path,s.target_fingerprint,r.generation,r.confirm_empty
FROM asset_runs r JOIN asset_scopes s ON s.id=r.scope_id LEFT JOIN asset_tables t ON t.id=r.table_id
WHERE r.id=:1 AND s.enabled=1 AND s.generation=r.generation`, j.id).Scan(&j.scope, &tid, &tname, &j.actor, &j.reader, &j.owner, &j.path, &j.fingerprint, &j.generation, &j.confirm)
	if err != nil {
		return err
	}
	j.tableID = tid.String
	j.table = tname.String
	src, release, err := acquire(ctx, j.reader)
	if err != nil {
		return err
	}
	defer release()
	fp, err := ReadFingerprint(ctx, src, j.path)
	if err != nil {
		return err
	}
	if fp != j.fingerprint {
		return errors.New("源库指纹与范围配置不一致")
	}
	link, err := dictionarySuffix(j.path)
	if err != nil {
		return err
	}
	snapshot, e := src.BeginTx(ctx, &sql.TxOptions{ReadOnly: true})
	if e != nil {
		return e
	}
	defer snapshot.Rollback()
	s := sourceDirectory{func(c context.Context, q string, a ...any) ([]dictionaryRow, error) {
		return fetchDictionary(c, snapshot, q, a...)
	}, j.owner, link, j.table}
	tables, err := s.tables(ctx)
	if err != nil {
		return err
	}
	var previous int
	if len(tables) == 0 {
		if e := db.QueryRowContext(ctx, "SELECT COUNT(*) FROM asset_tables WHERE scope_id=:1 AND presence='PRESENT'", j.scope).Scan(&previous); e != nil {
			return e
		}
	}
	if e := j.checkTableCount(len(tables), previous); e != nil {
		return e
	}
	identities := map[string]map[string]string{}
	tableIDs := map[string]string{}
	for idx, h := range tables {
		meta, cols, err := s.scanTable(ctx, h)
		if err != nil {
			return err
		}
		name := h["table_name"]
		identities[name], err = columnIdentityMap(cols)
		if err != nil {
			return err
		}
		tableIDs[name] = h["object_id"]
		err = inTx(ctx, db, func(tx *sql.Tx) error {
			if err := j.stage(ctx, tx, "TABLE", name, "", meta); err != nil {
				return err
			}
			for _, col := range cols {
				if err := j.stage(ctx, tx, "COLUMN", name, col["column_name"], col); err != nil {
					return err
				}
			}
			progress := fmt.Sprintf(`{"tablesScanned":%d,"tablesExpected":%d}`, idx+1, len(tables))
			res, e := tx.ExecContext(ctx, "UPDATE asset_runs SET counts_json=:1 WHERE id=:2 AND lease_token=:3 AND status='RUNNING'", textLob(progress), j.id, j.token)
			if e != nil {
				return e
			}
			n, e := res.RowsAffected()
			if e != nil {
				return e
			}
			if n != 1 {
				return errors.New("任务已被接管")
			}
			return nil
		})
		if err != nil {
			return err
		}
	}
	if e := s.verify(ctx, tableIDs, identities); e != nil {
		return e
	}
	if e := snapshot.Commit(); e != nil {
		return e
	}
	return j.publish(ctx, db, tableIDs, identities)
}
func columnIdentityMap(cols []dictionaryRow) (map[string]string, error) {
	keys := map[string]string{}
	for _, col := range cols {
		n, id := col["column_name"], col["internal_column_id"]
		if n == "" || id == "" {
			return nil, errCatalogChanged
		}
		if _, dup := keys[n]; dup {
			return nil, errCatalogChanged
		}
		keys[n] = id
	}
	return keys, nil
}
func (j pullJob) stage(ctx context.Context, tx *sql.Tx, kind, table, col string, obj any) error {
	b, err := json.Marshal(obj)
	if err != nil {
		return err
	}
	_, err = tx.ExecContext(ctx, "INSERT INTO asset_scan_staging(run_id,lease_token,object_type,table_name,column_name,attributes_json) VALUES(:1,:2,:3,:4,:5,:6)", j.id, j.token, kind, table, col, godror.Lob{Reader: strings.NewReader(string(b)), IsClob: true})
	return err
}

func (s sourceDirectory) verify(ctx context.Context, tableIDs map[string]string, identities map[string]map[string]string) error {
	again, err := s.tables(ctx)
	if err != nil {
		return err
	}
	verified := map[string]string{}
	for _, h := range again {
		verified[h["table_name"]] = h["object_id"]
	}
	if e := compareCatalogKeys("", tableIDs, verified); e != nil {
		return e
	}
	for _, h := range again {
		name := h["table_name"]
		cols, e := s.query(ctx, "SELECT column_name,internal_column_id FROM all_tab_cols# WHERE owner=:1 AND table_name=:2", s.owner, name)
		if e != nil {
			return e
		}
		keys, e := columnIdentityMap(cols)
		if e != nil {
			return e
		}
		if e = compareCatalogKeys(name, identities[name], keys); e != nil {
			return e
		}
	}
	return nil
}

// Record exact differing physical names with the failed run while leaving its
// staged rows and the previous published catalog available for investigation.
type catalogDifference struct {
	TableName string   `json:"tableName,omitempty"`
	Added     []string `json:"added,omitempty"`
	Missing   []string `json:"missing,omitempty"`
	Replaced  []string `json:"replaced,omitempty"`
}

func (*catalogDifference) Error() string { return errCatalogChanged.Error() }
func (*catalogDifference) Unwrap() error { return errCatalogChanged }
func compareCatalogKeys(table string, before, after map[string]string) error {
	if maps.Equal(before, after) {
		return nil
	}
	d := &catalogDifference{TableName: table}
	for k, old := range before {
		v, ok := after[k]
		if !ok {
			d.Missing = append(d.Missing, k)
		} else if v != old {
			d.Replaced = append(d.Replaced, k)
		}
	}
	for k := range after {
		if _, ok := before[k]; !ok {
			d.Added = append(d.Added, k)
		}
	}
	sort.Strings(d.Added)
	sort.Strings(d.Missing)
	sort.Strings(d.Replaced)
	return d
}

// checkTableCount keeps a disappearing OWNER under review until an administrator
// confirms the same generation. A single-table failure never unpublishes it.
func (j pullJob) checkTableCount(found, previous int) error {
	if found > 0 && j.confirm == 1 {
		return stale("源清单已恢复，请重新运行普通全量同步")
	}
	if found == 0 && (j.tableID != "" || previous > 0 && j.confirm != 1) {
		return errEmptyCatalog
	}
	return nil
}
