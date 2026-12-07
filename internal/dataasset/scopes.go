package dataasset

import (
	"context"
	"database/sql"
	"encoding/json"
	"fmt"
	"github.com/gin-gonic/gin"
	"os"
	"strconv"
	"strings"
)

const scopeFields = `TO_CHAR(s.id) "id", TO_CHAR(s.read_ds_id) "readDsId",TO_CHAR(s.write_ds_id) "writeDsId",s.owner "owner",s.access_path "accessPath",s.enabled "enabled",s.generation "generation",s.last_success_at "lastSuccessAt",s.version "version",s.target_fingerprint "targetFingerprint"`

func scopeInfo(ctx context.Context, db queryDB, s *Session, id string, lock bool) (gin.H, error) {
	var p params
	sql := "SELECT " + scopeFields + " FROM asset_scopes s WHERE s.id=" + p.bind(id) + " AND " + p.scope("s", s.Roles)
	if lock {
		sql += " FOR UPDATE OF s.generation"
	}
	return assetOne(ctx, db, sql, p...)
}
func scopes(c *gin.Context, s *Session) (any, error) {
	var p params
	w := p.scope("s", s.Roles)
	projection := scopeFields + `,(SELECT COUNT(*) FROM asset_tables t WHERE t.scope_id=s.id AND t.presence='PRESENT') "tableCount",(SELECT COUNT(*) FROM asset_columns c JOIN asset_tables t ON c.table_id=t.id WHERE t.scope_id=s.id AND t.presence='PRESENT' AND c.presence='PRESENT') "columnCount"`
	result, e := catPage(c, s.DB, projection, " FROM asset_scopes s WHERE "+w, "s.owner,s.id", p, 0, c.Query("cursor"))
	if e != nil {
		return nil, e
	}
	if s.Admin {
		for _, r := range result["items"].([]gin.H) {
			roles, e := assetRows(c.Request.Context(), s.DB, `SELECT TO_CHAR(role_id) "roleId",record_policy_json "recordPolicy" FROM asset_scope_roles WHERE scope_id=:1 ORDER BY role_id`, r["id"])
			if e != nil {
				return nil, e
			}
			for _, v := range roles {
				if str, ok := v["recordPolicy"].(string); ok {
					v["recordPolicy"] = json.RawMessage(str)
				}
			}
			r["roles"] = roles
		}
	}
	return result, nil
}

type scopeRole struct {
	RoleID       string
	RecordPolicy json.RawMessage
}
type scopeInput struct {
	ReadDsID, Owner, AccessPath string
	WriteDsID                   *string
	Enabled                     *bool
	Version                     int
	Roles                       *[]scopeRole
}

func fingerprint(ctx context.Context, s *Session, id, path string) (string, error) {
	src, done, e := s.Acquire(ctx, id)
	if e != nil {
		return "", e
	}
	defer done()
	return ReadFingerprint(ctx, src, path)
}
func validPolicy(raw json.RawMessage) error {
	if len(raw) == 0 || string(raw) == "null" {
		return nil
	}
	var v struct {
		Members map[string]struct {
			Columns   []string
			Relations []string
			Filters   []struct {
				ColumnID string
				Value    *string
			}
		}
	}
	dec := json.NewDecoder(strings.NewReader(string(raw)))
	dec.DisallowUnknownFields()
	if dec.Decode(&v) != nil || v.Members == nil {
		return invalid("记录授权应包含 members 与逐成员的 columns、relations、filters")
	}
	for id, m := range v.Members {
		if !validAssetID(id) || len(m.Columns) == 0 {
			return invalid("请指定成员和可见字段")
		}
		for _, id := range append(m.Columns, m.Relations...) {
			if !validAssetID(id) {
				return invalid("授权对象 ID 无效")
			}
		}
		for _, f := range m.Filters {
			if !validAssetID(f.ColumnID) || f.Value == nil {
				return invalid("行条件需要字段和值")
			}
		}
	}
	return nil
}
func validAssetID(s string) bool {
	v, e := strconv.ParseUint(s, 10, 64)
	return e == nil && v != 0 && s == strconv.FormatUint(v, 10)
}
func saveScope(c *gin.Context, s *Session) (any, error) {
	var b scopeInput
	if c.ShouldBindJSON(&b) != nil {
		return nil, invalid("范围参数无效")
	}
	ctx := c.Request.Context()
	id := c.Param("id")
	fresh := id == ""
	var readFP string
	if fresh {
		if b.Owner == "" || !validAssetID(b.ReadDsID) || len(b.Owner) > 128 {
			return nil, invalid("请选择读连接和 OWNER")
		}
		if b.AccessPath == "" {
			b.AccessPath = "DIRECT"
		}
		if _, e := dictionarySuffix(b.AccessPath); e != nil {
			return nil, invalid("访问路径无效")
		}
		var err error
		readFP, err = fingerprint(ctx, s, b.ReadDsID, b.AccessPath)
		if err != nil {
			return nil, err
		}
		schema := os.Getenv("DATA_ASSET_SCHEMA")
		if schema == "" {
			schema = "DATA_ASSET"
		}
		if b.Owner == strings.ToUpper(schema) {
			own, e := ReadFingerprint(ctx, s.DB, "DIRECT")
			if e != nil {
				return nil, e
			}
			if own == readFP {
				return nil, invalid("不能采集资产 Schema")
			}
		}
		if b.Roles == nil || len(*b.Roles) == 0 {
			return nil, invalid("请选择范围可访问角色")
		}
	}
	if b.Roles != nil {
		ids := []string{}
		seen := map[string]bool{}
		for _, r := range *b.Roles {
			if !validAssetID(r.RoleID) || seen[r.RoleID] {
				return nil, invalid("角色 ID 无效或重复")
			}
			seen[r.RoleID] = true
			ids = append(ids, r.RoleID)
			if e := validPolicy(r.RecordPolicy); e != nil {
				return nil, e
			}
		}
		if s.ValidateRoles != nil {
			if e := s.ValidateRoles(ctx, ids); e != nil {
				return nil, invalid("范围角色不存在或已停用")
			}
		}
	}
	e := inTx(ctx, s.DB, func(tx *sql.Tx) error {
		enabled := 1
		var write any
		if !fresh {
			old, e := scopeInfo(ctx, tx, s, id, true)
			if e != nil {
				return e
			}
			if old["version"] != b.Version {
				return stale("范围已更新")
			}
			readFP = fmt.Sprint(old["targetFingerprint"])
			write = old["writeDsId"]
			if old["enabled"] == false {
				enabled = 0
			}
			if b.Owner != "" && b.Owner != old["owner"] || b.ReadDsID != "" && b.ReadDsID != old["readDsId"] || b.AccessPath != "" && b.AccessPath != old["accessPath"] {
				return invalid("更换源对象或访问路径请新建范围")
			}
		}
		if b.WriteDsID != nil {
			write = nil
			if *b.WriteDsID != "" {
				fp, e := fingerprint(ctx, s, *b.WriteDsID, "DIRECT")
				if e != nil {
					return e
				}
				if fp != readFP {
					return invalid("写连接和读连接的目标数据库或 PDB 不同")
				}
				write = *b.WriteDsID
			}
		}
		if b.Enabled != nil {
			enabled = 0
			if *b.Enabled {
				enabled = 1
			}
		}
		if fresh {
			var n int64
			_, e := tx.ExecContext(ctx, "INSERT INTO asset_scopes(read_ds_id,write_ds_id,target_fingerprint,access_path,owner,enabled) VALUES(:1,:2,:3,:4,:5,:6) RETURNING id INTO :7", b.ReadDsID, write, readFP, b.AccessPath, b.Owner, enabled, sql.Out{Dest: &n})
			if e != nil {
				return e
			}
			id = fmt.Sprint(n)
		} else {
			if _, e := tx.ExecContext(ctx, "UPDATE asset_scopes SET enabled=:1,write_ds_id=:2,version=version+1 WHERE id=:3", enabled, write, id); e != nil {
				return e
			}
		}
		if b.Roles != nil {
			if _, e := tx.ExecContext(ctx, "DELETE FROM asset_scope_roles WHERE scope_id=:1", id); e != nil {
				return e
			}
			for _, r := range *b.Roles {
				if _, e := tx.ExecContext(ctx, "INSERT INTO asset_scope_roles(scope_id,role_id,record_policy_json) VALUES(:1,:2,:3)", id, r.RoleID, auditJSON(r.RecordPolicy)); e != nil {
					return e
				}
			}
		}
		return audit(ctx, tx, id, s.Actor, "SCOPE", id, "CONFIGURE", nil, b)
	})
	return gin.H{"id": id}, e
}
