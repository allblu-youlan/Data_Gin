package data_svc

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"path/filepath"
	"strings"
)

var ErrExcelReferenceUpload = errors.New("请为跨文件匹配选择已上传完成的 .xlsx 或 .csv 参考文件")

// ExcelMatchReferenceInputMessage returns a message without paths or cell data.
func ExcelMatchReferenceInputMessage(err error) string {
	if errors.Is(err, ErrExcelReferenceUpload) {
		return ErrExcelReferenceUpload.Error()
	}
	var failure *excelFailureContextError
	if errors.As(err, &failure) {
		return failure.reason
	}
	return ""
}

func (s *ExcelMatchJobService) excelMatchReferencePath(config ExcelMatchConfig, uploadID string) (string, error) {
	if !config.requiresExcelReference() {
		return "", nil
	}
	if uploadID == "" {
		return "", ErrExcelReferenceUpload
	}
	_, path, err := s.requireCompletedReferenceUpload(uploadID)
	if err != nil {
		return "", fmt.Errorf("%w: %w", ErrExcelReferenceUpload, err)
	}
	return path, nil
}

func (s *ExcelMatchJobService) excelMatchJobLookup(ctx context.Context, config ExcelMatchConfig, workDir, referenceFile string) (ExcelMatchLookup, error) {
	base := databaseExcelMatchLookup{dao: s.jobDAO}
	if !config.requiresExcelReference() {
		return base, nil
	}
	ext := filepath.Ext(referenceFile)
	if filepath.Base(referenceFile) != referenceFile || (ext != ".xlsx" && ext != ".csv") {
		return nil, ErrExcelReferenceUpload
	}
	return newExcelReferenceLookup(ctx, config, filepath.Join(workDir, referenceFile), base)
}

type excelWorkflowReferenceSource struct {
	name   string
	source excelJobSource
}

func prepareExcelWorkflowReferences(config *ExcelWorkflowConfig, uploads map[string]string, resolve func(string) (excelJobSource, error)) ([]excelWorkflowReferenceSource, error) {
	var references []excelWorkflowReferenceSource
	names := make(map[string]string)
	used := make(map[string]bool)
	for index := range config.Steps {
		step := &config.Steps[index]
		step.ReferenceFile = ""
		if step.Operation != excelOperationExportMatch {
			continue
		}
		var match ExcelMatchConfig
		if err := json.Unmarshal(step.Config, &match); err != nil {
			return nil, err
		}
		if !match.requiresExcelReference() {
			continue
		}
		id := uploads[step.ID]
		if id == "" {
			return nil, fmt.Errorf("第 %d 步「%s」: %w", index+1, step.Name, ErrExcelReferenceUpload)
		}
		used[step.ID] = true
		name, exists := names[id]
		if !exists {
			source, err := resolve(id)
			if err != nil {
				return nil, fmt.Errorf("第 %d 步「%s」: %w: %w", index+1, step.Name, ErrExcelReferenceUpload, err)
			}
			name = fmt.Sprintf("reference_%03d%s", len(references)+1, strings.ToLower(filepath.Ext(source.fileName)))
			references = append(references, excelWorkflowReferenceSource{name: name, source: source})
			names[id] = name
		}
		step.ReferenceFile = name
	}
	if len(used) != len(uploads) {
		return nil, errors.New("参考文件只能关联到启用了跨文件匹配规则的步骤")
	}
	return references, nil
}
