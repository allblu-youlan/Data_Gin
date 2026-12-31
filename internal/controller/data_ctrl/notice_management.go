package data_ctrl

import (
	"errors"
	"net/http"
	"strconv"
	"time"

	"gin-biz-web-api/internal/service/data_svc"
	"gin-biz-web-api/pkg/auth"
	"gin-biz-web-api/pkg/errcode"
	"gin-biz-web-api/pkg/responses"

	"github.com/gin-gonic/gin"
	"gorm.io/gorm"
)

type NoticeManagementController struct {
	service *data_svc.NoticeManagementService
}

func NewNoticeManagementController() *NoticeManagementController {
	return &NoticeManagementController{service: data_svc.NewNoticeManagementService()}
}

func (ctrl *NoticeManagementController) Options(c *gin.Context) {
	options, err := ctrl.service.Options(c.Request.Context())
	writeNoticeResult(c, options, err)
}

func (ctrl *NoticeManagementController) Devices(c *gin.Context) {
	items, err := ctrl.service.Devices(c.Request.Context())
	writeNoticeResult(c, gin.H{"items": items}, err)
}

func (ctrl *NoticeManagementController) SaveDevice(c *gin.Context) {
	var input data_svc.NoticeDeviceInput
	id, ok := bindNoticeChange(c, &input)
	if !ok {
		return
	}
	item, err := ctrl.service.SaveDevice(c.Request.Context(), auth.CurrentUserID(c), id, input)
	writeNoticeResult(c, item, err)
}

func (ctrl *NoticeManagementController) Rules(c *gin.Context) {
	items, err := ctrl.service.Rules(c.Request.Context())
	writeNoticeResult(c, gin.H{"items": items}, err)
}

func (ctrl *NoticeManagementController) SaveRule(c *gin.Context) {
	var input data_svc.NoticeRuleInput
	id, ok := bindNoticeChange(c, &input)
	if !ok {
		return
	}
	item, err := ctrl.service.SaveRule(c.Request.Context(), auth.CurrentUserID(c), id, input)
	writeNoticeResult(c, item, err)
}

func bindNoticeChange(c *gin.Context, input any) (uint, bool) {
	var id uint
	var err error
	if c.Request.Method == http.MethodPut {
		id, err = officeUint(c.Param("id"))
	}
	if err != nil || bindOfficeJSON(c, input) != nil {
		writeNoticeResult(c, nil, data_svc.ErrNoticeInvalid)
		return 0, false
	}
	return id, true
}

func (ctrl *NoticeManagementController) Preview(c *gin.Context) {
	var input struct {
		DeviceID  uint   `json:"deviceId"`
		EventType string `json:"eventType"`
	}
	if bindOfficeJSON(c, &input) != nil {
		writeNoticeResult(c, nil, data_svc.ErrNoticeInvalid)
		return
	}
	preview, err := ctrl.service.Preview(c.Request.Context(), input.DeviceID, input.EventType)
	writeNoticeResult(c, preview, err)
}

func (ctrl *NoticeManagementController) Events(c *gin.Context) {
	query, err := noticeEventQuery(c)
	if err != nil {
		writeNoticeResult(c, nil, data_svc.ErrNoticeInvalid)
		return
	}
	page, err := ctrl.service.Events(c.Request.Context(), query)
	writeNoticeResult(c, page, err)
}

func noticeEventQuery(c *gin.Context) (data_svc.NoticeEventQuery, error) {
	query := data_svc.NoticeEventQuery{EventType: c.Query("eventType"), MatchStatus: c.Query("matchStatus"), PushStatus: c.Query("pushStatus")}
	var err error
	query.Page, err = strconv.Atoi(c.DefaultQuery("page", "1"))
	if err != nil {
		return query, err
	}
	query.PageSize, err = strconv.Atoi(c.DefaultQuery("pageSize", "20"))
	if err != nil {
		return query, err
	}
	if raw := c.Query("deviceId"); raw != "" {
		query.DeviceID, err = officeUint(raw)
		if err != nil {
			return query, err
		}
	}
	if raw := c.Query("startAt"); raw != "" {
		query.StartAt, err = time.Parse(time.RFC3339, raw)
		if err != nil {
			return query, err
		}
	}
	if raw := c.Query("endAt"); raw != "" {
		query.EndAt, err = time.Parse(time.RFC3339, raw)
	}
	return query, err
}

func (ctrl *NoticeManagementController) Event(c *gin.Context) {
	id, err := officeUint(c.Param("id"))
	if err != nil {
		writeNoticeResult(c, nil, data_svc.ErrNoticeInvalid)
		return
	}
	item, err := ctrl.service.Event(c.Request.Context(), id)
	writeNoticeResult(c, item, err)
}

func writeNoticeResult(c *gin.Context, data any, err error) {
	response := responses.New(c)
	switch {
	case err == nil:
		response.ToResponse(data)
	case errors.Is(err, data_svc.ErrNoticeInvalid):
		response.ToSafeErrorResponse(errcode.BadRequest, "请检查专机通知参数及飞书固定文本目标")
	case errors.Is(err, data_svc.ErrNoticeForbidden):
		response.ToSafeErrorResponse(errcode.Forbidden, "账号不可绑定、设备已停用或事件类别未授权")
	case errors.Is(err, data_svc.ErrNoticeConflict):
		response.ToSafeErrorResponse(errcode.Conflict, "账号已绑定或配置已变化，请刷新后重试")
	case errors.Is(err, gorm.ErrRecordNotFound):
		response.ToSafeErrorResponse(errcode.NotFound, "专机通知记录或设备不存在")
	default:
		response.ToSafeErrorResponse(errcode.ServiceUnavailable, "专机通知服务暂时不可用")
	}
}
