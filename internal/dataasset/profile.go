package dataasset

import (
	"context"
	"database/sql"
	"encoding/json"
	"fmt"
	"github.com/gin-gonic/gin"
	"strings"
)

var profileAttributes = [][2]string{{"shortName", "short_name"}, {"unit", "unit"}, {"formatHint", "format_hint"}, {"businessDefinition", "business_definition"}, {"nullMeaning", "null_meaning"}, {"valueRule", "value_rule"}, {"sourceNote", "source_note"}, {"exampleText", "example_text"}, {"stewardId", "steward_id"}}

func readProfile(ctx context.Context, db queryDB, col string) (gin.H, error) {
	fields := []string{`profile_version "profileVersion"`}
	for _, f := range profileAttributes {
		fields = append(fields, fmt.Sprintf(`%s "%s"`, f[1], f[0]))
	}
	r, e := assetOne(ctx, db, "SELECT "+strings.Join(fields, ",")+" FROM asset_column_profiles WHERE column_id=:1", col)
	if e == sql.ErrNoRows {
		return gin.H{"profileVersion": 0, "enumValues": []gin.H{}}, nil
	}
	if e != nil {
		return nil, e
	}
	r["enumValues"], e = assetRows(ctx, db, `SELECT code "code",label "label",sort_order "sortOrder",note "note" FROM asset_column_enum_values WHERE column_id=:1 ORDER BY sort_order,code`, col)
	return r, e
}
func saveProfile(c *gin.Context, s *Session) (any, error) {
	var body struct {
		ProfileVersion int
		Changes        map[string]json.RawMessage
	}
	if c.ShouldBindJSON(&body) != nil || len(body.Changes) == 0 {
		return nil, invalid("请提供要保存的业务资料")
	}
	ctx := c.Request.Context()
	col := c.Param("col")
	var out gin.H
	err := inTx(ctx, s.DB, func(tx *sql.Tx) error {
		t, e := tableInfo(ctx, tx, s, c.Param("id"))
		if e != nil {
			return e
		}
		var id string
		if e = tx.QueryRowContext(ctx, "SELECT id FROM asset_columns WHERE id=:1 AND table_id=:2 FOR UPDATE", col, c.Param("id")).Scan(&id); e != nil {
			return e
		}
		old, e := readProfile(ctx, tx, col)
		if e != nil {
			return e
		}
		if old["profileVersion"] != body.ProfileVersion {
			return stale("字段业务资料已更新")
		}
		if body.ProfileVersion == 0 {
			if _, e = tx.ExecContext(ctx, "INSERT INTO asset_column_profiles(column_id,profile_version) VALUES(:1,0)", col); e != nil {
				return e
			}
		}
		var p params
		set := []string{"profile_version=profile_version+1", "updated_at=SYSTIMESTAMP", "updated_by=" + p.bind(s.Actor)}
		for _, f := range profileAttributes {
			v, ok := body.Changes[f[0]]
			if !ok {
				continue
			}
			var text *string
			if json.Unmarshal(v, &text) != nil {
				return invalid("资料属性应为文本或空值")
			}
			var value any = text
			switch f[0] {
			case "businessDefinition", "nullMeaning", "valueRule", "sourceNote", "exampleText":
				if text != nil {
					value = textLob(*text)
				}
			}
			set = append(set, f[1]+"="+p.bind(value))
			delete(body.Changes, f[0])
		}
		if v, ok := body.Changes["enumValues"]; ok {
			var items []struct {
				Code, Label, Note string
				SortOrder         int
			}
			if json.Unmarshal(v, &items) != nil || items == nil {
				return invalid("枚举项必须为数组")
			}
			if _, e = tx.ExecContext(ctx, "DELETE FROM asset_column_enum_values WHERE column_id=:1", col); e != nil {
				return e
			}
			seen := map[string]bool{}
			for _, i := range items {
				if i.Code == "" || i.Label == "" || seen[i.Code] {
					return invalid("枚举代码须唯一且有显示名称")
				}
				seen[i.Code] = true
				if _, e = tx.ExecContext(ctx, "INSERT INTO asset_column_enum_values(column_id,code,label,sort_order,note) VALUES(:1,:2,:3,:4,:5)", col, i.Code, i.Label, i.SortOrder, textLob(i.Note)); e != nil {
					return e
				}
			}
			delete(body.Changes, "enumValues")
		}
		if len(body.Changes) != 0 {
			return invalid("业务资料含未知属性")
		}
		if _, e = tx.ExecContext(ctx, "UPDATE asset_column_profiles SET "+strings.Join(set, ",")+" WHERE column_id="+p.bind(col), p...); e != nil {
			return e
		}
		out, e = readProfile(ctx, tx, col)
		if e != nil {
			return e
		}
		return audit(ctx, tx, fmt.Sprint(t["scopeId"]), s.Actor, "COLUMN", col, "PROFILE", old, out)
	})
	return out, err
}
