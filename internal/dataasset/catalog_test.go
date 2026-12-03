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
