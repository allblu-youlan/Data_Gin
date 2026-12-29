package data_svc

import (
	"archive/zip"
	"bufio"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"os"
	"path/filepath"

	"github.com/xuri/excelize/v2"
)

// The cursor keeps the current snapshot open across volume boundaries. Rows
// already written are never skipped by rescanning a multi-million-row file.
type oracleExcelVolumeCursor struct {
	snapshots []oracleExcelSheetSnapshot
	nextSheet int
	source    *os.File
	decoder   *json.Decoder
	rowsLeft  int
}

func (cursor *oracleExcelVolumeCursor) closeSource() {
	if cursor.source != nil {
		_ = cursor.source.Close()
		cursor.source = nil
		cursor.decoder = nil
	}
}

func renderOracleExcelVolumes(ctx context.Context, snapshots []oracleExcelSheetSnapshot, workDir string, rowsPerVolume int, progress func(int) error) (string, int, error) {
	if len(snapshots) == 0 || len(snapshots) > oracleExcelMaxSheets || rowsPerVolume < 1 || rowsPerVolume > oracleExcelRowsPerSheet {
		return "", 0, fmt.Errorf("Oracle 分卷导出配置无效")
	}
	total := 0
	for _, snapshot := range snapshots {
		total += snapshot.Rows
	}
	partial, err := os.CreateTemp(workDir, ".oracle-volumes-*.zip")
	if err != nil {
		return "", total, err
	}
	defer func() {
		_ = partial.Close()
		_ = os.Remove(partial.Name())
	}()
	archive := zip.NewWriter(partial)
	cursor := oracleExcelVolumeCursor{snapshots: snapshots}
	defer cursor.closeSource()
	for volume := 1; cursor.nextSheet < len(snapshots); volume++ {
		if err := cursor.appendVolume(ctx, archive, workDir, volume, rowsPerVolume); err != nil {
			return "", total, err
		}
	}
	if err := archive.Close(); err != nil {
		return "", total, err
	}
	if err := fixOracleExcelZip64Headers(partial); err != nil {
		return "", total, err
	}
	if err := partial.Close(); err != nil {
		return "", total, err
	}
	if progress != nil {
		if err := progress(total); err != nil {
			return "", total, err
		}
	}
	if err := ctx.Err(); err != nil {
		return "", total, err
	}
	output := filepath.Join(workDir, "result.zip")
	if err := os.Rename(partial.Name(), output); err != nil {
		return "", total, err
	}
	return output, total, nil
}

func (cursor *oracleExcelVolumeCursor) appendVolume(ctx context.Context, archive *zip.Writer, workDir string, volume, capacity int) error {
	if err := ctx.Err(); err != nil {
		return err
	}
	book := excelize.NewFile(excelize.Options{TmpDir: workDir})
	defer book.Close()
	styles, err := newReportExportStyles(book, "")
	if err != nil {
		return err
	}
	for sheetCount := 0; cursor.nextSheet < len(cursor.snapshots); sheetCount++ {
		snapshot := cursor.snapshots[cursor.nextSheet]
		// A header-only sheet can follow the last data row of a full volume.
		if capacity == 0 && snapshot.Rows > 0 {
			break
		}
		if cursor.source == nil {
			cursor.source, err = os.Open(snapshot.Path)
			if err != nil {
				return err
			}
			cursor.decoder = json.NewDecoder(bufio.NewReaderSize(cursor.source, 64*1024))
			cursor.decoder.UseNumber()
			cursor.rowsLeft = snapshot.Rows
		}
		count := min(capacity, cursor.rowsLeft)
		if err := writeOracleExcelSheet(ctx, book, styles, snapshot.Sheet.SheetName, sheetCount == 0, snapshot, cursor.decoder, count); err != nil {
			return err
		}
		capacity -= count
		cursor.rowsLeft -= count
		if cursor.rowsLeft == 0 {
			cursor.closeSource()
			cursor.nextSheet++
		}
	}
	part, err := os.CreateTemp(workDir, ".oracle-volume-*.xlsx")
	if err != nil {
		return err
	}
	defer func() {
		_ = part.Close()
		_ = os.Remove(part.Name())
	}()
	if err := writeOracleExcelArchive(ctx, book, part); err != nil {
		return err
	}
	if _, err := part.Seek(0, io.SeekStart); err != nil {
		return err
	}
	entry, err := archive.CreateHeader(&zip.FileHeader{Name: fmt.Sprintf("part_%03d.xlsx", volume), Method: zip.Store})
	if err != nil {
		return err
	}
	_, err = io.Copy(oracleExcelEntryWriter{ctx: ctx, writer: entry}, part)
	return err
}
