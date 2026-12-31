package data_ctrl

import (
	"context"
	"encoding/json"
	"errors"
	"io"
	"mime"
	"net/http"

	"gin-biz-web-api/internal/service/data_svc"
	"gin-biz-web-api/model"
	"gin-biz-web-api/pkg/auth"
	"gin-biz-web-api/pkg/errcode"
	"gin-biz-web-api/pkg/responses"

	"github.com/gin-gonic/gin"
)

type NoticeAcceptor func(context.Context, uint, string, string) (model.NoticeEvent, error)

func OpenNoticeHandler(accept NoticeAcceptor) gin.HandlerFunc {
	return func(c *gin.Context) {
		response := responses.New(c)
		media, _, err := mime.ParseMediaType(c.GetHeader("Content-Type"))
		if err != nil || media != "application/json" || c.GetHeader("Content-Encoding") != "" {
			response.ToSafeErrorResponse(errcode.UnsupportedMediaType, "仅接受 JSON")
			return
		}
		kind, source, ok := readNotice(c)
		if !ok {
			response.ToSafeErrorResponse(errcode.BadRequest, "通知事件格式错误")
			return
		}
		event, err := accept(c.Request.Context(), auth.CurrentUserID(c), kind, source)
		switch {
		case err == nil:
			response.ToResponse(gin.H{"eventId": event.EventID, "accepted": true})
		case errors.Is(err, data_svc.ErrNoticeForbidden):
			response.ToSafeErrorResponse(errcode.Forbidden, "设备或事件类型未获授权")
		case errors.Is(err, data_svc.ErrNoticeConflict):
			response.ToSafeErrorResponse(errcode.Conflict, "来源编号冲突")
		case errors.Is(err, data_svc.ErrNoticeInvalid):
			response.ToSafeErrorResponse(errcode.BadRequest, "通知事件格式错误")
		default:
			response.ToSafeErrorResponse(errcode.ServiceUnavailable, "通知受理暂时不可用")
		}
	}
}

// Decode exact keys once. Struct decoding alone accepts case variants,
// repeated fields and null strings. Never interpolate decoder errors.
func readNotice(c *gin.Context) (kind, source string, ok bool) {
	r := c.Request
	if r.URL.RawQuery != "" || r.URL.ForceQuery {
		return
	}
	d := json.NewDecoder(http.MaxBytesReader(c.Writer, r.Body, 1024))
	if tok, err := d.Token(); err != nil || tok != json.Delim('{') {
		return
	}
	for d.More() {
		key, err := d.Token()
		if err != nil {
			return
		}
		value, err := d.Token()
		str, valid := value.(string)
		if err != nil || !valid {
			return
		}
		switch key {
		case "eventType":
			if kind != "" || !model.ValidNoticeType(str) {
				return
			}
			kind = str
		case "sourceEventId":
			if source != "" {
				return
			}
			source, err = data_svc.NoticeSourceID(str)
			if err != nil {
				return
			}
		default:
			return
		}
	}
	if end, err := d.Token(); err != nil || end != json.Delim('}') || kind == "" {
		return
	}
	_, err := d.Token()
	return kind, source, err == io.EOF
}
