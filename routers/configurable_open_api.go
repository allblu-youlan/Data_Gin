package routers

import (
	"context"
	"net/http"
	"strings"
	"sync"
	"time"

	"gin-biz-web-api/internal/apidoc"
	"gin-biz-web-api/internal/controller/data_ctrl"
	"gin-biz-web-api/internal/middleware"
	"gin-biz-web-api/internal/openapimanagement"
	"gin-biz-web-api/model"
	"gin-biz-web-api/pkg/database"
	"github.com/gin-gonic/gin"
)

func registeredConfigurableSources(root *gin.Engine) map[string]apidoc.Operation {
	routes := map[string]bool{}
	for _, route := range root.Routes() {
		routes[route.Method+" "+route.Path] = true
	}
	document, err := apidoc.Build(routes)
	result := map[string]apidoc.Operation{}
	if err != nil {
		return result
	}
	for _, group := range document.Groups {
		for _, category := range group.Children {
			for _, operation := range category.Operations {
				if operation.Method == http.MethodPost && strings.HasPrefix(operation.Path, "/api/open/") && !strings.ContainsAny(operation.Path, ":*?") && !strings.HasPrefix(operation.Path, "/api/open/custom/") {
					result[operation.ID] = apidoc.ConfigurableSource(operation)
				}
			}
		}
	}
	return result
}

func configurableProviders(root *gin.Engine) (func() *openapimanagement.Service, func() map[string]apidoc.Operation) {
	var once sync.Once
	var service *openapimanagement.Service
	var sources map[string]apidoc.Operation
	load := func() {
		once.Do(func() {
			sources = registeredConfigurableSources(root)
			service = openapimanagement.NewService(database.DB, sources)
		})
	}
	return func() *openapimanagement.Service { load(); return service }, func() map[string]apidoc.Operation { load(); return sources }
}

func registerConfigurableOpenAPIRoutes(root *gin.Engine, api *gin.RouterGroup, service func() *openapimanagement.Service, sources func() map[string]apidoc.Operation) {
	c := data_ctrl.NewConfigurableOpenAPIController(service, sources, root)
	admin := api.Group("/v1/open-api")
	admin.Use(middleware.AuthInternalBearerJWT(), middleware.RequirePermission(model.PermissionSystemAccountManage), middleware.ContextTimeout(30*time.Second))
	admin.GET("/sources", c.Sources)
	admin.POST("/import-existing", c.ImportExisting)
	admin.GET("/definitions", c.List)
	admin.POST("/definitions", c.Create)
	admin.GET("/definitions/:id", c.Get)
	admin.PUT("/definitions/:id", c.Save)
	admin.POST("/definitions/:id/publish", c.Publish)
	admin.POST("/definitions/:id/rollback", c.Rollback)
	admin.PUT("/definitions/:id/status", c.SetStatus)
	admin.GET("/definitions/:id/versions", c.Versions)
	admin.GET("/definitions/:id/grants", c.Grants)
	admin.PUT("/definitions/:id/grants", c.SaveGrants)
	admin.GET("/semantics", c.Semantics)
	admin.PUT("/semantics/:code", c.SaveSemantic)
	admin.POST("/semantics/:code/publish", c.PublishSemantic)
	public := api.Group("/open/custom/v1")
	public.Use(middleware.LimitOpenAPIIP("custom", "300-M"), middleware.AuthOpenToken())
	public.POST("/:code", c.Invoke)
	docs := root.Group("/api/v1/open-api-documents")
	docs.GET("/:code/:file", c.Document)
	docs.GET("/:code/versions/:version/:file", c.Document)
}

func configurableLegacyMiddleware(service func() *openapimanagement.Service, sources func() map[string]apidoc.Operation) gin.HandlerFunc {
	var once sync.Once
	var handler gin.HandlerFunc
	return func(c *gin.Context) {
		once.Do(func() {
			routes := map[string]string{}
			canonical := sources()
			for id, op := range canonical {
				routes[op.Method+" "+op.Path] = id
			}
			handler = data_ctrl.NewConfigurableLegacyMiddleware(routes, canonical, func(ctx context.Context, id string) (openapimanagement.Version, error) {
				return service().Legacy(ctx, id)
			})
		})
		handler(c)
	}
}

func configuredDocs(service func() *openapimanagement.Service) configuredDocsProvider {
	return func(ctx context.Context) ([]apidoc.Operation, error) { return service().CurrentOperations(ctx) }
}
