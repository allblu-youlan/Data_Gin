package dataasset

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"strconv"
	"strings"

	"gin-biz-web-api/pkg/responses"
	"github.com/gin-gonic/gin"
)

type Access struct {
	Open    func(*gin.Context) (*Session, error)
	Require func(string) gin.HandlerFunc
}
type Session struct {
	Manage, Writeback, RecordsRead bool
	Admin                          bool
	ValidateRoles                  func(context.Context, []string) error
	DB                             *sql.DB
	Acquire                        func(context.Context, string) (*sql.DB, func(), error)
	Actor                          string
	Roles                          []string
	Close                          func()
}
type apiError struct {
	status  int
	message string
	details any
}

func (e apiError) Error() string { return e.message }
func invalid(msg string) error   { return apiError{400, msg, nil} }
func stale(msg string) error     { return apiError{409, msg, nil} }

type endpoint func(*gin.Context, *Session) (any, error)

func (a Access) handle(status int, fn endpoint) gin.HandlerFunc {
	return func(c *gin.Context) {
		s, err := a.Open(c)
		var result any
		if err == nil {
			defer s.Close()
			result, err = fn(c, s)
		}
		if err == nil {
			responses.New(c).ToResponseWithStatus(status, result)
			return
		}
		e := apiError{503, "资产服务暂时不可用", nil}
		if errors.Is(err, sql.ErrNoRows) {
			e = apiError{404, "无可查看的资产或记录", nil}
		} else if !errors.As(err, &e) && strings.Contains(err.Error(), "ORA-00001") {
			e = apiError{409, "名称或请求键已存在", nil}
		}
		c.JSON(e.status, gin.H{"code": 100000 + e.status, "msg": e.message, "data": e.details})
	}
}

type queryDB interface {
	QueryContext(context.Context, string, ...any) (*sql.Rows, error)
	QueryRowContext(context.Context, string, ...any) *sql.Row
}
type params []any

func (p *params) bind(v any) string { *p = append(*p, v); return ":" + strconv.Itoa(len(*p)) }
func (p *params) scope(alias string, roles []string) string {
	if len(roles) == 0 {
		return "1=0"
	}
	ids := make([]string, len(roles))
	for i, id := range roles {
		ids[i] = p.bind(id)
	}
	return "EXISTS (SELECT 1 FROM asset_scope_roles ar WHERE ar.scope_id=" + alias + ".id AND ar.role_id IN (" + strings.Join(ids, ",") + "))"
}
func assetRows(ctx context.Context, db queryDB, q string, args ...any) ([]gin.H, error) {
	rows, err := db.QueryContext(ctx, q, args...)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	names, err := rows.Columns()
	if err != nil {
		return nil, err
	}
	items := []gin.H{}
	for rows.Next() {
		raw := make([]any, len(names))
		dest := make([]any, len(raw))
		for i := range raw {
			dest[i] = &raw[i]
		}
		if err = rows.Scan(dest...); err != nil {
			return nil, err
		}
		item := gin.H{}
		for i, k := range names {
			v := raw[i]
			if b, ok := v.([]byte); ok {
				v = string(b)
			}
			if v != nil {
				switch k {
				case "counts":
					if raw, ok := v.(string); ok {
						v = json.RawMessage(raw)
					}
				case "version", "tagVersion", "profileVersion", "position", "sort", "sortOrder", "generation", "dataScale", "dataLength", "dataPrecision", "charLength", "totalCount", "businessCount", "technicalCount", "filledCount", "attempt", "tableCount", "columnCount", "declaredLength", "defaultLength", "internalPosition", "segmentPosition":
					n, err := strconv.Atoi(fmt.Sprint(v))
					if err != nil {
						return nil, err
					}
					v = n
				case "enabled", "nullable", "virtualColumn", "identityColumn", "hiddenColumn", "userGenerated", "defaultOnNull":
					v = fmt.Sprint(v) == "1"
				}
			}
			item[k] = v
		}
		items = append(items, item)
	}
	return items, rows.Err()
}
func assetOne(ctx context.Context, db queryDB, q string, args ...any) (gin.H, error) {
	rows, e := assetRows(ctx, db, q, args...)
	if e != nil {
		return nil, e
	}
	if len(rows) == 0 {
		return nil, sql.ErrNoRows
	}
	return rows[0], nil
}
func inTx(ctx context.Context, db *sql.DB, fn func(*sql.Tx) error) error {
	tx, e := db.BeginTx(ctx, nil)
	if e != nil {
		return e
	}
	defer tx.Rollback()
	if e = fn(tx); e != nil {
		return e
	}
	return tx.Commit()
}
func audit(ctx context.Context, tx *sql.Tx, scope, actor, kind, id, action string, before, after any) error {
	b, e := json.Marshal(before)
	if e != nil {
		return e
	}
	a, e := json.Marshal(after)
	if e != nil {
		return e
	}
	_, e = tx.ExecContext(ctx, "INSERT INTO asset_audit_events(scope_id,actor_id,target_type,target_id,action,before_json,after_json,result) VALUES(:1,:2,:3,:4,:5,:6,:7,'SUCCESS')", scope, actor, kind, id, action, auditJSON(b), auditJSON(a))
	return e
}

func auditJSON(b []byte) any {
	if string(b) == "null" {
		return nil
	}
	return textLob(string(b))
}
