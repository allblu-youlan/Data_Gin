package routers

import (
	"net/http"

	"gin-biz-web-api/internal/controller/data_ctrl"
	"gin-biz-web-api/internal/middleware"
	"gin-biz-web-api/internal/service/auth_svc"
	"gin-biz-web-api/model"
	"gin-biz-web-api/pkg/database"

	"github.com/gin-gonic/gin"
)

func registerNoticeManagementRoutes(api *gin.RouterGroup) {
	registerNoticeController(api, data_ctrl.NewNoticeManagementController(), middleware.AuthJWT(), auth_svc.NewAuthorizer(database.DB))
}

func registerNoticeController(api *gin.RouterGroup, ctrl *data_ctrl.NoticeManagementController, authenticate gin.HandlerFunc, checker middleware.PermissionChecker) {
	require := func(code string) gin.HandlerFunc { return middleware.RequirePermissionWithAuthorizer(code, checker) }
	group := api.Group("/v1/notice", authenticate, require(model.PermissionNoticeRead))
	group.GET("/devices", ctrl.Devices)
	group.GET("/rules", ctrl.Rules)
	group.POST("/rules/preview", ctrl.Preview)
	group.GET("/events", ctrl.Events)
	group.GET("/events/:id", ctrl.Event)

	write := group.Group("", require(model.PermissionNoticeManage), require(model.PermissionOfficeMessagePush))
	write.GET("/options", ctrl.Options)
	write.POST("/devices", ctrl.SaveDevice)
	registerPOSTWriteRoute(write, http.MethodPut, "/devices/:id", ctrl.SaveDevice)
	write.POST("/rules", ctrl.SaveRule)
	registerPOSTWriteRoute(write, http.MethodPut, "/rules/:id", ctrl.SaveRule)
}
