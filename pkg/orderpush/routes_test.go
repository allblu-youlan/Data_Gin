package orderpush

import (
	"strings"
	"testing"
)

func TestRouteConfigMatchesEachSourceAndStoreIndependently(t *testing.T) {
	cfg, err := (RouteConfig{Routes: []Route{
		{Source: SourceBojun, Store: " old ", Code: "former", Name: "原店", Method: "panlong"},
		{Source: SourceBojun, Store: " old ", Code: "east", Name: " 东店 ", Method: "panlong", Enabled: true, Params: map[string]string{"terminal_number": " 007 "}},
		{Source: SourceBojun, Store: "B", Code: "west", Name: "西店", Method: "panlong", Enabled: true, Params: map[string]string{"terminal_number": "008"}},
		{Source: SourceQimai, Store: "Old", Code: "qimai", Name: "企迈店", Method: MethodXian, Status: "70", Enabled: true, Params: map[string]string{"shop_id": "09"}},
	}}).Normalized()
	if err != nil {
		t.Fatal(err)
	}
	r, ok := cfg.ForStore(SourceBojun, " oLd ")
	if !ok || r.Name != "东店" || r.Store != "OLD" || r.Code != "east" || r.Params["terminal_number"] != "007" {
		t.Fatalf("wrong store %+v", r)
	}
	if r, ok = cfg.ForStore(SourceBojun, "b"); !ok || r.Params["terminal_number"] != "008" {
		t.Fatalf("second branch %+v", r)
	}
	if r, ok = cfg.ForStore(SourceQimai, "OLD"); !ok || r.Code != "qimai" || r.Store != "Old" {
		t.Fatalf("wrong source %+v", r)
	}
	if _, ok = cfg.ForStore(SourceBojun, "unknown"); ok {
		t.Fatal("unmatched store routed")
	}
}

func TestRouteConfigRejectsAmbiguousOrUnsafeRoutes(t *testing.T) {
	first := Route{Source: SourceBojun, Store: "ABC", Code: "store1", Name: "一店", Method: "panlong", Enabled: true}
	for _, tt := range []struct {
		name   string
		change func(*Route)
	}{
		{"duplicate target", func(r *Route) { r.Code = "STORE1" }},
		{"duplicate store", func(r *Route) { r.Store = " abc " }},
		{"missing source store", func(r *Route) { r.Store = " " }},
		{"unknown method", func(r *Route) { r.Method = "unregistered" }},
		{"unsupported source", func(r *Route) { r.Source = SourceQimai; r.Status = "70" }},
		{"missing mall item", func(r *Route) { r.Method = MethodHenglong; r.Params = map[string]string{"mall_store_code": "10"} }},
		{"credential", func(r *Route) { r.Params = map[string]string{"app_secret": "test"} }},
		{"wrong environment domain", func(r *Route) { r.Params = map[string]string{"env_prefix": "DATABASE"} }},
		{"untrusted endpoint", func(r *Route) { r.Params = map[string]string{"url": "https://example.invalid"} }},
	} {
		t.Run(tt.name, func(t *testing.T) {
			second := Route{Source: SourceBojun, Store: "DEF", Code: "store2", Name: "二店", Method: "panlong", Enabled: true}
			tt.change(&second)
			if _, err := (RouteConfig{Routes: []Route{first, second}}).Normalized(); err == nil {
				t.Fatal("invalid route accepted")
			}
		})
	}
}

func TestQimaiNameLeavesRoomForDeliveryLogPrefix(t *testing.T) {
	cfg := RouteConfig{Routes: []Route{{Code: "q", Name: strings.Repeat("店", 98), Source: SourceQimai, Method: MethodXian}}}
	if _, err := cfg.Normalized(); err == nil {
		t.Fatal("oversized prefixed delivery name accepted")
	}
}
