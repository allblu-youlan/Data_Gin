package data_svc

import (
	"archive/zip"
	"compress/flate"
	"context"
	"encoding/binary"
	"fmt"
	"io"
	"math"
	"os"

	"github.com/xuri/excelize/v2"
)

// Each workbook entry is compressed straight to disk. Excelize's default ZIP
// writer retains the entire compressed archive in a bytes.Buffer even when
// the sheets themselves were produced with StreamWriter.
func writeOracleExcelArchive(ctx context.Context, workbook *excelize.File, output *os.File) error {
	// Level 2 favors throughput on large worksheet XML while retaining compression.
	// A ZIP writer closes each entry before opening the next, so its deflater
	// can be reused across sheets and the smaller workbook metadata entries.
	compressor, err := flate.NewWriter(io.Discard, 2)
	if err != nil {
		return err
	}
	workbook.Path = output.Name()
	workbook.SetZipWriter(func(io.Writer) excelize.ZipWriter {
		archive := zip.NewWriter(output)
		archive.RegisterCompressor(zip.Deflate, func(w io.Writer) (io.WriteCloser, error) {
			compressor.Reset(w)
			return compressor, nil
		})
		return &oracleExcelZipWriter{Writer: archive, ctx: ctx}
	})
	if err := workbook.Write(io.Discard); err != nil {
		return err
	}
	if err := ctx.Err(); err != nil {
		return err
	}
	return fixOracleExcelZip64Headers(output)
}

type oracleExcelZipWriter struct {
	*zip.Writer
	ctx context.Context
}

func (archive *oracleExcelZipWriter) Create(name string) (io.Writer, error) {
	entry, err := archive.Writer.Create(name)
	if err != nil {
		return nil, err
	}
	return oracleExcelEntryWriter{writer: entry, ctx: archive.ctx}, nil
}

type oracleExcelEntryWriter struct {
	writer io.Writer
	ctx    context.Context
}

func (entry oracleExcelEntryWriter) Write(data []byte) (int, error) {
	if err := entry.ctx.Err(); err != nil {
		return 0, err
	}
	return entry.writer.Write(data)
}

// archive/zip only discovers ZIP64 sizes after writing the data. It upgrades the
// central directory to version 45, but Excel also requires the same version in
// the local header. Locate entries via the directory, never scan payload bytes.
func fixOracleExcelZip64Headers(output *os.File) error {
	stat, err := output.Stat()
	if err != nil {
		return err
	}
	archive, err := zip.NewReader(output, stat.Size())
	if err != nil {
		return err
	}
	for _, entry := range archive.File {
		if entry.UncompressedSize64 < math.MaxUint32 && entry.CompressedSize64 < math.MaxUint32 {
			continue
		}
		dataOffset, err := entry.DataOffset()
		if err != nil {
			return err
		}
		// We create every entry with zip.Writer.Create(name), which writes a
		// 30-byte local header followed by the name and no local extra field.
		offset := dataOffset - int64(30+len(entry.Name))
		var header [30]byte
		if _, err := output.ReadAt(header[:], offset); err != nil {
			return err
		}
		if binary.LittleEndian.Uint32(header[:4]) != 0x04034b50 ||
			int(binary.LittleEndian.Uint16(header[26:28])) != len(entry.Name) ||
			binary.LittleEndian.Uint16(header[28:30]) != 0 {
			return fmt.Errorf("Oracle 导出 ZIP64 文件头无效: %s", entry.Name)
		}
		if _, err := output.WriteAt([]byte{45, 0}, offset+4); err != nil {
			return err
		}
	}
	return nil
}
