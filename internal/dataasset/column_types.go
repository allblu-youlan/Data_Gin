package dataasset

import (
	"context"
	"fmt"
	"github.com/gin-gonic/gin"
	"strings"
)

func typeSpec(r gin.H) string {
	typ, _ := r["dataType"].(string)
	precision, scale := r["dataPrecision"], r["dataScale"]
	switch typ {
	case "FLOAT":
		if precision != nil {
			return fmt.Sprintf("FLOAT(%v)", precision)
		}
	case "NUMBER":
		if scale != nil {
			if precision == nil {
				precision = "*"
			}
			return fmt.Sprintf("NUMBER(%v,%v)", precision, scale)
		}
		if precision != nil {
			return fmt.Sprintf("NUMBER(%v)", precision)
		}
	case "VARCHAR2", "CHAR", "NVARCHAR2", "NCHAR":
		n := r["declaredLength"]
		sem := ""
		if strings.HasPrefix(typ, "N") {
			if n == nil {
				n = r["charLength"]
			}
		} else if r["charUsed"] == "C" {
			sem = " CHAR"
			if n == nil {
				n = r["charLength"]
			}
		} else if r["charUsed"] == "B" {
			sem = " BYTE"
			if n == nil {
				n = r["dataLength"]
			}
		}
		if n != nil {
			return fmt.Sprintf("%s(%v%s)", typ, n, sem)
		}
	}
	return typ
}
func columnMemberships(ctx context.Context, s *Session, r gin.H) error {
	constraints, e := assetRows(ctx, s.DB, `SELECT TO_CHAR(a.id) "id",a.constraint_name "name",a.constraint_type "type",v.position "position",a.status "status",a.validated "validated",a.deferrable_state "deferrable",a.deferred_state "deferred",a.delete_rule "deleteRule",a.search_condition "expression",a.r_owner "parentOwner",a.r_constraint_name "parentConstraint",a.index_owner "indexOwner",a.index_name "indexName" FROM asset_constraint_columns v JOIN asset_constraints a ON a.id=v.constraint_id WHERE v.column_id=:1 ORDER BY a.id,v.position`, r["id"])
	if e != nil {
		return e
	}
	for _, g := range constraints {
		members, e := assetRows(ctx, s.DB, `SELECT TO_CHAR(v.column_id) "columnId",v.column_name "columnName",v.position "position" FROM asset_constraint_columns v WHERE v.constraint_id=:1 ORDER BY v.position NULLS LAST,v.column_name`, g["id"])
		if e != nil {
			return e
		}
		g["members"] = members
		if g["type"] == "R" {
			var p params
			sql := `SELECT TO_CHAR(c.column_id) "columnId",c.column_name "columnName",c.position "position",t.table_name "tableName" FROM asset_constraints fk JOIN asset_scopes fs ON fs.id=fk.scope_id JOIN asset_constraints pk ON pk.owner=fk.r_owner AND pk.constraint_name=fk.r_constraint_name JOIN asset_scopes s ON s.id=pk.scope_id AND s.target_fingerprint=fs.target_fingerprint JOIN asset_tables t ON t.id=pk.table_id JOIN asset_constraint_columns c ON c.constraint_id=pk.id WHERE fk.id=` + p.bind(g["id"]) + " AND t.presence='PRESENT' AND " + p.scope("s", s.Roles) + " ORDER BY s.id,c.position"
			g["parentMembers"], e = assetRows(ctx, s.DB, sql, p...)
			if e != nil {
				return e
			}
		}
	}
	r["constraints"] = constraints
	indexes, e := assetRows(ctx, s.DB, `SELECT TO_CHAR(a.id) "id",a.index_name "name",a.index_type "type",a.uniqueness "uniqueness",a.status "status",a.visibility "visibility",v.position "position",v.descend "direction",v.column_expression "expression" FROM asset_index_columns v JOIN asset_indexes a ON a.id=v.index_id WHERE v.column_id=:1 ORDER BY a.id,v.position`, r["id"])
	if e != nil {
		return e
	}
	for _, g := range indexes {
		g["members"], e = assetRows(ctx, s.DB, `SELECT TO_CHAR(column_id) "columnId",column_name "columnName",position "position",descend "direction",column_expression "expression" FROM asset_index_columns WHERE index_id=:1 ORDER BY position`, g["id"])
		if e != nil {
			return e
		}
	}
	r["indexes"] = indexes
	r["partitionKeys"], e = assetRows(ctx, s.DB, `SELECT key_level "level",position "position",column_name "name" FROM asset_partition_keys WHERE column_id=:1 ORDER BY key_level,position`, r["id"])
	return e
}
