package dataasset

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"maps"
	"os"
	"strings"
	"testing"
	"time"

	"github.com/google/uuid"
)

// Use a disposable asset schema and two distinct source owners populated with
// scripts/oracle-assets/testdata/retail.sql. This test retains the two catalogs
// for API/UI acceptance. Run it with the application's asset worker stopped.
func TestOracleAssetMigrateAndPull(t *testing.T) {
	assetDSN := os.Getenv("DATA_ASSET_TEST_MIGRATION_DSN")
	if assetDSN == "" {
		t.Skip("未配置已授权的 DATA_ASSET_TEST_MIGRATION_DSN")
	}
	ctx, cancel := context.WithTimeout(t.Context(), 15*time.Minute)
	defer cancel()
	connect := func(env string) *sql.DB {
		t.Helper()
		dsn := os.Getenv(env)
		if dsn == "" {
			t.Fatalf("需要测试连接环境变量 %s", env)
		}
		db, e := sql.Open("godror", dsn)
		if e != nil {
			t.Fatal(e)
		}
		t.Cleanup(func() { db.Close() })
		return db
	}
	asset := connect("DATA_ASSET_TEST_MIGRATION_DSN")
	sourceA, sourceB := connect("DATA_ASSET_TEST_OWNER_A_DSN"), connect("DATA_ASSET_TEST_OWNER_B_DSN")
	var ownerA, ownerB, schema string
	for _, x := range []struct {
		db   *sql.DB
		dest *string
	}{{asset, &schema}, {sourceA, &ownerA}, {sourceB, &ownerB}} {
		if e := x.db.QueryRowContext(ctx, "SELECT USER FROM dual").Scan(x.dest); e != nil {
			t.Fatal(e)
		}
	}
	want := os.Getenv("DATA_ASSET_TEST_SCHEMA")
	if want == "" || schema != want || schema == "SYS" || schema == "SYSTEM" || ownerA == ownerB || ownerA == schema || ownerB == schema {
		t.Fatal("测试资产 Schema 或两个测试 OWNER 名称不符")
	}
	// Run PL/SQL blocks as the Oracle driver sees them, without depending on SQL*Plus.
	apply := func(version string) {
		t.Helper()
		b, e := os.ReadFile("../../scripts/oracle-assets/" + version + ".sql")
		if e != nil {
			t.Fatal(e)
		}
		for _, stmt := range strings.Split(string(b), "\n/\n") {
			if strings.TrimSpace(stmt) != "" {
				if _, e := asset.ExecContext(ctx, stmt); e != nil {
					t.Fatalf("%s: %v", version, e)
				}
			}
		}
	}
	apply("v001")
	apply("v001")
	for i := 0; i < 2; i++ {
		apply("v002")
		apply("v003")
		apply("v004")
		apply("verify")
	}
	// Distinct datasource IDs ensure the scope key is independent of table names.
	connections := map[string]*sql.DB{"710001": sourceA, "710002": sourceB}
	acquire := func(_ context.Context, id string) (*sql.DB, func(), error) {
		db := connections[id]
		if db == nil {
			return nil, nil, errors.New("源连接已中断")
		}
		return db, func() {}, nil
	}
	var writer *sql.DB
	if os.Getenv("DATA_ASSET_TEST_WRITE_DSN") != "" {
		writer = connect("DATA_ASSET_TEST_WRITE_DSN")
		var user string
		if e := writer.QueryRowContext(ctx, "SELECT USER FROM dual").Scan(&user); e != nil || user != ownerA {
			t.Fatal("专用测试写连接必须属于测试 OWNER A", e)
		}
		readFP, e := ReadFingerprint(ctx, sourceA, "DIRECT")
		if e != nil {
			t.Fatal(e)
		}
		writeFP, e := ReadFingerprint(ctx, writer, "DIRECT")
		if e != nil || writeFP != readFP {
			t.Fatal("写连接目标库与 OWNER A 不符", e)
		}
		// Start every repeat with known comments on the two fixture columns.
		for _, q := range []string{"COMMENT ON COLUMN ASSET_DEMO_REGIONS.REGION_NAME IS '区域名称'", "COMMENT ON COLUMN ASSET_DEMO_REGIONS.REGION_ID IS '区域编码'"} {
			if _, e := writer.ExecContext(ctx, q); e != nil {
				t.Fatal(e)
			}
		}
		connections["710003"] = writer
	}
	var wideTableIDs []string
	for _, entry := range []struct{ id, owner string }{{"710001", ownerA}, {"710002", ownerB}} {
		src := connections[entry.id]
		fp, e := ReadFingerprint(ctx, src, "DIRECT")
		if e != nil {
			t.Fatal(e)
		}
		var scope string
		e = asset.QueryRowContext(ctx, "SELECT id FROM asset_scopes WHERE read_ds_id=:1 AND access_path='DIRECT' AND owner=:2 AND target_fingerprint=:3", entry.id, entry.owner, fp).Scan(&scope)
		if errors.Is(e, sql.ErrNoRows) {
			var id int64
			_, e = asset.ExecContext(ctx, "INSERT INTO asset_scopes(read_ds_id,target_fingerprint,owner) VALUES(:1,:2,:3) RETURNING id INTO :4", entry.id, fp, entry.owner, sql.Out{Dest: &id})
			scope = fmt.Sprint(id)
		}
		if e != nil {
			t.Fatal(e)
		}
		run := func(wantFailure bool) {
			t.Helper()
			r, e := EnqueuePull(ctx, asset, scope, "", "1", uuid.NewString())
			if e != nil {
				t.Fatal(e)
			}
			handled, err := ProcessNextPull(ctx, asset, acquire)
			if !handled || (err != nil) != wantFailure {
				t.Fatalf("采集 run=%s handled=%t err=%v", r, handled, err)
			}
			var status string
			if e := asset.QueryRowContext(ctx, "SELECT status FROM asset_runs WHERE id=:1", r).Scan(&status); e != nil {
				t.Fatal(e)
			}
			if wantFailure && status != "FAILED" || !wantFailure && status != "SUCCEEDED" {
				t.Fatal(status)
			}
		}
		run(false)
		var tid string
		var generation int64
		if e := asset.QueryRowContext(ctx, "SELECT t.id,s.generation FROM asset_tables t JOIN asset_scopes s ON s.id=t.scope_id WHERE s.id=:1 AND t.table_name='ASSET_DEMO_WIDE' AND t.presence='PRESENT'", scope).Scan(&tid, &generation); e != nil {
			t.Fatal(e)
		}
		wideTableIDs = append(wideTableIDs, tid)
		direct, e := fetchDictionary(ctx, src, "SELECT column_name,internal_column_id FROM all_tab_cols WHERE owner=:1 AND table_name='ASSET_DEMO_WIDE'", entry.owner)
		if e != nil {
			t.Fatal(e)
		}
		published, e := fetchDictionary(ctx, asset, "SELECT column_name,internal_column_id FROM asset_columns WHERE table_id=:1 AND presence='PRESENT'", tid)
		if e != nil {
			t.Fatal(e)
		}
		wanted, e := columnIdentityMap(direct)
		if e != nil {
			t.Fatal(e)
		}
		got, e := columnIdentityMap(published)
		if e != nil || len(wanted) < 329 || !maps.Equal(got, wanted) {
			t.Fatalf("%s 字段集合不一致 %d / %d", entry.owner, len(got), len(wanted))
		}
		var nulls int
		if e := asset.QueryRowContext(ctx, "SELECT COUNT(*) FROM asset_columns WHERE table_id=:1 AND column_name='F001' AND source_comment IS NULL", tid).Scan(&nulls); e != nil || nulls != 1 {
			t.Fatal("缺少未注释列", e)
		}
		delete(connections, entry.id)
		run(true)
		connections[entry.id] = src
		var after int64
		if e := asset.QueryRowContext(ctx, "SELECT generation FROM asset_scopes WHERE id=:1", scope).Scan(&after); e != nil || after != generation {
			t.Fatal("中断后代次发生变化", e)
		}
		if entry.id == "710001" {
			t.Run("ExplicitCommentWriteback", func(t *testing.T) {
				if writer == nil {
					t.Skip("未设置获授权的 DATA_ASSET_TEST_WRITE_DSN")
				}
				verifyOracleCommentWriteback(t, ctx, asset, sourceA, writer, scope, acquire)
			})
		}

	}
	if wideTableIDs[0] == wideTableIDs[1] {
		t.Fatal("不同 OWNER 的同名表被合并")
	}
}
