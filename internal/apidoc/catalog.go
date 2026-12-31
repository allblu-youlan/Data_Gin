// Package apidoc serves the reviewed API contract alongside registered routes.
package apidoc

import (
	"bytes"
	_ "embed"
	"encoding/json"
	"fmt"

	"gin-biz-web-api/model"
)

//go:embed catalog.json
var catalogJSON []byte

type Field struct {
	DefaultHidden bool    `json:"defaultHidden,omitempty"`
	Name          string  `json:"name"`
	Type          string  `json:"type"`
	Required      bool    `json:"required"`
	Description   string  `json:"description"`
	Nullable      bool    `json:"nullable,omitempty"`
	Location      string  `json:"location,omitempty"`
	Example       any     `json:"example,omitempty"`
	Children      []Field `json:"children,omitempty"`
}

type Note struct {
	Title string `json:"title"`
	Body  string `json:"body"`
}

type Error struct {
	Status      int    `json:"status"`
	Code        string `json:"code"`
	Description string `json:"description"`
}

type Operation struct {
	ReleaseVersion      uint64          `json:"releaseVersion,omitempty"`
	WordURL             string          `json:"wordURL,omitempty"`
	OpenAPIURL          string          `json:"openapiURL,omitempty"`
	ID                  string          `json:"id"`
	Method              string          `json:"method"`
	Path                string          `json:"path"`
	Title               string          `json:"title"`
	Description         string          `json:"description"`
	Permission          string          `json:"permission"`
	ParentPermission    string          `json:"parentPermission"`
	Authentication      string          `json:"authentication"`
	RequestFields       []Field         `json:"requestFields"`
	ResponseFields      []Field         `json:"responseFields"`
	RequestExample      json.RawMessage `json:"requestExample"`
	ResponseExample     json.RawMessage `json:"responseExample"`
	RequestExampleText  string          `json:"requestExampleText,omitempty"`
	ResponseExampleText string          `json:"responseExampleText,omitempty"`
	Errors              []Error         `json:"errors"`
	Notes               []Note          `json:"notes"`
}

type Category struct {
	Code       string      `json:"code"`
	Name       string      `json:"name"`
	Operations []Operation `json:"operations"`
}

type Group struct {
	Code        string     `json:"code"`
	Name        string     `json:"name"`
	Description string     `json:"description"`
	Children    []Category `json:"children"`
}

type Document struct {
	Title       string  `json:"title"`
	Version     string  `json:"version"`
	Description string  `json:"description"`
	Groups      []Group `json:"groups"`
}

// Build excludes unavailable routes and uses the same permission hierarchy as
// authorization. The catalog is embedded so reading docs needs no database.
func Build(registered map[string]bool) (Document, error) {
	var source struct {
		Title      string      `json:"title"`
		Version    string      `json:"version"`
		Operations []Operation `json:"operations"`
	}
	if err := json.Unmarshal(catalogJSON, &source); err != nil {
		return Document{}, fmt.Errorf("decode API catalog: %w", err)
	}
	document := Document{
		Title: source.Title, Version: source.Version,
		Description: "开放接口的请求、响应和字段规则。目录随服务实际路由发布，一级权限覆盖所属二级接口。",
		Groups:      []Group{},
	}
	for _, definition := range model.OpenAPIPermissionGroups() {
		group := Group{Code: definition.Code, Name: definition.Name, Description: definition.Description, Children: []Category{}}
		permissions := definition.Children
		if len(permissions) == 0 {
			permissions = []model.PermissionDefinition{{Code: definition.Code, Name: definition.Name}}
		}
		for _, permission := range permissions {
			category := Category{Code: permission.Code, Name: permission.Name, Operations: []Operation{}}
			for _, operation := range source.Operations {
				if operation.Permission != permission.Code || !registered[operation.Method+" "+operation.Path] {
					continue
				}
				operation.ParentPermission = model.OpenAPIPermissionParent(permission.Code)
				operation.RequestExampleText = exactExampleText(operation.RequestExample)
				operation.ResponseExampleText = exactExampleText(operation.ResponseExample)
				category.Operations = append(category.Operations, operation)
			}
			if len(category.Operations) > 0 {
				group.Children = append(group.Children, category)
			}
		}
		if len(group.Children) > 0 {
			document.Groups = append(document.Groups, group)
		}
	}
	return document, nil
}

// exactExampleText supplies the original JSON only for examples containing numeric
// literals that a browser could round or reformat on its way to the clipboard.
func exactExampleText(raw json.RawMessage) string {
	const maxSafeInteger = 1<<53 - 1
	decoder := json.NewDecoder(bytes.NewReader(raw))
	decoder.UseNumber()
	for {
		token, err := decoder.Token()
		if err != nil {
			return ""
		}
		number, ok := token.(json.Number)
		if !ok {
			continue
		}
		n, err := number.Int64()
		if err == nil && n >= -maxSafeInteger && n <= maxSafeInteger && number != "-0" {
			continue
		}
		var pretty bytes.Buffer
		if err := json.Indent(&pretty, raw, "", "  "); err != nil {
			return ""
		}
		return pretty.String()
	}
}
