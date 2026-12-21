package data_ctrl

import (
	"context"
	"crypto/sha256"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"mime"
	"net/http"
	"sort"
	"strconv"
	"strings"
	"time"

	"gin-biz-web-api/internal/apidoc"
	"gin-biz-web-api/internal/middleware"
	"gin-biz-web-api/internal/openapi"
	"gin-biz-web-api/internal/openapiadapter"
	management "gin-biz-web-api/internal/openapimanagement"
	"gin-biz-web-api/pkg/auth"
	"github.com/gin-gonic/gin"
)

type ConfigurableOpenAPIController struct {
	service func() *management.Service
	sources func() map[string]apidoc.Operation
	native  http.Handler
	limiter func(string, string) gin.HandlerFunc
}

func NewConfigurableOpenAPIController(service func() *management.Service, sources func() map[string]apidoc.Operation, native http.Handler) *ConfigurableOpenAPIController {
	return &ConfigurableOpenAPIController{service: service, sources: sources, native: native, limiter: middleware.LimitOpenAPIUserRoute}
}

type configurableCommand struct {
	Code        string         `json:"code"`
	Config      openapi.Config `json:"config"`
	LockVersion uint64         `json:"lockVersion"`
	Version     uint64         `json:"version"`
	Enabled     bool           `json:"enabled"`
	Name        string         `json:"name"`
	Description string         `json:"description"`
	AccountIDs  []uint         `json:"accountIds"`
	ExpiresAt   *time.Time     `json:"expiresAt"`
}

func decodeConfigurableCommand(c *gin.Context) (*configurableCommand, error) {
	if c.ContentType() != "application/json" {
		return nil, management.ErrInvalid
	}
	decoder := json.NewDecoder(http.MaxBytesReader(c.Writer, c.Request.Body, 2<<20))
	decoder.DisallowUnknownFields()
	var command *configurableCommand
	if err := decoder.Decode(&command); err != nil || command == nil {
		return nil, management.ErrInvalid
	}
	var rest any
	if decoder.Decode(&rest) != io.EOF {
		return nil, management.ErrInvalid
	}
	return command, nil
}

func configurableID(c *gin.Context) (uint, error) {
	id, err := strconv.ParseUint(c.Param("id"), 10, 32)
	if err != nil || id == 0 {
		return 0, management.ErrInvalid
	}
	return uint(id), nil
}

func writeConfigurableResult(c *gin.Context, data any, err error) {
	if err == nil {
		c.JSON(http.StatusOK, gin.H{"code": 0, "msg": "请求成功", "data": data})
		return
	}
	status, message := http.StatusServiceUnavailable, "开放接口服务暂时不可用"
	switch {
	case errors.Is(err, management.ErrInvalid), errors.Is(err, openapiadapter.ErrInvalid):
		status, message = http.StatusBadRequest, err.Error()
	case errors.Is(err, management.ErrConflict):
		status, message = http.StatusConflict, management.ErrConflict.Error()
	case errors.Is(err, management.ErrNotFound):
		status, message = http.StatusNotFound, management.ErrNotFound.Error()
	case errors.Is(err, management.ErrForbidden):
		status, message = http.StatusForbidden, management.ErrForbidden.Error()
	}
	c.AbortWithStatusJSON(status, gin.H{"code": 100000 + status, "msg": message, "data": nil})
}

func (x *ConfigurableOpenAPIController) command(c *gin.Context, action func(context.Context, uint, *configurableCommand) (any, error)) {
	command, err := decodeConfigurableCommand(c)
	if err != nil {
		writeConfigurableResult(c, nil, err)
		return
	}
	id := uint(0)
	if c.Param("id") != "" {
		id, err = configurableID(c)
		if err != nil {
			writeConfigurableResult(c, nil, err)
			return
		}
	}
	ctx, cancel := context.WithTimeout(c.Request.Context(), 20*time.Second)
	defer cancel()
	data, err := action(ctx, id, command)
	writeConfigurableResult(c, data, err)
}

func (x *ConfigurableOpenAPIController) Sources(c *gin.Context) {
	items := []gin.H{}
	for _, source := range x.sources() {
		items = append(items, gin.H{"id": source.ID, "title": source.Title, "description": source.Description, "permission": source.Permission, "config": openapi.DefaultConfig(source)})
	}
	sort.Slice(items, func(i, j int) bool { return items[i]["id"].(string) < items[j]["id"].(string) })
	writeConfigurableResult(c, gin.H{"items": items}, nil)
}

func (x *ConfigurableOpenAPIController) ImportExisting(c *gin.Context) {
	x.command(c, func(ctx context.Context, _ uint, _ *configurableCommand) (any, error) {
		return x.service().ImportExisting(ctx, auth.CurrentUserID(c))
	})
}

func (x *ConfigurableOpenAPIController) List(c *gin.Context) {
	items, err := x.service().List(c.Request.Context())
	writeConfigurableResult(c, gin.H{"items": items}, err)
}
func (x *ConfigurableOpenAPIController) Get(c *gin.Context) {
	id, err := configurableID(c)
	if err != nil {
		writeConfigurableResult(c, nil, err)
		return
	}
	data, err := x.service().Get(c.Request.Context(), id)
	writeConfigurableResult(c, data, err)
}
func (x *ConfigurableOpenAPIController) Create(c *gin.Context) {
	x.command(c, func(ctx context.Context, _ uint, q *configurableCommand) (any, error) {
		return x.service().Create(ctx, auth.CurrentUserID(c), q.Code, q.Config)
	})
}
func (x *ConfigurableOpenAPIController) Save(c *gin.Context) {
	x.command(c, func(ctx context.Context, id uint, q *configurableCommand) (any, error) {
		return x.service().Save(ctx, auth.CurrentUserID(c), id, q.LockVersion, q.Config)
	})
}
func (x *ConfigurableOpenAPIController) Publish(c *gin.Context) {
	x.command(c, func(ctx context.Context, id uint, q *configurableCommand) (any, error) {
		return x.service().Publish(ctx, auth.CurrentUserID(c), id, q.LockVersion)
	})
}
func (x *ConfigurableOpenAPIController) Rollback(c *gin.Context) {
	x.command(c, func(ctx context.Context, id uint, q *configurableCommand) (any, error) {
		return x.service().Rollback(ctx, auth.CurrentUserID(c), id, q.LockVersion, q.Version)
	})
}
func (x *ConfigurableOpenAPIController) SetStatus(c *gin.Context) {
	x.command(c, func(ctx context.Context, id uint, q *configurableCommand) (any, error) {
		return x.service().SetStatus(ctx, auth.CurrentUserID(c), id, q.LockVersion, q.Enabled)
	})
}
func (x *ConfigurableOpenAPIController) Versions(c *gin.Context) {
	id, err := configurableID(c)
	if err != nil {
		writeConfigurableResult(c, nil, err)
		return
	}
	items, err := x.service().Versions(c.Request.Context(), id)
	writeConfigurableResult(c, gin.H{"items": items}, err)
}
func (x *ConfigurableOpenAPIController) Semantics(c *gin.Context) {
	items, err := x.service().Semantics(c.Request.Context())
	writeConfigurableResult(c, gin.H{"items": items}, err)
}
func (x *ConfigurableOpenAPIController) SaveSemantic(c *gin.Context) {
	x.command(c, func(ctx context.Context, _ uint, q *configurableCommand) (any, error) {
		return x.service().SaveSemantic(ctx, auth.CurrentUserID(c), c.Param("code"), q.Name, q.Description, q.LockVersion)
	})
}
func (x *ConfigurableOpenAPIController) PublishSemantic(c *gin.Context) {
	x.command(c, func(ctx context.Context, _ uint, q *configurableCommand) (any, error) {
		count, err := x.service().PublishSemantic(ctx, auth.CurrentUserID(c), c.Param("code"), q.LockVersion)
		return gin.H{"published": count}, err
	})
}
func (x *ConfigurableOpenAPIController) Grants(c *gin.Context) {
	id, err := configurableID(c)
	if err != nil {
		writeConfigurableResult(c, nil, err)
		return
	}
	items, err := x.service().Grants(c.Request.Context(), id)
	writeConfigurableResult(c, gin.H{"items": items}, err)
}
func (x *ConfigurableOpenAPIController) SaveGrants(c *gin.Context) {
	x.command(c, func(ctx context.Context, id uint, q *configurableCommand) (any, error) {
		items, err := x.service().ReplaceGrants(ctx, auth.CurrentUserID(c), id, q.AccountIDs, q.ExpiresAt)
		return gin.H{"items": items}, err
	})
}

func (x *ConfigurableOpenAPIController) Invoke(c *gin.Context) {
	if c.ContentType() != "application/json" || c.Request.URL.RawQuery != "" || c.Request.URL.ForceQuery {
		writeConfigurableResult(c, nil, management.ErrInvalid)
		return
	}
	ctx, cancel := context.WithTimeout(c.Request.Context(), 30*time.Second)
	defer cancel()
	version, err := x.service().Resolve(ctx, c.Param("code"), auth.CurrentUserID(c))
	if err != nil {
		writeConfigurableResult(c, nil, err)
		return
	}
	// The module includes the stable interface code: every dynamic route has a
	// separate quota even though Gin reports the same /:code route template.
	x.limiter("custom-"+c.Param("code"), "30-M")(c)
	if c.IsAborted() {
		return
	}
	result, err := openapiadapter.New(x.native, x.sources()).Invoke(ctx, c.Request, version.Contract, c.ClientIP())
	if err != nil {
		writeConfigurableResult(c, nil, err)
		return
	}
	for name, values := range result.Header {
		for _, value := range values {
			c.Header(name, value)
		}
	}
	c.Header("X-API-Release", strconv.FormatUint(version.Version, 10))
	c.Data(result.Status, "application/json; charset=utf-8", result.Body)
}

func (x *ConfigurableOpenAPIController) Document(c *gin.Context) {
	number := uint64(0)
	if value := c.Param("version"); value != "" {
		var err error
		number, err = strconv.ParseUint(value, 10, 64)
		if err != nil || number == 0 {
			writeConfigurableResult(c, nil, management.ErrInvalid)
			return
		}
	}
	format := "docx"
	extension := "docx"
	if strings.HasSuffix(c.Param("file"), "openapi.json") {
		format, extension = "openapi", "openapi.json"
	} else if !strings.HasSuffix(c.Param("file"), ".docx") {
		writeConfigurableResult(c, nil, management.ErrNotFound)
		return
	}
	ctx, cancel := context.WithTimeout(c.Request.Context(), 10*time.Second)
	defer cancel()
	body, contentType, err := x.service().Document(ctx, c.Param("code"), number, format)
	if err != nil {
		writeConfigurableResult(c, nil, err)
		return
	}
	etag := fmt.Sprintf(`"%x"`, sha256.Sum256(body))
	c.Header("ETag", etag)
	c.Header("Cache-Control", "public, max-age=0, must-revalidate")
	if c.GetHeader("If-None-Match") == etag {
		c.Status(http.StatusNotModified)
		return
	}
	version := "current"
	if number > 0 {
		version = "v" + strconv.FormatUint(number, 10)
	}
	c.Header("Content-Disposition", mime.FormatMediaType("attachment", map[string]string{"filename": c.Param("code") + "-" + version + "." + extension}))
	c.Header("X-Content-Type-Options", "nosniff")
	c.Data(http.StatusOK, contentType, body)
}
