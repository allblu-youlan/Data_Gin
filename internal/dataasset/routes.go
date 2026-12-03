package dataasset

import "github.com/gin-gonic/gin"

func Register(g *gin.RouterGroup, a Access) {
	get := func(path string, fn endpoint) { g.GET(path, a.handle(200, fn)) }
	post := func(path, permission string, status int, fn endpoint) {
		g.POST(path, a.Require(permission), a.handle(status, fn))
	}
	patch := func(path, permission string, fn endpoint) { g.PATCH(path, a.Require(permission), a.handle(200, fn)) }
	get("/scopes", scopes)
	post("/scopes", "asset.admin", 201, saveScope)
	patch("/scopes/:id", "asset.admin", saveScope)
	get("/tables", tables)
	get("/tables/:id", tableDetails)
	get("/tables/:id/columns", columns)
	get("/tables/:id/columns/:col", colDetail)
	patch("/tables/:id/meanings", "asset.manage", saveMeanings)
	patch("/tables/:id/columns/:col/profile", "asset.manage", saveProfile)
	get("/tags", tags)
	post("/tags", "asset.manage", 201, changeTag)
	patch("/tags/:id", "asset.manage", changeTag)
	g.DELETE("/tags/:id", a.Require("asset.manage"), a.handle(200, changeTag))
	patch("/table-tags", "asset.manage", tableTags)
	post("/pull-runs", "asset.manage", 202, pull)
	post("/writebacks/preview", "asset.writeback", 200, preview)
	post("/writebacks", "asset.writeback", 202, submitWrite)
	get("/runs", runs)
	get("/runs/:id", runs)
	get("/runs/:id/items", runs)
	g.POST("/runs/:id/retry", a.handle(202, retry))
	RegisterRecords(g, a)
}
