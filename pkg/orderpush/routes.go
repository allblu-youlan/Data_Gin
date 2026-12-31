package orderpush

import (
	"fmt"
	"regexp"
	"slices"
	"strings"
	"unicode/utf8"
)

const (
	SourceBojun    = "bojun"
	SourceQimai    = "qimai"
	MethodHenglong = "henglong"
	MethodXian     = "xian"
)

// Route separates the source store, the delivery identity used for logs and
// policies, and the reusable provider method. Params contains no credentials.
type Route struct {
	Code    string            `json:"code"`
	Name    string            `json:"name"`
	Source  string            `json:"source"`
	Store   string            `json:"store_code"`
	Method  string            `json:"method"`
	Status  string            `json:"status"`
	Enabled bool              `json:"enabled"`
	Params  map[string]string `json:"params"`
}

type RouteConfig struct {
	Routes     []Route `json:"routes"`
	Configured bool    `json:"-"`
}

type MethodField struct {
	Key      string `json:"key"`
	Label    string `json:"label"`
	Required bool   `json:"required"`
}

type Method struct {
	Code    string        `json:"code"`
	Name    string        `json:"name"`
	Sources []string      `json:"sources"`
	Fields  []MethodField `json:"fields"`
}

func Methods() []Method {
	profile := MethodField{"env_prefix", "环境变量前缀（SHANGHAI_ 开头）", false}
	terminal := []MethodField{{"terminal_number", "终端号", false}, profile}
	return []Method{
		{MethodHenglong, "恒隆销售", []string{SourceBojun, SourceQimai}, []MethodField{
			{"mall_store_code", "商场店铺编码", true}, {"mall_item_code", "商场商品编码", true},
		}},
		{MethodXian, "西岸销售", []string{SourceQimai}, []MethodField{
			{"shop_id", "西岸店铺 ID", true}, {"shop_name", "上报店名（默认使用店铺名）", false},
		}},
		{"jialicheng", "嘉里城 · Kerry", []string{SourceBojun}, []MethodField{
			{"mall_store_code", "商场店铺编码", false}, {"mall_item_code", "商场商品编码", false},
			{"location_code", "位置编码", false}, {"till_id", "收银机号", false}, {"cashier", "收银员", false}, {"staff_code", "员工编码", false}, profile,
		}},
		{"panlong", "蟠龙 · Syandata", []string{SourceBojun}, terminal},
		{"xintiandi", "新天地 · Syandata", []string{SourceBojun}, terminal},
		{"qiantan", "前滩销售", []string{SourceBojun}, []MethodField{
			{"shop_id", "店铺 ID", false}, {"branch_id", "分店 ID", false}, {"num", "终端编号", false}, profile,
		}},
		{"shangsheng", "上生新所销售", []string{SourceBojun}, []MethodField{
			{"gid", "集团编码 GID", false}, {"mid", "商户编码 MID", false}, {"vsn", "终端编号 VSN", false}, profile,
		}},
		{"xinjia_center", "新嘉中心销售", []string{SourceBojun}, []MethodField{
			{"mall_store_code", "商场店铺编码", false}, {"product_code", "商品编码", false}, {"tenant_code", "租户编码", false}, profile,
		}},
	}
}

var (
	routeCodePattern = regexp.MustCompile(`^[a-zA-Z0-9_.-]{1,100}$`)
	envPrefixPattern = regexp.MustCompile(`^SHANGHAI_[A-Z0-9][A-Z0-9_]{0,79}$`)
)

func (cfg RouteConfig) Normalized() (RouteConfig, error) {
	if cfg.Routes == nil {
		return RouteConfig{}, fmt.Errorf("请提供店铺路由列表")
	}
	methods := map[string]Method{}
	for _, m := range Methods() {
		methods[m.Code] = m
	}
	codes, stores := map[string]bool{}, map[string]bool{}
	normalized := RouteConfig{Routes: make([]Route, 0, len(cfg.Routes)), Configured: true}
	for i, r := range cfg.Routes {
		r.Code = strings.TrimSpace(r.Code)
		r.Name = strings.TrimSpace(r.Name)
		r.Store = strings.TrimSpace(r.Store)
		r.Status = strings.TrimSpace(r.Status)
		nameLimit := 100
		if r.Source == SourceQimai {
			nameLimit -= utf8.RuneCountInString("企迈-")
		}
		if !routeCodePattern.MatchString(r.Code) || r.Name == "" || utf8.RuneCountInString(r.Name) > nameLimit {
			return RouteConfig{}, fmt.Errorf("第 %d 行店铺名或目标编码无效", i+1)
		}
		if codes[strings.ToLower(r.Code)] {
			return RouteConfig{}, fmt.Errorf("目标编码 %s 重复", r.Code)
		}
		codes[strings.ToLower(r.Code)] = true
		method, ok := methods[r.Method]
		if !ok || !slices.Contains(method.Sources, r.Source) {
			return RouteConfig{}, fmt.Errorf("%s 的推送方法与来源不匹配", r.Name)
		}
		if r.Source == SourceBojun {
			r.Store = strings.ToUpper(r.Store)
			r.Status = ""
		}
		if r.Enabled {
			if r.Store == "" || (r.Source == SourceQimai && r.Status == "") {
				return RouteConfig{}, fmt.Errorf("%s 缺少来源店铺编码或订单状态", r.Name)
			}
			key := r.Source + ":" + strings.ToUpper(r.Store)
			if stores[key] {
				return RouteConfig{}, fmt.Errorf("%s 在同一来源有多条已启用的路由", r.Store)
			}
			stores[key] = true
		}
		params, err := normalizeParams(r, method)
		if err != nil {
			return RouteConfig{}, err
		}
		r.Params = params
		normalized.Routes = append(normalized.Routes, r)
	}
	return normalized, nil
}

func normalizeParams(r Route, m Method) (map[string]string, error) {
	params := make(map[string]string, len(r.Params))
	for _, f := range m.Fields {
		v, provided := r.Params[f.Key]
		v = strings.TrimSpace(v)
		if r.Enabled && f.Required && v == "" {
			return nil, fmt.Errorf("%s 缺少%s", r.Name, f.Label)
		}
		if f.Key == "env_prefix" && v != "" && !envPrefixPattern.MatchString(v) {
			return nil, fmt.Errorf("%s 的环境变量前缀无效", r.Name)
		}
		if r.Method == MethodHenglong && strings.ContainsAny(v, "<>&") {
			return nil, fmt.Errorf("%s 的%s包含无效字符", r.Name, f.Label)
		}
		if provided {
			params[f.Key] = v
		}
	}
	if len(params) != len(r.Params) {
		return nil, fmt.Errorf("%s 包含该推送方法不支持的参数", r.Name)
	}
	return params, nil
}

func (cfg RouteConfig) ForStore(source, store string) (Route, bool) {
	store = strings.TrimSpace(store)
	for _, r := range cfg.Routes {
		if r.Enabled && r.Source == source && strings.EqualFold(r.Store, store) {
			return r, true
		}
	}
	return Route{}, false
}
