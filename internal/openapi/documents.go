package openapi

import (
	"archive/zip"
	"bytes"
	"encoding/json"
	"encoding/xml"
	"fmt"
	"net/url"
	"strconv"
	"strings"

	"gin-biz-web-api/internal/apidoc"
)

// BuildDocuments generates a Word document and an OpenAPI 3.0 JSON document
// from the exact contract used at runtime, without network or database access.
func BuildDocuments(operation apidoc.Operation) (word []byte, openAPI []byte, err error) {
	if operation.ID == "" || !strings.HasPrefix(operation.Path, "/") {
		return nil, nil, fmt.Errorf("请先为接口设置发布标识和请求路径")
	}
	method := strings.ToLower(operation.Method)
	switch method {
	case "get", "post", "put", "patch", "delete", "head", "options", "trace":
	default:
		return nil, nil, fmt.Errorf("不支持的请求方法 %q", operation.Method)
	}
	operation.RequestFields = documentFields(operation.RequestFields)
	operation.ResponseFields = documentFields(operation.ResponseFields)
	request := exampleObject(decodeExample(operation.RequestExample), defaultFields(requestFields(operation.RequestFields)), requestFields(operation.RequestFields))
	response := exampleObject(decodeExample(operation.ResponseExample), defaultFields(operation.ResponseFields), operation.ResponseFields)
	operation.RequestExample, err = json.MarshalIndent(request, "", "  ")
	if err != nil {
		return nil, nil, fmt.Errorf("编码请求示例: %w", err)
	}
	operation.ResponseExample, err = json.MarshalIndent(response, "", "  ")
	if err != nil {
		return nil, nil, fmt.Errorf("编码响应示例: %w", err)
	}
	spec := buildOpenAPI(operation, request, response)
	openAPI, err = json.MarshalIndent(spec, "", "  ")
	if err != nil {
		return nil, nil, fmt.Errorf("编码 OpenAPI: %w", err)
	}
	word, err = buildWord(operation, request)
	if err != nil {
		return nil, nil, err
	}
	return word, openAPI, nil
}

func documentFields(fields []apidoc.Field) []apidoc.Field {
	result := make([]apidoc.Field, 0, len(fields))
	for _, field := range fields {
		field.Children = documentFields(field.Children)
		if len(field.Children) != 0 {
			field.Example = nil
		}
		if isCredential(field.Name) {
			field.Example = "<OPEN_API_TOKEN>"
		}
		result = append(result, field)
	}
	return result
}

func buildOpenAPI(operation apidoc.Operation, request, response map[string]any) map[string]any {
	version := "1.0.0"
	if operation.ReleaseVersion > 0 {
		version = strconv.FormatUint(operation.ReleaseVersion, 10)
	}
	parameters := []any{}
	bodyFields := []apidoc.Field{}
	bodyExample := map[string]any{}
	for _, field := range operation.RequestFields {
		switch field.Location {
		case "header":
			if strings.EqualFold(field.Name, "token") || strings.EqualFold(field.Name, "Content-Type") {
				continue
			}
		case "query", "path":
		default:
			bodyFields = append(bodyFields, field)
			if value, exists := request[field.Name]; exists {
				bodyExample[field.Name] = value
			}
			continue
		}
		parameter := map[string]any{
			"name": field.Name, "in": field.Location, "required": field.Required || field.Location == "path",
			"description": field.Description, "schema": fieldSchema(field),
		}
		if example, ok := request[field.Name]; ok {
			parameter["example"] = example
		}
		parameters = append(parameters, parameter)
	}
	responses := map[string]any{
		"200": map[string]any{
			"description": "请求成功，业务状态以 code 为准",
			"content":     map[string]any{"application/json": map[string]any{"schema": objectSchema(operation.ResponseFields), "example": response}},
		},
	}
	for _, apiError := range operation.Errors {
		if apiError.Status < 400 || apiError.Status > 599 {
			continue
		}
		status := strconv.Itoa(apiError.Status)
		responses[status] = map[string]any{
			"description": apiError.Description,
			"content": map[string]any{"application/json": map[string]any{"schema": map[string]any{
				"type": "object", "properties": map[string]any{
					"code": map[string]any{"type": "integer"}, "msg": map[string]any{"type": "string"},
					"data": map[string]any{"type": "object"},
				},
			}}},
		}
	}
	definition := map[string]any{
		"operationId": operation.ID, "summary": operation.Title, "description": operation.Description,
		"parameters": parameters, "responses": responses,
		"security":       []any{map[string]any{"openApiToken": []string{}}},
		"x-curl-example": curlExample(operation, request),
	}
	if len(bodyFields) != 0 {
		hasRequired := false
		for _, field := range bodyFields {
			hasRequired = hasRequired || field.Required
		}
		definition["requestBody"] = map[string]any{
			"required": hasRequired,
			"content":  map[string]any{"application/json": map[string]any{"schema": objectSchema(bodyFields), "example": bodyExample}},
		}
	}
	return map[string]any{
		"openapi":       "3.0.3",
		"info":          map[string]any{"title": operation.Title, "version": version, "description": operation.Description},
		"x-api-release": operation.ReleaseVersion,
		"paths":         map[string]any{openAPIPath(operation.Path): map[string]any{strings.ToLower(operation.Method): definition}},
		"components": map[string]any{"securitySchemes": map[string]any{
			"openApiToken": map[string]any{"type": "apiKey", "in": "header", "name": "token", "description": "开放接口凭证，不加 Bearer 前缀"},
		}},
	}
}

func openAPIPath(path string) string {
	parts := strings.Split(path, "/")
	for index, part := range parts {
		if strings.HasPrefix(part, ":") {
			parts[index] = "{" + strings.TrimPrefix(part, ":") + "}"
		}
	}
	return strings.Join(parts, "/")
}

func objectSchema(fields []apidoc.Field) map[string]any {
	properties := make(map[string]any, len(fields))
	required := []string{}
	for _, field := range fields {
		properties[field.Name] = fieldSchema(field)
		if field.Required {
			required = append(required, field.Name)
		}
	}
	result := map[string]any{"type": "object", "properties": properties, "additionalProperties": false}
	if len(required) != 0 {
		result["required"] = required
	}
	return result
}

func fieldSchema(field apidoc.Field) map[string]any {
	result := typeSchema(field.Type, field.Children)
	if field.Description != "" {
		result["description"] = field.Description
	}
	if field.Nullable {
		result["nullable"] = true
	}
	if field.Example != nil {
		result["example"] = field.Example
	}
	return result
}

func typeSchema(typeName string, children []apidoc.Field) map[string]any {
	typeName = strings.TrimSpace(typeName)
	if isArray(typeName) {
		itemType := strings.TrimSuffix(typeName, "[]")
		if strings.HasPrefix(typeName, "array<") {
			itemType = strings.TrimSuffix(strings.TrimPrefix(typeName, "array<"), ">")
		}
		if typeName == "array" {
			itemType = "string"
		}
		return map[string]any{"type": "array", "items": typeSchema(itemType, children)}
	}
	if strings.Contains(typeName, " / ") {
		variants := []any{}
		isNullable := false
		for _, item := range strings.Split(typeName, " / ") {
			if strings.TrimSpace(item) == "null" {
				isNullable = true
				continue
			}
			variants = append(variants, typeSchema(item, children))
		}
		result := map[string]any{"oneOf": variants}
		if len(variants) == 1 {
			result = variants[0].(map[string]any)
		}
		if isNullable {
			result["nullable"] = true
		}
		return result
	}
	if len(children) != 0 || typeName == "object" {
		return objectSchema(children)
	}
	switch typeName {
	case "integer", "number", "string", "boolean":
		return map[string]any{"type": typeName}
	case "integer(int64)":
		return map[string]any{"type": "integer", "format": "int64"}
	default:
		return map[string]any{"type": "string"}
	}
}

func curlExample(operation apidoc.Operation, request map[string]any) string {
	query := url.Values{}
	body := map[string]any{}
	for _, field := range requestFields(operation.RequestFields) {
		value, ok := request[field.Name]
		if !ok {
			continue
		}
		if field.Location == "query" {
			switch value := value.(type) {
			case []any:
				for _, item := range value {
					query.Add(field.Name, fmt.Sprint(item))
				}
			default:
				query.Set(field.Name, fmt.Sprint(value))
			}
			continue
		}
		body[field.Name] = value
	}
	path := operation.Path
	if encoded := query.Encode(); encoded != "" {
		path += "?" + encoded
	}
	command := "curl -X " + strings.ToUpper(operation.Method) + " \"${BASE_URL}\"" + shellQuote(path) +
		" \\\n  -H 'token: <OPEN_API_TOKEN>' \\\n  -H 'Content-Type: application/json'"
	if len(body) != 0 || strings.EqualFold(operation.Method, "POST") {
		encoded, _ := json.Marshal(body)
		command += " \\\n  --data-raw " + shellQuote(string(encoded))
	}
	return command
}

func shellQuote(value string) string { return "'" + strings.ReplaceAll(value, "'", "'\"'\"'") + "'" }

func buildWord(operation apidoc.Operation, request map[string]any) ([]byte, error) {
	var body strings.Builder
	paragraph(&body, operation.Title, "Title")
	paragraph(&body, operation.Description, "")
	metadata := [][]string{
		{"接口标识", operation.ID}, {"请求方式", strings.ToUpper(operation.Method)}, {"请求路径", operation.Path},
		{"鉴权", "请求头 token: <OPEN_API_TOKEN>，不加 Bearer 前缀"},
	}
	if operation.ReleaseVersion > 0 {
		metadata = append(metadata, []string{"发布版本", strconv.FormatUint(operation.ReleaseVersion, 10)})
	}
	table(&body, metadata)
	paragraph(&body, "请求字段", "Heading1")
	rows := [][]string{{"字段", "位置", "类型", "必填", "说明"}}
	rows = append(rows, fieldRows(operation.RequestFields, "", true)...)
	table(&body, rows)
	paragraph(&body, "请求示例", "Heading1")
	paragraph(&body, string(operation.RequestExample), "Code")
	paragraph(&body, "curl 调用示例", "Heading1")
	paragraph(&body, curlExample(operation, request), "Code")
	paragraph(&body, "响应字段", "Heading1")
	rows = [][]string{{"字段", "类型", "必返", "说明"}}
	rows = append(rows, fieldRows(operation.ResponseFields, "", false)...)
	table(&body, rows)
	paragraph(&body, "响应示例", "Heading1")
	paragraph(&body, string(operation.ResponseExample), "Code")
	if len(operation.Errors) != 0 {
		paragraph(&body, "错误说明", "Heading1")
		rows = [][]string{{"HTTP 状态", "业务码", "说明"}}
		for _, apiError := range operation.Errors {
			rows = append(rows, []string{strconv.Itoa(apiError.Status), apiError.Code, apiError.Description})
		}
		table(&body, rows)
	}
	document := `<?xml version="1.0" encoding="UTF-8" standalone="yes"?><w:document xmlns:w="http://schemas.openxmlformats.org/wordprocessingml/2006/main"><w:body>` +
		body.String() + `<w:sectPr><w:pgSz w:w="11906" w:h="16838"/><w:pgMar w:top="1134" w:right="850" w:bottom="1134" w:left="850"/></w:sectPr></w:body></w:document>`
	parts := []struct{ name, content string }{
		{name: "[Content_Types].xml", content: contentTypesXML},
		{name: "_rels/.rels", content: packageRelationsXML},
		{name: "word/document.xml", content: document},
		{name: "word/styles.xml", content: stylesXML},
		{name: "word/_rels/document.xml.rels", content: documentRelationsXML},
	}
	var buffer bytes.Buffer
	archive := zip.NewWriter(&buffer)
	for _, part := range parts {
		file, err := archive.Create(part.name)
		if err != nil {
			return nil, fmt.Errorf("创建 Word 组件: %w", err)
		}
		if _, err := file.Write([]byte(part.content)); err != nil {
			return nil, fmt.Errorf("写入 Word 组件: %w", err)
		}
	}
	if err := archive.Close(); err != nil {
		return nil, fmt.Errorf("生成 Word 文件: %w", err)
	}
	return buffer.Bytes(), nil
}

func paragraph(out *strings.Builder, text, style string) {
	out.WriteString("<w:p>")
	if style != "" {
		out.WriteString(`<w:pPr><w:pStyle w:val="` + style + `"/></w:pPr>`)
	}
	for index, line := range strings.Split(text, "\n") {
		if index != 0 {
			out.WriteString("<w:r><w:br/></w:r>")
		}
		out.WriteString(`<w:r><w:t xml:space="preserve">`)
		var escaped bytes.Buffer
		_ = xml.EscapeText(&escaped, []byte(line))
		out.WriteString(escaped.String())
		out.WriteString("</w:t></w:r>")
	}
	out.WriteString("</w:p>")
}

func table(out *strings.Builder, rows [][]string) {
	widths := []int{2200, 8006}
	switch len(rows[0]) {
	case 3:
		widths = []int{1300, 1800, 7106}
	case 4:
		widths = []int{3000, 1500, 700, 5006}
	case 5:
		widths = []int{2000, 900, 1500, 700, 5106}
	}
	out.WriteString(`<w:tbl><w:tblPr><w:tblW w:w="10206" w:type="dxa"/><w:tblLayout w:type="fixed"/><w:tblCellMar><w:top w:w="75" w:type="dxa"/><w:left w:w="100" w:type="dxa"/><w:bottom w:w="75" w:type="dxa"/><w:right w:w="100" w:type="dxa"/></w:tblCellMar><w:tblBorders><w:top w:val="single" w:sz="4" w:color="CBD5E1"/><w:left w:val="single" w:sz="4" w:color="CBD5E1"/><w:bottom w:val="single" w:sz="4" w:color="CBD5E1"/><w:right w:val="single" w:sz="4" w:color="CBD5E1"/><w:insideH w:val="single" w:sz="4" w:color="CBD5E1"/><w:insideV w:val="single" w:sz="4" w:color="CBD5E1"/></w:tblBorders></w:tblPr><w:tblGrid>`)
	for _, width := range widths {
		fmt.Fprintf(out, `<w:gridCol w:w="%d"/>`, width)
	}
	out.WriteString(`</w:tblGrid>`)
	for index, row := range rows {
		out.WriteString("<w:tr><w:trPr><w:cantSplit/>")
		if index == 0 {
			out.WriteString("<w:tblHeader/>")
		}
		out.WriteString("</w:trPr>")
		for column, cell := range row {
			fmt.Fprintf(out, `<w:tc><w:tcPr><w:tcW w:w="%d" w:type="dxa"/><w:vAlign w:val="top"/>`, widths[column])
			if index == 0 {
				out.WriteString(`<w:shd w:fill="E2E8F0"/>`)
			}
			out.WriteString("</w:tcPr>")
			style := "TableText"
			if index == 0 {
				style = "TableHeader"
			}
			paragraph(out, cell, style)
			out.WriteString("</w:tc>")
		}
		out.WriteString("</w:tr>")
	}
	out.WriteString("</w:tbl>")
	paragraph(out, "", "")
}

func fieldRows(fields []apidoc.Field, prefix string, isRequest bool) [][]string {
	rows := [][]string{}
	for _, field := range fields {
		path := prefix + field.Name
		required := "否"
		if field.Required {
			required = "是"
		}
		typeName := field.Type
		if field.Nullable && !strings.Contains(typeName, "null") {
			typeName += " / null"
		}
		row := []string{path, typeName, required, field.Description}
		if isRequest {
			location := field.Location
			if location == "" {
				location = "body"
			}
			row = []string{path, location, typeName, required, field.Description}
		}
		rows = append(rows, row)
		if isArray(field.Type) {
			path += "[]"
		}
		rows = append(rows, fieldRows(field.Children, path+".", isRequest)...)
	}
	return rows
}

const contentTypesXML = `<?xml version="1.0" encoding="UTF-8" standalone="yes"?><Types xmlns="http://schemas.openxmlformats.org/package/2006/content-types"><Default Extension="rels" ContentType="application/vnd.openxmlformats-package.relationships+xml"/><Default Extension="xml" ContentType="application/xml"/><Override PartName="/word/document.xml" ContentType="application/vnd.openxmlformats-officedocument.wordprocessingml.document.main+xml"/><Override PartName="/word/styles.xml" ContentType="application/vnd.openxmlformats-officedocument.wordprocessingml.styles+xml"/></Types>`

const packageRelationsXML = `<?xml version="1.0" encoding="UTF-8" standalone="yes"?><Relationships xmlns="http://schemas.openxmlformats.org/package/2006/relationships"><Relationship Id="rId1" Type="http://schemas.openxmlformats.org/officeDocument/2006/relationships/officeDocument" Target="word/document.xml"/></Relationships>`

const documentRelationsXML = `<?xml version="1.0" encoding="UTF-8" standalone="yes"?><Relationships xmlns="http://schemas.openxmlformats.org/package/2006/relationships"><Relationship Id="rId1" Type="http://schemas.openxmlformats.org/officeDocument/2006/relationships/styles" Target="styles.xml"/></Relationships>`

const stylesXML = `<?xml version="1.0" encoding="UTF-8" standalone="yes"?><w:styles xmlns:w="http://schemas.openxmlformats.org/wordprocessingml/2006/main"><w:docDefaults><w:rPrDefault><w:rPr><w:rFonts w:ascii="Calibri" w:hAnsi="Calibri" w:eastAsia="宋体"/><w:sz w:val="20"/><w:lang w:val="zh-CN"/></w:rPr></w:rPrDefault><w:pPrDefault><w:pPr><w:spacing w:after="100" w:line="276" w:lineRule="auto"/></w:pPr></w:pPrDefault></w:docDefaults><w:style w:type="paragraph" w:default="1" w:styleId="Normal"><w:name w:val="Normal"/></w:style><w:style w:type="paragraph" w:styleId="Title"><w:name w:val="Title"/><w:basedOn w:val="Normal"/><w:rPr><w:b/><w:color w:val="000000"/><w:sz w:val="36"/></w:rPr></w:style><w:style w:type="paragraph" w:styleId="Heading1"><w:name w:val="heading 1"/><w:basedOn w:val="Normal"/><w:pPr><w:keepNext/><w:spacing w:before="260" w:after="140"/></w:pPr><w:rPr><w:b/><w:color w:val="000000"/><w:sz w:val="26"/></w:rPr></w:style><w:style w:type="paragraph" w:styleId="Code"><w:name w:val="Code"/><w:basedOn w:val="Normal"/><w:pPr><w:shd w:fill="F1F5F9"/></w:pPr><w:rPr><w:rFonts w:ascii="Courier New" w:hAnsi="Courier New" w:eastAsia="宋体"/><w:sz w:val="18"/></w:rPr></w:style><w:style w:type="paragraph" w:styleId="TableText"><w:name w:val="TableText"/><w:basedOn w:val="Normal"/><w:pPr><w:spacing w:after="0" w:line="240" w:lineRule="auto"/></w:pPr></w:style><w:style w:type="paragraph" w:styleId="TableHeader"><w:name w:val="TableHeader"/><w:basedOn w:val="TableText"/><w:rPr><w:b/><w:color w:val="000000"/></w:rPr></w:style></w:styles>`
