// Package openapi compiles configurable views of reviewed API contracts.
package openapi

import (
	"bytes"
	"encoding/json"
	"fmt"
	"regexp"
	"strings"

	"gin-biz-web-api/internal/apidoc"
)

type FieldConfig struct {
	SourceDescription string        `json:"sourceDescription,omitempty"`
	Type              string        `json:"type,omitempty"`
	Required          bool          `json:"required,omitempty"`
	Source            string        `json:"source"`
	Name              string        `json:"name"`
	Description       string        `json:"description"`
	SemanticCode      string        `json:"semanticCode,omitempty"`
	Enabled           bool          `json:"enabled"`
	Children          []FieldConfig `json:"children,omitempty"`
}

type Config struct {
	SourceID       string        `json:"sourceId"`
	Title          string        `json:"title"`
	Description    string        `json:"description"`
	RequestFields  []FieldConfig `json:"requestFields"`
	ResponseFields []FieldConfig `json:"responseFields"`
}

type SemanticField struct {
	Code        string `json:"code"`
	Name        string `json:"name"`
	Description string `json:"description"`
}

// Contract is self-contained and remains usable after a JSON round trip.
// The caller assigns Operation.ID and Operation.Path to the published route.
type Contract struct {
	Config    Config           `json:"config"`
	Operation apidoc.Operation `json:"operation"`
}

var fieldName = regexp.MustCompile(`^[A-Za-z_][A-Za-z0-9_]*$`)

// DefaultConfig selects every documented business field, excluding headers.
func DefaultConfig(source apidoc.Operation) Config {
	return Config{
		SourceID: source.ID, Title: source.Title, Description: source.Description,
		RequestFields:  defaultFields(requestFields(source.RequestFields)),
		ResponseFields: defaultFields(dataField(source.ResponseFields).Children),
	}
}

func defaultFields(fields []apidoc.Field) []FieldConfig {
	result := make([]FieldConfig, 0, len(fields))
	for _, field := range fields {
		result = append(result, FieldConfig{
			Source: field.Name, Name: field.Name, Enabled: !field.DefaultHidden, Children: defaultFields(field.Children),
			Type: field.Type, Required: field.Required,
			SourceDescription: field.Description,
		})
	}
	return result
}

func requestFields(fields []apidoc.Field) []apidoc.Field {
	result := make([]apidoc.Field, 0, len(fields))
	for _, field := range fields {
		if field.Location == "body" || field.Location == "query" || field.Location == "" {
			result = append(result, field)
		}
	}
	return result
}

func dataField(fields []apidoc.Field) apidoc.Field {
	for _, field := range fields {
		if field.Name == "data" {
			return field
		}
	}
	return apidoc.Field{}
}

// Compile validates field selection and derives schemas and examples from it.
func Compile(config Config, source apidoc.Operation, semantics map[string]SemanticField) (Contract, error) {
	if config.SourceID != source.ID || source.ID == "" {
		return Contract{}, fmt.Errorf("来源接口不匹配")
	}
	compiler := fieldCompiler{semantics: semantics}
	requestConfig, request, err := compiler.compile(config.RequestFields, requestFields(source.RequestFields), true)
	if err != nil {
		return Contract{}, fmt.Errorf("请求字段: %w", err)
	}
	responseConfig, response, err := compiler.compile(config.ResponseFields, dataField(source.ResponseFields).Children, false)
	if err != nil {
		return Contract{}, fmt.Errorf("响应字段: %w", err)
	}
	if len(response) == 0 {
		return Contract{}, fmt.Errorf("请至少选择一个响应字段")
	}
	config.RequestFields = requestConfig
	config.ResponseFields = responseConfig
	config.Title = strings.TrimSpace(config.Title)
	if config.Title == "" {
		config.Title = source.Title
	}
	config.Description = strings.TrimSpace(config.Description)
	operation := source
	operation.ID, operation.Path = "", ""
	operation.Title, operation.Description = config.Title, config.Description
	operation.RequestFields = make([]apidoc.Field, 0, len(source.RequestFields))
	for _, field := range source.RequestFields {
		if field.Location == "header" {
			if isCredential(field.Name) {
				field.Example = "<OPEN_API_TOKEN>"
			}
			operation.RequestFields = append(operation.RequestFields, field)
		}
	}
	operation.RequestFields = append(operation.RequestFields, request...)
	operation.ResponseFields = make([]apidoc.Field, 0, 3)
	for _, field := range source.ResponseFields {
		if field.Name == "code" || field.Name == "msg" || field.Name == "data" {
			if field.Name == "data" {
				field.Children = response
				field.Example = nil
			}
			operation.ResponseFields = append(operation.ResponseFields, field)
		}
	}
	// Source notes can contain obsolete field names, routes and example payloads.
	operation.Notes = []apidoc.Note{{Title: "调用约定", Body: "按字段表传参；未配置字段不可传入，响应仅包含已选字段。凭证使用请求头 token。"}}
	contract := Contract{Config: config, Operation: operation}
	requestExample := exampleObject(decodeExample(source.RequestExample), config.RequestFields, request)
	responseExample := map[string]any{"code": 0, "msg": "请求成功", "data": map[string]any{}}
	if original := decodeExample(source.ResponseExample); original != nil {
		if value, ok := original["code"]; ok {
			responseExample["code"] = value
		}
		if value, ok := original["msg"]; ok {
			responseExample["msg"] = value
		}
		data, _ := original["data"].(map[string]any)
		responseExample["data"] = exampleObject(data, config.ResponseFields, response)
	} else {
		responseExample["data"] = exampleObject(nil, config.ResponseFields, response)
	}
	contract.Operation.RequestExample, err = json.Marshal(requestExample)
	if err != nil {
		return Contract{}, fmt.Errorf("生成请求示例: %w", err)
	}
	contract.Operation.ResponseExample, err = json.Marshal(responseExample)
	if err != nil {
		return Contract{}, fmt.Errorf("生成响应示例: %w", err)
	}
	contract.Operation.RequestExampleText = exampleText(contract.Operation.RequestExample)
	contract.Operation.ResponseExampleText = exampleText(contract.Operation.ResponseExample)
	return contract, nil
}

type fieldCompiler struct {
	semantics map[string]SemanticField
}

func (c fieldCompiler) compile(configs []FieldConfig, fields []apidoc.Field, isRequest bool) ([]FieldConfig, []apidoc.Field, error) {
	sources := make(map[string]apidoc.Field, len(fields))
	for _, field := range fields {
		sources[field.Name] = field
	}
	seenSources, seenNames := map[string]bool{}, map[string]bool{}
	normalized := make([]FieldConfig, 0, len(configs))
	compiled := make([]apidoc.Field, 0, len(configs))
	for _, config := range configs {
		field, ok := sources[config.Source]
		if !ok {
			return nil, nil, fmt.Errorf("来源字段 %q 不存在", config.Source)
		}
		config.Type, config.Required = field.Type, field.Required
		config.SourceDescription = field.Description
		if seenSources[config.Source] {
			return nil, nil, fmt.Errorf("来源字段 %q 重复", config.Source)
		}
		seenSources[config.Source] = true
		semantic, ok := c.semantics[config.SemanticCode]
		if config.SemanticCode != "" && !ok {
			return nil, nil, fmt.Errorf("统一语义 %q 不存在", config.SemanticCode)
		}
		config.Name = strings.TrimSpace(config.Name)
		if config.Name == "" {
			config.Name = strings.TrimSpace(semantic.Name)
		}
		if config.Name == "" {
			config.Name = field.Name
		}
		if !fieldName.MatchString(config.Name) {
			return nil, nil, fmt.Errorf("字段名 %q 只能使用字母、数字和下划线且不能以数字开头", config.Name)
		}
		if !config.Enabled {
			if isRequest && field.Required {
				return nil, nil, fmt.Errorf("必填字段 %q 不能隐藏", config.Source)
			}
			normalized = append(normalized, config)
			continue
		}
		if seenNames[config.Name] {
			return nil, nil, fmt.Errorf("字段名 %q 重复", config.Name)
		}
		seenNames[config.Name] = true
		field.Name = config.Name
		field.DefaultHidden = false
		localDescription := strings.TrimSpace(config.Description)
		if config.SemanticCode != "" {
			field.Description = strings.TrimSpace(semantic.Description)
			if localDescription != "" {
				if field.Description != "" {
					field.Description += "\n"
				}
				field.Description += localDescription
			}
		} else if localDescription != "" {
			field.Description = localDescription
		}
		if len(field.Children) != 0 {
			childrenConfig, children, err := c.compile(config.Children, field.Children, isRequest)
			if err != nil {
				return nil, nil, fmt.Errorf("%s: %w", config.Source, err)
			}
			if len(children) == 0 {
				return nil, nil, fmt.Errorf("字段 %q 至少选择一个子字段", config.Source)
			}
			config.Children, field.Children = childrenConfig, children
			field.Example = nil
		} else if len(config.Children) != 0 {
			return nil, nil, fmt.Errorf("字段 %q 没有可配置子字段", config.Source)
		}
		if isCredential(config.Source) {
			field.Example = "<OPEN_API_TOKEN>"
		}
		normalized = append(normalized, config)
		compiled = append(compiled, field)
	}
	if isRequest {
		for _, field := range fields {
			if field.Required && !seenSources[field.Name] {
				return nil, nil, fmt.Errorf("必填字段 %q 不能省略", field.Name)
			}
		}
	}
	return normalized, compiled, nil
}

func isArray(typeName string) bool {
	typeName = strings.TrimSpace(typeName)
	return strings.HasSuffix(typeName, "[]") || strings.HasPrefix(typeName, "array<") || typeName == "array"
}

func isCredential(name string) bool {
	name = strings.ToLower(strings.ReplaceAll(name, "_", ""))
	return strings.Contains(name, "token") || strings.Contains(name, "password") || name == "authorization" || name == "apikey" || name == "secret"
}

func decodeExample(raw json.RawMessage) map[string]any {
	var value map[string]any
	decoder := json.NewDecoder(bytes.NewReader(raw))
	decoder.UseNumber()
	if decoder.Decode(&value) != nil {
		return nil
	}
	return value
}

func exampleText(raw json.RawMessage) string {
	var text bytes.Buffer
	if json.Indent(&text, raw, "", "  ") != nil {
		return ""
	}
	return text.String()
}

func typeVariants(typeName string) []string {
	return strings.FieldsFunc(typeName, func(char rune) bool { return char == '/' || char == '|' })
}

func exampleObject(original map[string]any, configs []FieldConfig, fields []apidoc.Field) map[string]any {
	result := make(map[string]any, len(fields))
	byName := fieldIndex(fields)
	for _, config := range configs {
		if !config.Enabled {
			continue
		}
		field := byName[config.Name]
		value, exists := original[config.Source]
		if original != nil && !exists && !field.Required && field.Example == nil {
			continue
		}
		if !exists {
			value = field.Example
		}
		if isCredential(config.Source) {
			value = "<OPEN_API_TOKEN>"
		}
		if exists && value == nil && field.Nullable {
			result[config.Name] = nil
			continue
		}
		if len(field.Children) != 0 {
			if isArray(field.Type) {
				items, ok := value.([]any)
				if !ok {
					items = []any{map[string]any{}}
				}
				mapped := make([]any, 0, len(items))
				for _, item := range items {
					object, _ := item.(map[string]any)
					mapped = append(mapped, exampleObject(object, config.Children, field.Children))
				}
				value = mapped
			} else {
				object, _ := value.(map[string]any)
				value = exampleObject(object, config.Children, field.Children)
			}
		} else if value == nil {
			value = scalarExample(field.Type)
		}
		result[config.Name] = value
	}
	return result
}

func scalarExample(typeName string) any {
	if isArray(typeName) {
		return []any{}
	}
	switch {
	case strings.HasPrefix(typeName, "integer"), strings.HasPrefix(typeName, "number"):
		return 0
	case strings.HasPrefix(typeName, "boolean"):
		return false
	case strings.HasPrefix(typeName, "object"):
		return map[string]any{}
	default:
		return "示例"
	}
}

func fieldIndex(fields []apidoc.Field) map[string]apidoc.Field {
	result := make(map[string]apidoc.Field, len(fields))
	for _, field := range fields {
		result[field.Name] = field
	}
	return result
}
