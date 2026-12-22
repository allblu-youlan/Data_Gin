package data_ctrl

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"strconv"

	"gin-biz-web-api/internal/apidoc"
	"gin-biz-web-api/internal/openapi"
	"gin-biz-web-api/internal/openapiadapter"
	management "gin-biz-web-api/internal/openapimanagement"
	"github.com/gin-gonic/gin"
)

const legacyRequestLimit = 2 << 20
const legacyResponseLimit = 32 << 20

// NewConfigurableLegacyMiddleware applies published field changes to static
// native routes. Native authentication, permissions and row scopes still run.
func NewConfigurableLegacyMiddleware(
	routes map[string]string,
	sources map[string]apidoc.Operation,
	lookup func(context.Context, string) (management.Version, error),
) gin.HandlerFunc {
	return func(c *gin.Context) {
		if openapiadapter.IsNativeInvocation(c.Request.Context()) {
			c.Next()
			return
		}
		sourceID, matched := routes[c.Request.Method+" "+c.FullPath()]
		if !matched {
			c.Next()
			return
		}
		version, err := lookup(c.Request.Context(), sourceID)
		if errors.Is(err, management.ErrNotFound) {
			c.Next()
			return
		}
		if err != nil {
			status := http.StatusServiceUnavailable
			if errors.Is(err, management.ErrForbidden) {
				status = http.StatusForbidden
			}
			legacyFailure(c, status, "开放接口暂时不可用")
			return
		}
		source, exists := sources[sourceID]
		if !exists || version.Contract.Config.SourceID != sourceID {
			legacyFailure(c, http.StatusServiceUnavailable, "开放接口来源不可用")
			return
		}
		contract := version.Contract
		c.Request = c.Request.WithContext(openapiadapter.WithSourceResponse(c.Request.Context()))
		requestIdentity := legacyFieldsIdentity(contract.Config.RequestFields, legacyRequestFields(source.RequestFields), legacyRequestFields(contract.Operation.RequestFields))
		responseIdentity := legacyFieldsIdentity(contract.Config.ResponseFields, legacyDataFields(source.ResponseFields), legacyDataFields(contract.Operation.ResponseFields))
		if !requestIdentity {
			if err := replaceLegacyRequest(c.Request, contract); err != nil {
				legacyFailure(c, http.StatusUnprocessableEntity, "请求字段或JSON格式不符合接口配置")
				return
			}
		}
		if responseIdentity {
			c.Next()
			return
		}
		mapLegacyResponse(c, contract)
	}
}

func legacyRequestFields(fields []apidoc.Field) []apidoc.Field {
	result := make([]apidoc.Field, 0, len(fields))
	for _, field := range fields {
		if field.Location == "" || field.Location == "body" || field.Location == "query" {
			result = append(result, field)
		}
	}
	return result
}

func legacyDataFields(fields []apidoc.Field) []apidoc.Field {
	for _, field := range fields {
		if field.Name == "data" {
			return field.Children
		}
	}
	return []apidoc.Field{}
}

// Compare with the complete native schema so omitted config entries count as
// projections. Examples, descriptions and type metadata do not change identity.
func legacyFieldsIdentity(configs []openapi.FieldConfig, source, published []apidoc.Field) bool {
	if len(configs) != len(source) || len(published) != len(source) {
		return false
	}
	bySource := make(map[string]openapi.FieldConfig, len(configs))
	byName := make(map[string]apidoc.Field, len(published))
	for _, config := range configs {
		if !config.Enabled || config.Name != config.Source {
			return false
		}
		bySource[config.Source] = config
	}
	for _, field := range published {
		byName[field.Name] = field
	}
	for _, field := range source {
		config, exists := bySource[field.Name]
		if !exists {
			return false
		}
		mapped, exists := byName[field.Name]
		if !exists || !legacyFieldsIdentity(config.Children, field.Children, mapped.Children) {
			return false
		}
	}
	return true
}

func replaceLegacyRequest(request *http.Request, contract openapi.Contract) error {
	decoder := json.NewDecoder(io.LimitReader(request.Body, legacyRequestLimit+1))
	decoder.UseNumber()
	var input map[string]any
	if err := decoder.Decode(&input); err != nil || input == nil {
		return management.ErrInvalid
	}
	var trailing any
	if decoder.Decode(&trailing) != io.EOF || decoder.InputOffset() > legacyRequestLimit {
		return management.ErrInvalid
	}
	mapped, err := contract.MapRequest(input)
	if err != nil {
		return err
	}
	raw, err := json.Marshal(mapped)
	if err != nil {
		return err
	}
	_ = request.Body.Close()
	request.Body = io.NopCloser(bytes.NewReader(raw))
	request.ContentLength = int64(len(raw))
	if request.Header.Get("Content-Length") != "" {
		request.Header.Set("Content-Length", strconv.Itoa(len(raw)))
	}
	return nil
}

func legacyFailure(c *gin.Context, status int, message string) {
	c.Writer.Header().Del("Content-Length")
	c.AbortWithStatusJSON(status, gin.H{"code": 100000 + status, "msg": message, "data": gin.H{}})
}

func mapLegacyResponse(c *gin.Context, contract openapi.Contract) {
	original := c.Writer
	buffer := &legacyResponseWriter{ResponseWriter: original, status: http.StatusOK, size: -1}
	c.Writer = buffer
	defer func() { c.Writer = original }()
	c.Next()
	c.Writer = original
	if buffer.overflow {
		legacyFailure(c, http.StatusServiceUnavailable, "开放接口响应超出限制")
		return
	}
	body := buffer.body.Bytes()
	if buffer.status < 400 {
		decoder := json.NewDecoder(bytes.NewReader(body))
		decoder.UseNumber()
		var payload map[string]any
		if decoder.Decode(&payload) != nil {
			legacyFailure(c, http.StatusServiceUnavailable, "开放接口响应格式异常")
			return
		}
		if code, ok := payload["code"].(json.Number); ok && code.String() == "0" {
			mapped, err := contract.MapResponse(payload)
			if err != nil {
				legacyFailure(c, http.StatusServiceUnavailable, "开放接口响应字段不符合已发布配置")
				return
			}
			body, err = json.Marshal(mapped)
			if err != nil {
				legacyFailure(c, http.StatusServiceUnavailable, "开放接口响应格式异常")
				return
			}
			original.Header().Set("Content-Length", strconv.Itoa(len(body)))
		}
	}
	original.WriteHeader(buffer.status)
	_, _ = original.Write(body)
}

type legacyResponseWriter struct {
	gin.ResponseWriter
	body     bytes.Buffer
	status   int
	size     int
	overflow bool
}

func (w *legacyResponseWriter) WriteHeader(status int) {
	if !w.Written() && status > 0 {
		w.status = status
	}
}
func (w *legacyResponseWriter) WriteHeaderNow() {
	if w.size < 0 {
		w.size = 0
	}
}
func (w *legacyResponseWriter) Write(data []byte) (int, error) {
	w.WriteHeaderNow()
	if w.body.Len()+len(data) > legacyResponseLimit {
		w.overflow = true
		return 0, io.ErrShortBuffer
	}
	n, err := w.body.Write(data)
	w.size += n
	return n, err
}
func (w *legacyResponseWriter) WriteString(value string) (int, error) { return w.Write([]byte(value)) }
func (w *legacyResponseWriter) Status() int                           { return w.status }
func (w *legacyResponseWriter) Size() int                             { return w.size }
func (w *legacyResponseWriter) Written() bool                         { return w.size >= 0 }
func (w *legacyResponseWriter) Flush()                                { w.WriteHeaderNow() }
