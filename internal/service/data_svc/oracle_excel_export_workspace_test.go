package data_svc

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"testing"
	"time"
)

func TestOracleExportRetryPreservesActiveWorkspace(t *testing.T) {
	root := t.TempDir()
	jobDir := filepath.Join(root, "jobs", "241")
	first, err := openOracleExportDirectory(t.Context(), jobDir)
	if err != nil {
		t.Fatal(err)
	}
	if !first.exclusive {
		first.Close()
		t.Skip("filesystem uses isolated attempt directories")
	}
	scratch, err := first.prepareAttempt()
	if err != nil {
		t.Fatal(err)
	}
	old := filepath.Join(scratch, "excelize-previous")
	final := filepath.Join(jobDir, "result.xlsx")
	for _, p := range []string{old, final} {
		if err := os.WriteFile(p, []byte("keep"), 0600); err != nil {
			t.Fatal(err)
		}
	}
	ctx, cancel := context.WithTimeout(t.Context(), 30*time.Millisecond)
	defer cancel()
	second, err := openOracleExportDirectory(ctx, jobDir)
	if err == nil {
		second.Close()
		t.Fatal("concurrent claimant acquired a live workspace")
	}
	if !errors.Is(err, context.DeadlineExceeded) {
		t.Fatal(err)
	}
	if _, err := os.Stat(old); err != nil {
		t.Fatal("active file lost", err)
	}
	// The kernel releases the lock on process death; its temp files remain.
	if err := first.Close(); err != nil {
		t.Fatal(err)
	}
	retry, err := openOracleExportDirectory(t.Context(), jobDir)
	if err != nil {
		t.Fatal(err)
	}
	defer retry.Close()
	if _, err = retry.prepareAttempt(); err != nil {
		t.Fatal(err)
	}
	if _, err = os.Stat(old); !errors.Is(err, os.ErrNotExist) {
		t.Fatal("stale file survived", err)
	}
	if b, err := os.ReadFile(final); err != nil || string(b) != "keep" {
		t.Fatal("existing result changed", err)
	}
}

func TestOracleExportWorkspaceRejectsLinkedJobDirectory(t *testing.T) {
	root := t.TempDir()
	outside := t.TempDir()
	jobDir := filepath.Join(root, "241")
	if err := os.Symlink(outside, jobDir); err != nil {
		t.Skip(err)
	}
	if d, err := openOracleExportDirectory(t.Context(), jobDir); err == nil {
		d.Close()
		t.Fatal("followed linked job directory")
	}
}

func TestOracleExportWithoutDirectoryLockIsolatesAttempts(t *testing.T) {
	dir, err := os.Open(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	defer dir.Close()
	jobDir := oracleExportDirectory{File: dir}
	first, err := jobDir.prepareAttempt()
	if err != nil {
		t.Fatal(err)
	}
	second, err := jobDir.prepareAttempt()
	if err != nil {
		t.Fatal(err)
	}
	if first == second {
		t.Fatal("attempt directories overlap")
	}
	if _, err := os.Stat(first); err != nil {
		t.Fatal("another attempt was removed", err)
	}
}
