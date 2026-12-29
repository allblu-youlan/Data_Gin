package data_svc

import (
	"archive/zip"
	"bytes"
	"context"
	"encoding/base64"
	"encoding/binary"
	"errors"
	"fmt"
	"io"
	"math"
	"math/rand"
	"os"
	"path/filepath"
	"testing"

	"github.com/xuri/excelize/v2"
)

func TestOracleExcelArchiveDoesNotPublishAfterProgressFailure(t *testing.T) {
	dir := t.TempDir()
	output := filepath.Join(dir, excelMatchResultFileName)
	if err := os.WriteFile(output, []byte("previous complete artifact"), 0600); err != nil {
		t.Fatal(err)
	}
	rows := &fakeOracleExcelRows{}
	config := OracleExcelExportConfig{TableName: "ORDERS", Columns: []OracleExcelExportColumn{{Field: "CODE", Title: "编码"}}}
	_, _, err := renderOracleExcelTestRows(t.Context(), rows, config, oracleExcelTestSchema(), dir, 2, func(int) error {
		return context.Canceled
	})
	if !errors.Is(err, context.Canceled) {
		t.Fatalf("render error = %v", err)
	}
	b, err := os.ReadFile(output)
	if err != nil || string(b) != "previous complete artifact" {
		t.Fatalf("published a new artifact despite failure: size=%d err=%v", len(b), err)
	}
	files, err := os.ReadDir(dir)
	if err != nil || len(files) != 1 {
		t.Fatalf("partial files left after failure: %v err=%v", files, err)
	}
}

func TestOracleExcelZip64LocalHeaders(t *testing.T) {
	file, err := os.CreateTemp(t.TempDir(), "archive")
	if err != nil {
		t.Fatal(err)
	}
	defer file.Close()
	zw := zip.NewWriter(file)
	for _, name := range []string{"xl/small.xml", "xl/worksheets/sheet2.xml", "xl/worksheets/sheet3.xml"} {
		if name == "xl/small.xml" {
			w, err := zw.Create(name)
			if err != nil {
				t.Fatal(err)
			}
			if _, err := io.WriteString(w, "small"); err != nil {
				t.Fatal(err)
			}
			continue
		}
		// Emit a ZIP64 directory without generating 4 GiB of workbook data.
		if _, err := zw.CreateRaw(&zip.FileHeader{Name: name, ReaderVersion: 20, UncompressedSize64: math.MaxUint32 + 1}); err != nil {
			t.Fatal(err)
		}
	}
	if err := zw.Close(); err != nil {
		t.Fatal(err)
	}
	if err := fixOracleExcelZip64Headers(file); err != nil {
		t.Fatal(err)
	}
	archive, err := zip.OpenReader(file.Name())
	if err != nil {
		t.Fatal(err)
	}
	defer archive.Close()
	for i, entry := range archive.File {
		dataOffset, err := entry.DataOffset()
		if err != nil {
			t.Fatal(err)
		}
		var version [2]byte
		if _, err := file.ReadAt(version[:], dataOffset-int64(30+len(entry.Name))+4); err != nil {
			t.Fatal(err)
		}
		expected := uint16(45)
		if i == 0 {
			expected = 20
		}
		if got := binary.LittleEndian.Uint16(version[:]); got != expected {
			t.Fatalf("local header %s version = %d, want %d", entry.Name, got, expected)
		}
	}
}

func TestOracleExcelZipWriterStopsActiveEntryOnCancellation(t *testing.T) {
	ctx, cancel := context.WithCancel(t.Context())
	defer cancel()
	var output bytes.Buffer
	archive := oracleExcelZipWriter{Writer: zip.NewWriter(&output), ctx: ctx}
	entry, err := archive.Create("sheet.xml")
	if err != nil {
		t.Fatal(err)
	}
	if _, err := io.WriteString(entry, "first part"); err != nil {
		t.Fatal(err)
	}
	cancel()
	if n, err := io.WriteString(entry, "remaining data"); n != 0 || !errors.Is(err, context.Canceled) {
		t.Fatalf("write after cancellation = %d, %v", n, err)
	}
	if err := archive.Close(); err != nil {
		t.Fatal(err)
	}
}

func BenchmarkOracleExcelArchive(b *testing.B) {
	for _, mode := range []string{"buffered", "disk"} {
		b.Run(mode, func(b *testing.B) {
			workbook := excelize.NewFile()
			b.Cleanup(func() { _ = workbook.Close() })
			stream, err := workbook.NewStreamWriter("Sheet1")
			if err != nil {
				b.Fatal(err)
			}
			random := rand.New(rand.NewSource(241))
			payload := make([]byte, 3072)
			for row := 1; row <= 8192; row++ {
				_, _ = random.Read(payload)
				if err := stream.SetRow(fmt.Sprintf("A%d", row), []interface{}{base64.StdEncoding.EncodeToString(payload)}); err != nil {
					b.Fatal(err)
				}
			}
			if err := stream.Flush(); err != nil {
				b.Fatal(err)
			}
			fileName := filepath.Join(b.TempDir(), "benchmark.xlsx")
			b.ReportAllocs()
			b.ResetTimer()
			for i := 0; i < b.N; i++ {
				if mode == "buffered" {
					if err := workbook.SaveAs(fileName); err != nil {
						b.Fatal(err)
					}
					continue
				}
				out, err := os.Create(fileName)
				if err != nil {
					b.Fatal(err)
				}
				writeErr := writeOracleExcelArchive(b.Context(), workbook, out)
				closeErr := out.Close()
				if err := errors.Join(writeErr, closeErr); err != nil {
					b.Fatal(err)
				}
			}
			b.StopTimer()
			stat, err := os.Stat(fileName)
			if err != nil {
				b.Fatal(err)
			}
			b.ReportMetric(float64(stat.Size()), "archive-B")
		})
	}
}
