package dataasset

import (
	"github.com/gin-gonic/gin"
	"testing"
)

func TestMeaningDiff(t *testing.T) {
	for _, tt := range []struct {
		mode                string
		source, base, local any
		status              string
	}{
		{"FOLLOW", nil, nil, nil, "IN_SYNC"}, {"CUSTOM", "地区", "地区", "销售区域名称", "LOCAL_CHANGED"}, {"CUSTOM", "区域", "地区", "销售区域名称", "CONFLICT"}, {"CUSTOM", "销售区域名称", "地区", "销售区域名称", "IN_SYNC"},
	} {
		r := gin.H{"mode": tt.mode, "sourceComment": tt.source, "baseComment": tt.base, "localText": tt.local}
		markDiff(r)
		if r["diffStatus"] != tt.status {
			t.Fatal(r)
		}
	}
}
func TestEmptyScopeDenies(t *testing.T) {
	var p params
	if p.scope("s", nil) != "1=0" || len(p) != 0 {
		t.Fatal(p)
	}
	_ = p.scope("s", []string{"7", "9"})
	if len(p) != 2 || p[1] != "9" {
		t.Fatal(p)
	}
}
func TestTypeSpecKeepsDeclaredParameters(t *testing.T) {
	for _, tt := range []struct {
		r    gin.H
		want string
	}{
		{gin.H{"dataType": "NUMBER"}, "NUMBER"}, {gin.H{"dataType": "NUMBER", "dataPrecision": 12, "dataScale": 0}, "NUMBER(12,0)"}, {gin.H{"dataType": "NUMBER", "dataScale": -2}, "NUMBER(*,-2)"}, {gin.H{"dataType": "FLOAT", "dataPrecision": 22}, "FLOAT(22)"}, {gin.H{"dataType": "VARCHAR2", "charUsed": "C", "charLength": 30, "dataLength": 120}, "VARCHAR2(30 CHAR)"}, {gin.H{"dataType": "VARCHAR2", "charUsed": "B", "declaredLength": 30}, "VARCHAR2(30 BYTE)"}, {gin.H{"dataType": "TIMESTAMP(6) WITH LOCAL TIME ZONE"}, "TIMESTAMP(6) WITH LOCAL TIME ZONE"},
	} {
		if got := typeSpec(tt.r); got != tt.want {
			t.Fatal(got, tt.want)
		}
	}
}
