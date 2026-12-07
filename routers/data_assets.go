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
		path := c.FullPath()
		get := c.Request.Method == "GET"
		return data_svc.OpenAssetSession(c.Request.Context(), user, data_svc.AssetCapabilities{
			Admin:   get && (strings.HasSuffix(path, "/scopes") || strings.HasSuffix(path, "/systems") || strings.HasSuffix(path, "/members")) || strings.HasSuffix(path, "/pull-runs"),
			Records: get && strings.HasSuffix(path, "/members"), Retry: strings.HasSuffix(path, "/retry"),
		})
	}})
}
