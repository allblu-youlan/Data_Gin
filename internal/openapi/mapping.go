package openapi

import (
	"fmt"

	"gin-biz-web-api/internal/apidoc"
)

// MapRequest accepts the public field names and restores the source names.
func (c Contract) MapRequest(input map[string]any) (map[string]any, error) {
	return mapFields(input, c.Config.RequestFields, requestFields(c.Operation.RequestFields), true)
}

// MapResponse projects only the configured data tree and fixed response envelope.
// The caller forwards source error responses without invoking this mapper.
func (c Contract) MapResponse(input map[string]any) (map[string]any, error) {
	data, ok := input["data"].(map[string]any)
	if !ok {
		return nil, fmt.Errorf("来源响应 data 必须为对象")
	}
	mapped, err := mapFields(data, c.Config.ResponseFields, dataField(c.Operation.ResponseFields).Children, false)
	if err != nil {
		return nil, err
	}
	result := map[string]any{"data": mapped}
	for _, name := range []string{"code", "msg"} {
		if value, exists := input[name]; exists {
			result[name] = value
		}
	}
	return result, nil
}

func mapFields(input map[string]any, configs []FieldConfig, fields []apidoc.Field, isRequest bool) (map[string]any, error) {
	byName := fieldIndex(fields)
	if isRequest {
		allowed := make(map[string]bool, len(fields))
		for _, config := range configs {
			if config.Enabled {
				allowed[config.Name] = true
			}
		}
		for name := range input {
			if !allowed[name] {
				return nil, fmt.Errorf("未知请求字段 %q", name)
			}
		}
	}
	result := make(map[string]any, len(fields))
	for _, config := range configs {
		if !config.Enabled {
			continue
		}
		field, exists := byName[config.Name]
		if !exists {
			return nil, fmt.Errorf("字段 %q 的契约缺失", config.Name)
		}
		inputName, outputName := config.Source, config.Name
		if isRequest {
			inputName, outputName = config.Name, config.Source
		}
		value, exists := input[inputName]
		if !exists {
			if isRequest && field.Required {
				return nil, fmt.Errorf("必填字段 %q 缺失", inputName)
			}
			continue
		}
		if value == nil {
			if isRequest && !field.Nullable {
				return nil, fmt.Errorf("字段 %q 不接受 null", inputName)
			}
			result[outputName] = nil
			continue
		}
		if len(field.Children) != 0 {
			mapped, err := mapComposite(value, config, field, isRequest)
			if err != nil {
				return nil, fmt.Errorf("%s: %w", inputName, err)
			}
			value = mapped
		}
		result[outputName] = value
	}
	return result, nil
}

func mapComposite(value any, config FieldConfig, field apidoc.Field, isRequest bool) (any, error) {
	if isArray(field.Type) {
		items, ok := value.([]any)
		if !ok {
			return nil, fmt.Errorf("必须为数组")
		}
		result := make([]any, 0, len(items))
		for index, item := range items {
			object, ok := item.(map[string]any)
			if !ok {
				return nil, fmt.Errorf("第 %d 项必须为对象", index+1)
			}
			mapped, err := mapFields(object, config.Children, field.Children, isRequest)
			if err != nil {
				return nil, fmt.Errorf("第 %d 项: %w", index+1, err)
			}
			result = append(result, mapped)
		}
		return result, nil
	}
	object, ok := value.(map[string]any)
	if !ok {
		return nil, fmt.Errorf("必须为对象")
	}
	return mapFields(object, config.Children, field.Children, isRequest)
}
