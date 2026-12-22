package data_svc

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"math/rand"
	"reflect"
	"strconv"
	"testing"
	"time"

	"gin-biz-web-api/internal/tableboard"
	"gin-biz-web-api/pkg/compressutil"

	"github.com/go-redis/redis/v8"
	"github.com/google/uuid"
)

func TestBoardSnapshotLargeExportFitsRedisWriteBudget(t *testing.T) {
	initBoardSnapshotTestConfig(t)
	export := BoardExport{Foreground: "#000000", Background: "#ffffff"}
	for sheet := range 18 {
		section := BoardExportSheet{
			Title: fmt.Sprintf("区块 %d", sheet+1), HiddenRows: []int{3, 5},
			Numbers: map[string]boardNumber{}, Colors: map[string]boardPalette{"A3": {"#112233", "#ffeecc"}},
		}
		rows := 67
		if sheet == 17 {
			rows += 9
		}
		for row := range rows {
			values := make([]string, 24)
			for col := range values {
				address := tableboard.Address(row, col)
				n := (sheet*100+row)*24 + col
				values[col] = fmt.Sprintf("%d.25", n)
				section.Numbers[address] = boardNumber{Raw: values[col], Format: "money_2"}
			}
			section.Rows = append(section.Rows, values)
		}
		section.Rows[0][0] = "23.46%"
		section.Numbers["A1"] = boardNumber{Raw: "0.234567890123456", Format: "percent_2"}
		export.Sections = append(export.Sections, section)
	}
	id := uuid.NewString()
	want := BoardCalculation{CalculationID: id, Revision: 18, AsOf: time.Now().UTC(), Export: export}
	stored := storedBoardCalculation{BoardCalculation: want, Owner: 41, BoardID: 7, Export: export, AccessStamp: "policy-a"}
	plain, err := json.Marshal(stored)
	if err != nil || len(plain) < 1_500_000 {
		t.Fatalf("representative snapshot size=%d err=%v", len(plain), err)
	}
	var wire []byte
	client := boardSnapshotRedisStub{
		set: func(_ context.Context, key string, value interface{}, ttl time.Duration) *redis.StatusCmd {
			wire = value.([]byte)
			if key != boardCalculationKey(41, 7, id) || ttl != BoardSnapshotTTL {
				t.Fatalf("unexpected snapshot key/TTL: %s %s", key, ttl)
			}
			// Simulate the bytes the remote connection can transfer before its write deadline.
			if len(wire) > 512<<10 {
				return redis.NewStatusResult("", context.DeadlineExceeded)
			}
			return redis.NewStatusResult("OK", nil)
		},
		get: func(context.Context, string) *redis.StringCmd { return redis.NewStringResult(string(wire), nil) },
	}
	if err := storeBoardCalculation(t.Context(), client, 41, 7, "policy-a", want); err != nil {
		t.Fatal(err)
	}
	if !bytes.HasPrefix(wire, []byte{0x1f, 0x8b}) {
		t.Fatal("large snapshot was not compressed")
	}
	// New readers must also export snapshots from before the deployment.
	for _, payload := range [][]byte{wire, plain} {
		wire = payload
		got, stamp, err := loadBoardCalculation(t.Context(), client, 41, 7, id)
		if err != nil || stamp != "policy-a" || !reflect.DeepEqual(got, want) {
			t.Fatalf("export metadata changed during round trip: stamp=%q err=%v", stamp, err)
		}
		for _, pair := range [][2]uint{{42, 7}, {41, 8}} {
			if _, _, err := loadBoardCalculation(t.Context(), client, pair[0], pair[1], id); !errors.Is(err, ErrBoardSnapshotExpired) {
				t.Fatalf("identity mismatch was accepted: %v", err)
			}
		}
	}
}

func TestBoardSnapshotRejectsDamagedCompressedValues(t *testing.T) {
	initBoardSnapshotTestConfig(t)
	good, err := compressutil.Gzip([]byte(`{"owner":41}`))
	if err != nil {
		t.Fatal(err)
	}
	invalid, err := compressutil.Gzip([]byte("invalid json"))
	if err != nil {
		t.Fatal(err)
	}
	for i, payload := range [][]byte{{0x1f, 0x8b, 0}, good[:len(good)-1], invalid} {
		t.Run(strconv.Itoa(i), func(t *testing.T) {
			client := boardSnapshotRedisStub{get: func(context.Context, string) *redis.StringCmd { return redis.NewStringResult(string(payload), nil) }}
			if _, _, e := loadBoardCalculation(t.Context(), client, 41, 7, uuid.NewString()); e == nil || errors.Is(e, ErrBoardSnapshotExpired) || errors.Is(e, ErrBoardSnapshotUnavailable) {
				t.Fatalf("expected payload format error: %v", e)
			}
		})
	}
}

func TestBoardSnapshotCompressionThresholdAndDecodeLimit(t *testing.T) {
	below := bytes.Repeat([]byte("x"), boardSnapshotCompressThreshold-1)
	plain, err := compressBoardSnapshot(below)
	if err != nil || !bytes.Equal(plain, below) {
		t.Fatalf("small snapshot changed: %v", err)
	}
	atThreshold := append(below, 'x')
	zipped, err := compressBoardSnapshot(atThreshold)
	if err != nil || !bytes.HasPrefix(zipped, []byte{0x1f, 0x8b}) {
		t.Fatalf("snapshot at threshold not compressed: %v", err)
	}
	// High-entropy bytes are not worth wrapping in a larger gzip member.
	random := make([]byte, boardSnapshotCompressThreshold)
	if _, err := rand.New(rand.NewSource(134)).Read(random); err != nil {
		t.Fatal(err)
	}
	if kept, err := compressBoardSnapshot(random); err != nil || !bytes.Equal(kept, random) {
		t.Fatalf("uncompressible data changed: %v", err)
	}
	// A short limit exercises both boundary cases without a 128 MiB test allocation.
	raw := []byte(`{"owner":41}`)
	zipped, err = compressutil.Gzip(raw)
	if err != nil {
		t.Fatal(err)
	}
	var stored storedBoardCalculation
	if err = decodeBoardSnapshot(zipped, int64(len(raw)), &stored); err != nil || stored.Owner != 41 {
		t.Fatalf("exact decoded limit: %v", err)
	}
	if err = decodeBoardSnapshot(zipped, int64(len(raw)-1), &stored); err == nil {
		t.Fatal("accepted value over the decoded limit")
	}
}
