package dataasset

import (
	"context"
	"fmt"
	"strconv"
	"strings"

	"github.com/gin-gonic/gin"
)

const catalogJoin = " FROM asset_tables t JOIN asset_scopes s ON s.id=t.scope_id "
const columnJoin = " FROM asset_columns c JOIN asset_tables t ON t.id=c.table_id JOIN asset_scopes s ON s.id=t.scope_id "

func effective(a string) string {
	return "CASE WHEN " + a + ".meaning_mode='CUSTOM' THEN " + a + ".local_text ELSE " + a + ".source_comment END"
}
func meaningFields(a string) string {
	return fmt.Sprintf(`TO_CHAR(%[1]s.id) "id", %[1]s.version "version", %[1]s.meaning_mode "mode",%[1]s.source_comment "sourceComment",%[1]s.base_comment "baseComment",%[1]s.local_text "localText",%[2]s "effectiveText",%[1]s.presence "presence"`, a, effective(a))
}

const tableFields = `s.owner "owner",TO_CHAR(s.id) "scopeId",t.table_name "tableName",t.tag_version "tagVersion"`
const visibility = `CASE WHEN c.hidden_column=1 AND c.user_generated=0 THEN 'TECHNICAL' WHEN c.hidden_column=1 THEN 'INVISIBLE' ELSE 'VISIBLE' END`
const colFields = `c.column_name "columnName",c.data_type "dataType",c.data_length "dataLength",c.char_length "charLength",c.char_col_decl_length "declaredLength",c.char_used "charUsed",c.data_precision "dataPrecision",c.data_scale "dataScale",c.nullable "nullable",` + visibility + ` "visibility"`

func markDiff(row gin.H) {
	switch {
	case row["mode"] != "CUSTOM" || row["sourceComment"] == row["localText"]:
		row["diffStatus"] = "IN_SYNC"
	case row["sourceComment"] != row["baseComment"]:
		row["diffStatus"] = "CONFLICT"
	default:
		row["diffStatus"] = "LOCAL_CHANGED"
	}
}
func catPage(c *gin.Context, db queryDB, projection, from, order string, p params, gen int64) (gin.H, error) {
	limit, e := strconv.Atoi(c.DefaultQuery("limit", "50"))
	if e != nil || limit < 1 || limit > 200 {
		return nil, invalid("每页数量范围为 1 至 200")
	}
	offset, e := strconv.Atoi(c.DefaultQuery("cursor", "0"))
	if c.Query("cursor") == "" {
		offset = 0
		e = nil
	}
	if e != nil || offset < 0 {
		return nil, invalid("分页位置无效")
	}
	if prior := c.Query("generation"); prior != "" && prior != strconv.FormatInt(gen, 10) {
		return nil, stale("目录已更新，请重新加载")
	}
	ctx := c.Request.Context()
	var total int
	if e = db.QueryRowContext(ctx, "SELECT COUNT(*) "+from, p...).Scan(&total); e != nil {
		return nil, e
	}
	rows, e := assetRows(ctx, db, "SELECT "+projection+from+" ORDER BY "+order+" OFFSET "+p.bind(offset)+" ROWS FETCH NEXT "+p.bind(limit)+" ROWS ONLY", p...)
	if e != nil {
		return nil, e
	}
	next := ""
	if offset+limit < total {
		next = strconv.Itoa(offset + limit)
	}
	for _, r := range rows {
		if _, ok := r["dataType"]; ok {
			r["typeSpec"] = typeSpec(r)
		}
		if _, ok := r["mode"]; ok {
			markDiff(r)
		}
	}
	return gin.H{"cursor": strconv.Itoa(offset), "items": rows, "total": total, "nextCursor": next, "generation": gen}, nil
}
func catGeneration(ctx context.Context, s *Session) (int64, error) {
	var p params
	where := p.scope("s", s.Roles)
	var g int64
	e := s.DB.QueryRowContext(ctx, "SELECT NVL(SUM(s.generation),0) FROM asset_scopes s WHERE "+where, p...).Scan(&g)
	return g, e
}
func contains(expr string, p *params, v string) string {
	return "INSTR(UPPER(" + expr + "),UPPER(" + p.bind(v) + "))>0"
}
func emptyMeaning(a string) string { return "NVL(LENGTH(TRIM(" + effective(a) + ")),0)=0" }
func tables(c *gin.Context, s *Session) (any, error) {
	var p params
	projection := tableFields + "," + meaningFields("t")
	from := catalogJoin
	q := strings.TrimSpace(c.Query("q"))
	if q != "" {
		from += " LEFT JOIN (SELECT c.table_id, MIN(c.id) AS matched_id FROM asset_columns c WHERE c.presence='PRESENT' AND " + visibility + "<>'TECHNICAL' AND (" + contains("c.column_name", &p, q) + " OR " + contains(effective("c"), &p, q) + ") GROUP BY c.table_id) hit ON hit.table_id=t.id "
		projection += `,TO_CHAR(hit.matched_id) "matchedColumnId"`
	}
	terms := []string{p.scope("s", s.Roles)}
	if q != "" {
		terms = append(terms, "("+contains("t.table_name", &p, q)+" OR "+contains(effective("t"), &p, q)+" OR hit.matched_id IS NOT NULL)")
	}
	if c.Query("presence") == "" {
		terms = append(terms, "t.identity_slot=0")
	}
	for _, f := range [][2]string{{"scopeId", "s.id"}, {"owner", "s.owner"}, {"readDsId", "s.read_ds_id"}, {"presence", "t.presence"}} {
		if v := c.Query(f[0]); v != "" {
			terms = append(terms, f[1]+"="+p.bind(v))
		}
	}
	if v := c.Query("tagId"); v != "" {
		terms = append(terms, "EXISTS (SELECT 1 FROM asset_table_tags b WHERE b.table_id=t.id AND b.tag_id IN (SELECT id FROM asset_tags START WITH id="+p.bind(v)+" CONNECT BY PRIOR id=parent_id))")
	}
	if c.Query("untagged") == "true" {
		terms = append(terms, "NOT EXISTS (SELECT 1 FROM asset_table_tags b WHERE b.table_id=t.id)")
	}
	business := " FROM asset_columns c WHERE c.table_id=t.id AND c.presence='PRESENT' AND " + visibility + "<>'TECHNICAL' AND "
	if c.Query("missingMeaning") == "true" {
		terms = append(terms, "("+emptyMeaning("t")+" OR EXISTS (SELECT 1"+business+emptyMeaning("c")+"))")
	}
	g, e := catGeneration(c.Request.Context(), s)
	if e != nil {
		return nil, e
	}
	result, e := catPage(c, s.DB, projection, from+" WHERE "+strings.Join(terms, " AND "), "s.id,t.table_name,t.id", p, g)
	if e != nil {
		return nil, e
	}
	after, e := catGeneration(c.Request.Context(), s)
	if e != nil {
		return nil, e
	}
	if g != after {
		return nil, stale("目录已更新，请重新加载")
	}
	return result, nil
}
func tableInfo(ctx context.Context, db queryDB, s *Session, id string) (gin.H, error) {
	var p params
	where := " WHERE t.id=" + p.bind(id) + " AND " + p.scope("s", s.Roles)
	r, e := assetOne(ctx, db, "SELECT "+tableFields+","+meaningFields("t")+`,s.generation "generation"`+catalogJoin+where, p...)
	if e == nil {
		markDiff(r)
	}
	return r, e
}
func tableDetails(c *gin.Context, s *Session) (any, error) {
	ctx := c.Request.Context()
	r, e := tableInfo(ctx, s.DB, s, c.Param("id"))
	if e != nil {
		return nil, e
	}
	counts, e := assetOne(ctx, s.DB, `SELECT COUNT(CASE WHEN `+visibility+`<>'TECHNICAL' THEN 1 END) "businessCount",COUNT(CASE WHEN `+visibility+`='TECHNICAL' THEN 1 END) "technicalCount",COUNT(CASE WHEN `+visibility+`<>'TECHNICAL' AND NOT (`+emptyMeaning("c")+`) THEN 1 END) "filledCount" FROM asset_columns c WHERE table_id=:1 AND presence='PRESENT'`, c.Param("id"))
	if e != nil {
		return nil, e
	}
	for k, v := range counts {
		r[k] = v
	}
	tags, e := assetRows(ctx, s.DB, `SELECT TO_CHAR(g.id) "id",g.name "name" FROM asset_table_tags b JOIN asset_tags g ON g.id=b.tag_id WHERE b.table_id=:1 ORDER BY g.sort_order,g.id`, r["id"])
	r["tags"] = tags
	return r, e
}
func columns(c *gin.Context, s *Session) (any, error) {
	t, e := tableInfo(c.Request.Context(), s.DB, s, c.Param("id"))
	if e != nil {
		return nil, e
	}
	var p params
	terms := []string{"c.table_id=" + p.bind(t["id"])}
	if q := c.Query("q"); q != "" {
		terms = append(terms, "("+contains("c.column_name", &p, q)+" OR "+contains(effective("c"), &p, q)+")")
	}
	if q := c.Query("visibility"); q == "BUSINESS" {
		terms = append(terms, visibility+"<>'TECHNICAL'")
	} else if q != "" {
		terms = append(terms, visibility+"="+p.bind(q))
	}
	if q := c.Query("presence"); q != "" {
		terms = append(terms, "c.presence="+p.bind(q))
	}
	if c.Query("missingMeaning") == "true" {
		terms = append(terms, emptyMeaning("c"))
	}
	from := " FROM asset_columns c WHERE " + strings.Join(terms, " AND ")
	order := "c.column_id NULLS LAST,c.internal_column_id,c.id"
	if focus := c.Query("focusId"); focus != "" {
		limit, e := strconv.Atoi(c.DefaultQuery("limit", "50"))
		if e != nil || limit < 1 || limit > 200 {
			return nil, invalid("每页数量无效")
		}
		fp := append(params(nil), p...)
		var n int
		e = s.DB.QueryRowContext(c.Request.Context(), "SELECT rn FROM (SELECT c.id,ROW_NUMBER() OVER(ORDER BY "+order+") rn"+from+") WHERE id="+fp.bind(focus), fp...).Scan(&n)
		if e != nil {
			return nil, e
		}
		u := c.Request.URL.Query()
		u.Set("cursor", strconv.Itoa((n-1)/limit*limit))
		c.Request.URL.RawQuery = u.Encode()
	}
	return catPage(c, s.DB, colFields+","+meaningFields("c"), from, order, p, int64(t["generation"].(int)))
}
func colDetail(c *gin.Context, s *Session) (any, error) {
	ctx := c.Request.Context()
	var p params
	from := columnJoin + " WHERE t.id=" + p.bind(c.Param("id")) + " AND c.id=" + p.bind(c.Param("col")) + " AND " + p.scope("s", s.Roles)
	r, e := assetOne(ctx, s.DB, "SELECT "+colFields+","+meaningFields("c")+`,c.column_id "position",c.internal_column_id "internalPosition",c.segment_column_id "segmentPosition",c.qualified_col_name "qualifiedColName",c.data_type_owner "dataTypeOwner",c.data_type_mod "dataTypeMod",c.collation "collation",c.character_set_name "characterSetName",c.user_generated "userGenerated",c.hidden_column "hiddenColumn",c.default_length "defaultLength",c.virtual_column "virtualColumn",c.identity_column "identityColumn",c.default_expression "defaultExpression",c.virtual_expression "virtualExpression",c.identity_generation_type "identityGenerationType",c.identity_sequence_name "identitySequenceName",c.identity_options "identityOptions",c.default_on_null "defaultOnNull",c.expression_read_state "readState"`+from, p...)
	if e != nil {
		return nil, e
	}
	markDiff(r)
	r["typeSpec"] = typeSpec(r)
	generation := gin.H{}
	for _, k := range []string{"virtualColumn", "identityColumn", "defaultLength", "defaultExpression", "virtualExpression", "defaultOnNull", "identityGenerationType", "identitySequenceName", "identityOptions", "readState"} {
		generation[k] = r[k]
	}
	r["generationInfo"] = generation
	if e = columnMemberships(ctx, s, r); e != nil {
		return nil, e
	}
	r["profile"], e = readProfile(ctx, s.DB, c.Param("col"))
	return r, e
}
