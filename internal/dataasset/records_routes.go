package dataasset

import (
	"context"
	"errors"
	"time"

	"github.com/gin-gonic/gin"
)

func recBind[T any](c *gin.Context) (T, error) {
	var v T
	if err := c.ShouldBindJSON(&v); err != nil {
		return v, recBad("请求参数无效")
	}
	return v, nil
}

type recEndpoint func(context.Context, *gin.Context, *Session) (any, error)

func RegisterRecords(g *gin.RouterGroup, a Access) {
	// Row queries and administrative key checks have a fixed deadline, including source connection acquisition.
	register := func(method, path, perm string, fn recEndpoint) {
		g.Handle(method, path, a.Require(perm), a.handle(200, func(c *gin.Context, s *Session) (any, error) {
			ctx, cancel := context.WithTimeout(c.Request.Context(), 8*time.Second)
			defer cancel()
			data, e := fn(ctx, c, s)
			var re *recError
			if errors.As(e, &re) {
				return nil, apiError{re.status, re.message, nil}
			}
			return data, e
		}))
	}
	register("GET", "/systems", "asset.read", func(ctx context.Context, c *gin.Context, s *Session) (any, error) { return recReadSystems(ctx, s) })
	register("GET", "/systems/:systemId/members", "asset.read", func(ctx context.Context, c *gin.Context, s *Session) (any, error) {
		ts, e := recMembers(ctx, s, c.Param("systemId"), "")
		if e != nil {
			return nil, e
		}
		ms := []recMember{}
		for _, t := range ts {
			ms = append(ms, t.recMember)
		}
		return gin.H{"items": ms}, nil
	})
	register("GET", "/systems/:systemId/relations", "asset.read", func(ctx context.Context, c *gin.Context, s *Session) (any, error) {
		items, e := recRelations(ctx, s, c.Param("systemId"))
		return gin.H{"items": items}, e
	})
	register("GET", "/systems/:systemId/relation-candidates", "asset.admin", func(ctx context.Context, c *gin.Context, s *Session) (any, error) {
		items, e := recCandidates(ctx, s, c.Param("systemId"))
		return gin.H{"items": items}, e
	})
	sys := func(ctx context.Context, c *gin.Context, s *Session) (any, error) {
		b, e := recBind[recSystem](c)
		if e != nil {
			return nil, e
		}
		return recSaveSystem(ctx, s, c.Param("systemId"), b)
	}
	member := func(ctx context.Context, c *gin.Context, s *Session) (any, error) {
		b, e := recBind[recMember](c)
		if e != nil {
			return nil, e
		}
		return recSaveMember(ctx, s, c.Param("systemId"), c.Param("memberId"), b)
	}
	relation := func(ctx context.Context, c *gin.Context, s *Session) (any, error) {
		b, e := recBind[recRelation](c)
		if e != nil {
			return nil, e
		}
		return recSaveRelation(ctx, s, c.Param("systemId"), c.Param("relationId"), b)
	}
	register("POST", "/systems", "asset.admin", sys)
	register("PATCH", "/systems/:systemId", "asset.admin", sys)
	register("POST", "/systems/:systemId/members", "asset.admin", member)
	register("PATCH", "/systems/:systemId/members/:memberId", "asset.admin", member)
	register("POST", "/systems/:systemId/relations", "asset.admin", relation)
	register("PATCH", "/systems/:systemId/relations/:relationId", "asset.admin", relation)
	rows := func(detail bool) recEndpoint {
		return func(ctx context.Context, c *gin.Context, s *Session) (any, error) {
			start := time.Now()
			q, e := recBind[recQuery](c)
			if e != nil {
				return nil, e
			}
			t, e := recLoad(ctx, s, c.Param("systemId"), c.Param("memberId"), true)
			if e != nil {
				return nil, e
			}
			relations, e := recRelations(ctx, s, t.system)
			if e != nil {
				return nil, e
			}
			var page recPage
			if detail {
				page, e = recResolve(ctx, s, t, relations, q.Ref, "")
			} else {
				page, e = recQueryRows(ctx, s, t, relations, q, "", "list")
			}
			if ae := recAuditBrowse(ctx, s, t, "READ_RECORD", start, e); ae != nil && e == nil {
				return nil, ae
			}
			return page, e
		}
	}
	register("POST", "/systems/:systemId/members/:memberId/rows/search", "asset.records.read", rows(false))
	register("POST", "/systems/:systemId/members/:memberId/rows/detail", "asset.records.read", rows(true))
	register("POST", "/systems/:systemId/relations/:relationId/follow", "asset.records.read", func(ctx context.Context, c *gin.Context, s *Session) (any, error) {
		q, e := recBind[recQuery](c)
		if e != nil {
			return nil, e
		}
		sys := c.Param("systemId")
		relations, e := recRelations(ctx, s, sys)
		if e != nil {
			return nil, e
		}
		return recFollow(ctx, s, sys, c.Param("relationId"), q, relations)
	})
}
