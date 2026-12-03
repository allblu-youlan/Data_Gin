package routers

import (
	"strings"

	"gin-biz-web-api/constant"
	"gin-biz-web-api/internal/dataasset"
	"gin-biz-web-api/internal/middleware"
	"gin-biz-web-api/internal/service/data_svc"
	"gin-biz-web-api/model"
	"github.com/gin-gonic/gin"
)

func registerDataAssets(api *gin.RouterGroup) {
	group := api.Group("/v1/data-assets", middleware.AuthJWT(), middleware.RequirePermission("asset.read"))
	dataasset.Register(group, dataasset.Access{Require: middleware.RequirePermission, Open: func(c *gin.Context) (*dataasset.Session, error) {
		value, _ := c.Get(constant.CurrentUserInfo)
		user, _ := value.(model.User)
		return data_svc.OpenAssetSession(c.Request.Context(), user, (strings.HasSuffix(c.FullPath(), "/scopes") && c.Request.Method == "GET") || strings.HasSuffix(c.FullPath(), "/pull-runs"), strings.HasSuffix(c.FullPath(), "/retry"))
	}})
}
