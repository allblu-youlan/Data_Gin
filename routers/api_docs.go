package routers

import (
	"context"
	"crypto/sha256"
	"encoding/json"
	"fmt"
	"net/http"
	"strings"
	"sync"
	"time"

	"gin-biz-web-api/internal/apidoc"

	"github.com/gin-gonic/gin"
)

func registerAPIDocsRoutes(root *gin.Engine, api *gin.RouterGroup) {
	registerAPIDocsRoutesWithProvider(root, api, nil)
}

type configuredDocsProvider func(context.Context) ([]apidoc.Operation, error)

func registerAPIDocsRoutesWithProvider(root *gin.Engine, api *gin.RouterGroup, provider configuredDocsProvider) {
	// Resolve on the first request, after all business routes are registered.
	var once sync.Once
	var document apidoc.Document
	var buildErr error
	api.GET("/v1/api-docs", func(c *gin.Context) {
		once.Do(func() {
			routes := make(map[string]bool)
			for _, route := range root.Routes() {
				routes[route.Method+" "+route.Path] = true
			}
			document, buildErr = apidoc.Build(routes)
		})
		if buildErr != nil {
			c.JSON(http.StatusInternalServerError, gin.H{"code": 100500, "msg": "接口文档暂时不可用", "data": nil})
			return
		}
		current := mergeConfiguredAPIDocument(document, nil)
		if provider != nil {
			ctx, cancel := context.WithTimeout(c.Request.Context(), 3*time.Second)
			operations, err := provider(ctx)
			cancel()
			if err != nil {
				c.Header("X-API-Docs-Partial", "true")
			} else if len(operations) > 0 {
				current = mergeConfiguredAPIDocument(document, operations)
			}
		}
		payload, err := json.Marshal(gin.H{"code": 0, "msg": "请求成功", "data": gin.H{"document": current}})
		if err != nil {
			c.JSON(500, gin.H{"code": 100500, "msg": "接口文档暂时不可用", "data": nil})
			return
		}
		etag := fmt.Sprintf(`"%x"`, sha256.Sum256(payload))
		c.Header("ETag", etag)
		c.Header("Cache-Control", "public, max-age=60")
		if c.GetHeader("If-None-Match") == etag {
			c.Status(http.StatusNotModified)
			return
		}
		c.Data(http.StatusOK, "application/json; charset=utf-8", payload)
	})
}

func mergeConfiguredAPIDocument(base apidoc.Document, operations []apidoc.Operation) apidoc.Document {
	current := base
	current.Groups = append([]apidoc.Group(nil), base.Groups...)
	for i := range current.Groups {
		current.Groups[i].Children = append([]apidoc.Category(nil), base.Groups[i].Children...)
		for j := range current.Groups[i].Children {
			current.Groups[i].Children[j].Operations = append([]apidoc.Operation(nil), base.Groups[i].Children[j].Operations...)
		}
	}
	children := []apidoc.Category{}
	for _, operation := range operations {
		code := strings.TrimPrefix(operation.ID, "custom-")
		if operation.WordURL == "" {
			operation.WordURL = "/api/v1/open-api-documents/" + code + "/current.docx"
		}
		if operation.OpenAPIURL == "" {
			operation.OpenAPIURL = "/api/v1/open-api-documents/" + code + "/current.openapi.json"
		}
		matched := false
		for i := range current.Groups {
			for j := range current.Groups[i].Children {
				for k, original := range current.Groups[i].Children[j].Operations {
					if original.Method == operation.Method && original.Path == operation.Path {
						operation.ID = original.ID
						current.Groups[i].Children[j].Operations[k] = operation
						matched = true
					}
				}
			}
		}
		if !matched {
			children = append(children, apidoc.Category{Code: operation.ID, Name: operation.Title, Operations: []apidoc.Operation{operation}})
		}
	}
	if len(children) > 0 {
		current.Groups = append(current.Groups, apidoc.Group{Code: "custom", Name: "自定义接口", Description: "由配置发布的开放接口", Children: children})
	}
	return current
}
