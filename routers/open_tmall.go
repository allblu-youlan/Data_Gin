package routers

import (
	"gin-biz-web-api/internal/controller/data_ctrl"
	"gin-biz-web-api/internal/middleware"
	"gin-biz-web-api/model"

	"github.com/gin-gonic/gin"
)

const (
	openTmallPreAuthIPRateLimit = "300-M"
	openTmallUserRouteRateLimit = "30-M"
)

func registerOpenTmallRoutes(api *gin.RouterGroup, controller *data_ctrl.OpenTmallController) {
	registerOpenTmallRoutesWithLimiters(api, controller,
		middleware.LimitOpenAPIIP("tmall", openTmallPreAuthIPRateLimit),
		middleware.LimitOpenAPIUserRoute)
}

func registerOpenTmallRoutesWithLimiters(
	api *gin.RouterGroup,
	controller *data_ctrl.OpenTmallController,
	preAuthLimiter gin.HandlerFunc,
	newUserRouteLimiter func(module, limit string) gin.HandlerFunc,
) {
	group := api.Group("/open/tmall")
	group.Use(preAuthLimiter, middleware.AuthOpenToken())
	userRouteLimiter := newUserRouteLimiter("tmall", openTmallUserRouteRateLimit)
	group.POST("/orders/realtime/query", middleware.RequirePermission(model.PermissionTmallOrdersRead), userRouteLimiter, controller.QueryOrdersRealtime)
	group.POST("/sycm/query", middleware.RequirePermission(model.PermissionTmallSycmRead), userRouteLimiter, controller.QuerySycm)
	group.POST("/qztg/query", middleware.RequirePermission(model.PermissionTmallQztgRead), userRouteLimiter, controller.QueryQztg)
	group.POST("/rqtg/query", middleware.RequirePermission(model.PermissionTmallRqtgRead), userRouteLimiter, controller.QueryRqtg)
	group.POST("/tot/query", middleware.RequirePermission(model.PermissionTmallTotRead), userRouteLimiter, controller.QueryTot)
	group.POST("/sycm/hourly/query", middleware.RequirePermission(model.PermissionTmallSycmRead), userRouteLimiter, controller.QuerySycmHourly)
	group.POST("/sycm/overview/hourly/query", middleware.RequirePermission(model.PermissionTmallSycmRead), userRouteLimiter, controller.QuerySycmOverviewHourly)
	group.POST("/qztg/hourly/query", middleware.RequirePermission(model.PermissionTmallQztgRead), userRouteLimiter, controller.QueryQztgHourly)
	group.POST("/rqtg/hourly/query", middleware.RequirePermission(model.PermissionTmallRqtgRead), userRouteLimiter, controller.QueryRqtgHourly)
}
