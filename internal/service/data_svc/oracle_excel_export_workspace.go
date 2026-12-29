package data_svc

import (
	"context"
	"fmt"
	"os"
	"path/filepath"
)

type oracleExportDirectory struct {
	*os.File
	exclusive bool
}

// Hold the job directory open through the final upload/status update. Unlike a
// Redis lease, this filesystem lock also covers a worker finishing after lease loss.
func openOracleExportDirectory(ctx context.Context, jobDir string) (*oracleExportDirectory, error) {
	parent := filepath.Dir(jobDir)
	if err := os.MkdirAll(filepath.Dir(parent), 0700); err != nil {
		return nil, err
	}
	for _, dir := range []string{parent, jobDir} {
		if err := os.Mkdir(dir, 0700); err != nil && !os.IsExist(err) {
			return nil, err
		}
		info, err := os.Lstat(dir)
		if err != nil {
			return nil, err
		}
		if !info.IsDir() {
			return nil, fmt.Errorf("Oracle 导出目录不是独立目录: %s", dir)
		}
	}
	file, err := os.Open(jobDir)
	if err != nil {
		return nil, err
	}
	exclusive, err := lockOracleExportDirectory(ctx, file)
	if err != nil {
		file.Close()
		return nil, err
	}
	return &oracleExportDirectory{File: file, exclusive: exclusive}, nil
}

// Only the reserved scratch directory from this version can be reclaimed.
// Legacy excelize-tmp could contain unrelated users of the process-wide TMPDIR.
func (dir *oracleExportDirectory) prepareAttempt() (string, error) {
	if !dir.exclusive {
		return os.MkdirTemp(dir.Name(), ".oracle-export-attempt-")
	}
	scratch := filepath.Join(dir.Name(), ".oracle-export-work")
	if err := os.RemoveAll(scratch); err != nil {
		return "", err
	}
	if err := os.Mkdir(scratch, 0700); err != nil {
		return "", err
	}
	return scratch, nil
}
