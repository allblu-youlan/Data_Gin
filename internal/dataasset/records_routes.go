package dataasset

import (
	"context"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"time"

	"gin-biz-web-api/internal/routing"
	"github.com/gin-gonic/gin"
)

func recBind[T any](c *gin.Context) (T, error) {
	var v T
	decoder := json.NewDecoder(http.MaxBytesReader(c.Writer, c.Request.Body, 256<<10))
	decoder.DisallowUnknownFields()
	if err := decoder.Decode(&v); err != nil || decoder.Decode(new(any)) != io.EOF {
		return v, recBad("请求参数无效")
	}
	return v, nil
}

func recInput(c *gin.Context) (recQuery, error) {
	q, e := recBind[recQuery](c)
	if e != nil {
		return q, e
	}
	if q.Limit < 0 || q.Limit > 100 || len(q.Filters) > 32 {
		return q, recBad("分页大小或筛选项数量无效")
	}
	for _, f := range q.Filters {
		if !validAssetID(f.Column) || len(f.Value) > 32767 {
			return q, recBad("字段 ID 或筛选值无效")
		}
	}
	return q, nil
}

type recEndpoint func(context.Context, *gin.Context, *Session) (any, error)

func RegisterRecords(g *gin.RouterGroup, a Access) {
	// Row queries and administrative key checks have a fixed deadline, including source connection acquisition.
	register := func(method, path, perm string, fn recEndpoint) {
		handler := a.handle(200, func(c *gin.Context, s *Session) (any, error) {
			ctx, cancel := context.WithTimeout(c.Request.Context(), 8*time.Second)
			defer cancel()
			for _, param := range c.Params {
				if !validAssetID(param.Value) {
					return nil, invalid("资源 ID 无效")
				}
			}
			data, e := fn(ctx, c, s)
			var re *recError
			if errors.As(e, &re) {
				return nil, apiError{re.status, re.message, nil}
			}
			return data, e
		})
		if method == http.MethodPatch {
			routing.RegisterPOSTWriteRoute(g, method, path, a.Require(perm), handler)
		} else {
			g.Handle(method, path, a.Require(perm), handler)
		}
	}
	register("GET", "/systems", "asset.read", func(ctx context.Context, c *gin.Context, s *Session) (any, error) { return recReadSystems(ctx, s) })
	register("GET", "/systems/:systemId/members", "asset.read", func(ctx context.Context, c *gin.Context, s *Session) (any, error) {
		members, e := recMemberList(ctx, s, c.Param("systemId"))
		return gin.H{"items": members}, e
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
			q, e := recInput(c)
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
		q, e := recInput(c)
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
