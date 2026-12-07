package routers

import (
	"gin-biz-web-api/internal/routing"
	"github.com/gin-gonic/gin"
)

func registerPOSTWriteRoute(group *gin.RouterGroup, method, path string, handlers ...gin.HandlerFunc) {
	routing.RegisterPOSTWriteRoute(group, method, path, handlers...)
}
