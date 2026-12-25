package data_svc

import (
	"context"
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"reflect"
	"testing"
)

func TestExcelReferenceCSVUploadKeepsFormat(t *testing.T) {
	t.Setenv(excelTempRootEnvName, t.TempDir())
	ctx := context.Background()
	service := &ExcelMatchJobService{}
	session, err := service.CreateUploadSession(ctx, "商品对照.CSV", 1)
	if err != nil {
		t.Fatal(err)
	}

	content := []byte("编码,商品名\n001,衬衣\n")
	chunk := filepath.Join(excelUploadChunksDir(session.UploadID), excelUploadChunkName(0))
	if err := os.WriteFile(chunk, content, 0600); err != nil {
		t.Fatal(err)
	}
	if _, err := service.CompleteUpload(ctx, session.UploadID, 1); err != nil {
		t.Fatal(err)
	}
	if _, _, err := service.requireCompletedUpload(session.UploadID); err == nil {
		t.Fatal("accepted reference CSV as a primary Excel input")
	}

	_, path, err := service.requireCompletedReferenceUpload(session.UploadID)
	if err != nil {
		t.Fatal(err)
	}
	if filepath.Ext(path) != ".csv" {
		t.Fatalf("reference path = %q, want .csv extension", path)
	}
	got, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	if string(got) != string(content) {
		t.Fatalf("merged content = %q, want %q", got, content)
	}
}

func TestExcelWorkflowReferenceUploadIsIndependentOfPrimarySource(t *testing.T) {
	lookup := json.RawMessage(`{"steps":[{"matchMode":"excel_lookup"}]}`)
	config := ExcelWorkflowConfig{SourceFiles: []string{"source_001.xlsx"}, Steps: []ExcelWorkflowStep{
		{ID: "one", Operation: excelOperationExportMatch, Source: "upload", SourceFiles: []string{"source_001.xlsx"}, Config: lookup},
		{ID: "two", Operation: excelOperationExportMatch, Source: "previous", SourceStepID: "one", Config: lookup},
	}}
	resolve := func(id string) (excelJobSource, error) {
		if id != "lookup" {
			t.Fatalf("resolved unexpected upload %q", id)
		}
		return excelJobSource{fileName: "reference.CSV"}, nil
	}
	references, err := prepareExcelWorkflowReferences(&config, map[string]string{"one": "lookup", "two": "lookup"}, resolve)
	if err != nil {
		t.Fatal(err)
	}
	if len(references) != 1 || filepath.Ext(references[0].name) != ".csv" {
		t.Fatalf("reference snapshots = %+v", references)
	}
	if config.Steps[0].ReferenceFile != references[0].name || config.Steps[1].ReferenceFile != references[0].name {
		t.Fatalf("reference file binding = %+v", config.Steps)
	}
	if !reflect.DeepEqual(config.SourceFiles, []string{"source_001.xlsx"}) {
		t.Fatalf("primary source files changed = %v", config.SourceFiles)
	}

	if _, err := prepareExcelWorkflowReferences(&config, map[string]string{"one": "lookup"}, resolve); !errors.Is(err, ErrExcelReferenceUpload) {
		t.Fatalf("missing reference upload returned %v", err)
	}
}

func TestExcelUploadedHeadersAndCSVMatchPreview(t *testing.T) {
	t.Setenv(excelTempRootEnvName, t.TempDir())
	ctx := t.Context()
	service := &ExcelMatchJobService{}
	primary, err := service.CreateUploadSession(ctx, "主表.xlsx", 1)
	if err != nil {
		t.Fatal(err)
	}
	primaryChunk := filepath.Join(excelUploadChunksDir(primary.UploadID), excelUploadChunkName(0))
	file := saveExcelReferenceFixture(t, primaryChunk+".xlsx", "明细", [][]string{{" 商品编码 ", "渠道"}, {"001", "自营"}})
	if err := file.Close(); err != nil {
		t.Fatal(err)
	}
	if err := os.Rename(primaryChunk+".xlsx", primaryChunk); err != nil {
		t.Fatal(err)
	}
	if _, err := service.CompleteUpload(ctx, primary.UploadID, 1); err != nil {
		t.Fatal(err)
	}

	got, err := service.UploadedMatchHeaders(ctx, primary.UploadID, "明细")
	if err != nil {
		t.Fatal(err)
	}
	if want := []string{"商品编码", "渠道"}; !reflect.DeepEqual(got, want) {
		t.Fatalf("headers = %v, want %v", got, want)
	}

	reference, err := service.CreateUploadSession(ctx, "对照.csv", 1)
	if err != nil {
		t.Fatal(err)
	}
	referenceChunk := filepath.Join(excelUploadChunksDir(reference.UploadID), excelUploadChunkName(0))
	if err := os.WriteFile(referenceChunk, []byte("编号,名称\n001,衬衣\n"), 0600); err != nil {
		t.Fatal(err)
	}
	if _, err := service.CompleteUpload(ctx, reference.UploadID, 1); err != nil {
		t.Fatal(err)
	}

	const config = `{"sheetName":"明细","steps":[{"matchMode":"excel_lookup","matchExcelColumn":"商品编码","referenceMatchColumn":"编号","referenceValueColumn":"名称","outputColumnName":"商品名称"}]}`
	preview, err := service.PreviewUploaded(ctx, primary.UploadID, config, reference.UploadID)
	if err != nil {
		t.Fatal(err)
	}
	if len(preview.Samples) != 1 || preview.Samples[0].Values["商品名称"] != "衬衣" {
		t.Fatalf("reference preview = %+v", preview.Samples)
	}
}
