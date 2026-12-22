package apidoc

import (
	"bytes"
	"encoding/json"

	"gin-biz-web-api/internal/reportoracle"
)

// ConfigurableSource adds optional source fields that are deliberately absent
// from the public default response. The editor can enable them on publication.
func ConfigurableSource(source Operation) Operation {
	if source.ID != "tmall-orders-realtime" {
		return source
	}
	// Own the tree before adding capabilities; the public catalog stays unchanged.
	raw, _ := json.Marshal(source)
	var result Operation
	_ = json.Unmarshal(raw, &result)
	items := findConfigurableItems(result.ResponseFields)
	if items == nil {
		return source
	}
	byName := map[string]Field{}
	for _, field := range items.Children {
		byName[field.Name] = field
	}
	var example map[string]any
	decoder := json.NewDecoder(bytes.NewReader(result.ResponseExample))
	decoder.UseNumber()
	_ = decoder.Decode(&example)
	data, _ := example["data"].(map[string]any)
	rows, _ := data["items"].([]any)
	items.Children = nil
	for _, column := range reportoracle.TmallColumns(reportoracle.TmallOrders) {
		field, exists := byName[column.Name]
		if !exists {
			kind := "string"
			var value any = ""
			if column.DataType == "NUMBER" {
				kind, value = "number", 0
			}
			field = Field{Name: column.Name, Type: kind, Required: true, Description: column.Comment + "；默认不返回，可在接口配置中启用。", DefaultHidden: true}
			for _, row := range rows {
				if object, ok := row.(map[string]any); ok {
					object[column.Name] = value
				}
			}
		}
		items.Children = append(items.Children, field)
	}
	result.ResponseExample, _ = json.Marshal(example)
	result.ResponseExampleText = exactExampleText(result.ResponseExample)
	return result
}

func findConfigurableItems(fields []Field) *Field {
	for i := range fields {
		if fields[i].Name == "data" {
			for j := range fields[i].Children {
				if fields[i].Children[j].Name == "items" {
					return &fields[i].Children[j]
				}
			}
		}
	}
	return nil
}
