package data_svc

import (
	"bytes"
	"mime/multipart"
	"net/http/httptest"
	"os"
	"path/filepath"
	"sync"
	"testing"
)

func TestExcelUploadMergesOutOfOrderChunksAndPreservesCompletedRetries(t *testing.T) {
	t.Setenv(excelTempRootEnvName, t.TempDir())
	service := &ExcelMatchJobService{}
	ctx := t.Context()
	session, err := service.CreateUploadSession(ctx, "source.xlsx", 3)
	if err != nil {
		t.Fatal(err)
	}
	if session.ChunkConcurrency != 3 {
		t.Fatalf("chunk concurrency = %d, want 3", session.ChunkConcurrency)
	}
	uploadID := session.UploadID
	mergedPath := filepath.Join(excelUploadDir(uploadID), excelUploadMergedFile)
	first := testExcelUploadChunk(t, "first", 1024)
	last := testExcelUploadChunk(t, "last", 1024)
	var uploads sync.WaitGroup
	start := make(chan struct{})
	for index, header := range map[int]*multipart.FileHeader{2: last, 0: first} {
		uploads.Add(1)
		go func() {
			defer uploads.Done()
			<-start
			if _, err := service.SaveUploadChunk(ctx, uploadID, index, 3, header); err != nil {
				t.Errorf("save chunk %d: %v", index, err)
			}
		}()
	}
	close(start)
	uploads.Wait()
	if _, err := service.CompleteUpload(ctx, uploadID, 3); err == nil {
		t.Fatal("merged an upload while its middle chunk was missing")
	}
	if _, err := os.Stat(mergedPath); !os.IsNotExist(err) {
		t.Fatalf("incomplete merge published a source file: %v", err)
	}

	middle := testExcelUploadChunk(t, "-middle-", 1024)
	progress, err := service.SaveUploadChunk(ctx, uploadID, 1, 3, middle)
	if err != nil {
		t.Fatal(err)
	}
	if progress.UploadedChunks != 3 || progress.Complete {
		t.Fatalf("unexpected upload progress: %+v", progress)
	}
	completed, err := service.CompleteUpload(ctx, uploadID, 3)
	if err != nil || !completed.Complete {
		t.Fatalf("complete upload = %+v, %v", completed, err)
	}

	replacement := testExcelUploadChunk(t, "different", 1024)
	retry, err := service.SaveUploadChunk(ctx, uploadID, 1, 3, replacement)
	if err != nil || !retry.Complete || retry.UploadedChunks != 3 {
		t.Fatalf("retry chunk = %+v, %v", retry, err)
	}
	if _, err := service.CompleteUpload(ctx, uploadID, 3); err != nil {
		t.Fatal(err)
	}
	assertExcelUploadBytes(t, filepath.Join(excelUploadChunksDir(uploadID), excelUploadChunkName(1)), "-middle-")
	assertExcelUploadBytes(t, mergedPath, "first-middle-last")
}

func TestExcelUploadShortReadDoesNotReplaceSavedChunk(t *testing.T) {
	t.Setenv(excelTempRootEnvName, t.TempDir())
	multipartDir := t.TempDir()
	t.Setenv("TMPDIR", multipartDir)
	t.Setenv("TMP", multipartDir)
	t.Setenv("TEMP", multipartDir)

	service := &ExcelMatchJobService{}
	ctx := t.Context()
	session, err := service.CreateUploadSession(ctx, "source.xlsx", 1)
	if err != nil {
		t.Fatal(err)
	}
	original := testExcelUploadChunk(t, "original", 1024)
	if _, err := service.SaveUploadChunk(ctx, session.UploadID, 0, 1, original); err != nil {
		t.Fatal(err)
	}
	retry := testExcelUploadChunk(t, "new data", 0)
	spooledFiles, err := filepath.Glob(filepath.Join(multipartDir, "multipart-*"))
	if err != nil || len(spooledFiles) != 1 {
		t.Fatalf("multipart temporary files = %v, %v", spooledFiles, err)
	}
	if err := os.Truncate(spooledFiles[0], 2); err != nil {
		t.Fatal(err)
	}
	if _, err := service.SaveUploadChunk(ctx, session.UploadID, 0, 1, retry); err == nil {
		t.Fatal("accepted a partially readable chunk")
	}
	assertExcelUploadBytes(t, filepath.Join(excelUploadChunksDir(session.UploadID), excelUploadChunkName(0)), "original")
}

func testExcelUploadChunk(t *testing.T, content string, memoryLimit int64) *multipart.FileHeader {
	t.Helper()
	var body bytes.Buffer
	writer := multipart.NewWriter(&body)
	part, err := writer.CreateFormFile("chunk", "part")
	if err != nil {
		t.Fatal(err)
	}
	if _, err := part.Write([]byte(content)); err != nil {
		t.Fatal(err)
	}
	if err := writer.Close(); err != nil {
		t.Fatal(err)
	}
	request := httptest.NewRequest("POST", "/chunks", &body)
	request.Header.Set("Content-Type", writer.FormDataContentType())
	if err := request.ParseMultipartForm(memoryLimit); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = request.MultipartForm.RemoveAll() })
	return request.MultipartForm.File["chunk"][0]
}

func assertExcelUploadBytes(t *testing.T, path, want string) {
	t.Helper()
	got, err := os.ReadFile(path)
	if err != nil || string(got) != want {
		t.Fatalf("upload bytes = %q, %v, want %q", got, err, want)
	}
}
