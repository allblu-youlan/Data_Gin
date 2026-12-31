package orderpush

import (
	"fmt"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"unicode/utf8"
)

const (
	SourceYouzan   = "youzan"
	MethodKerry    = "kerry"
	MethodSyandata = "syandata"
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
	Key      string   `json:"key"`
	Label    string   `json:"label"`
	Required bool     `json:"required"`
	Sources  []string `json:"sources,omitempty"`
}

type Method struct {
	Code    string        `json:"code"`
	Name    string        `json:"name"`
	Sources []string      `json:"sources"`
	Fields  []MethodField `json:"fields"`
}

func Methods() []Method { return methodsForDelivery(QimaiTableDeliveryRequested()) }

func methodsForDelivery(tableDelivery bool) []Method {
	bojun := []string{SourceBojun}
	qimai := []string{SourceQimai}
	both := []string{SourceBojun, SourceQimai}
	profile := MethodField{"env_prefix", "凭据环境变量前缀", true, bojun}
	refund := MethodField{"refund_status", "退款状态", tableDelivery, qimai}
	methods := []Method{
		{MethodHenglong, "恒隆销售", []string{SourceBojun, SourceQimai, SourceYouzan}, []MethodField{
			{"mall_store_code", "商场店铺编码", true, nil}, {"mall_item_code", "商场商品编码", true, nil}, refund,
		}},
		{MethodXian, "西岸销售", qimai, []MethodField{
			{"shop_id", "上报店铺 ID", true, nil}, {"shop_name", "上报店名（默认使用店铺名）", false, nil},
			{"xian_app_secret_env", "密钥环境变量名", false, nil}, {"xian_url_env", "接口地址环境变量名", false, nil}, refund,
		}},
		{MethodKerry, "Kerry / esPOS", both, []MethodField{
			profile, {"mall_store_code", "商场店铺编码", false, bojun}, {"mall_item_code", "商场商品编码", false, bojun},
			{"location_code", "位置编码", false, bojun}, {"till_id", "收银机号", false, bojun}, {"cashier", "收银员", false, bojun}, {"staff_code", "员工编码", false, bojun},
			{"kerry_env_prefix", "Kerry 凭据环境变量前缀", true, qimai}, refund,
		}},
		{MethodSyandata, "Syandata", bojun, []MethodField{profile, {"terminal_number", "终端号", false, nil}}},
		{"qiantan", "门店分店销售接口", bojun, []MethodField{
			profile, {"shop_id", "店铺 ID", false, nil}, {"branch_id", "分店 ID", false, nil}, {"num", "终端编号", false, nil},
		}},
		{"shangsheng", "GID / MID / VSN 销售接口", bojun, []MethodField{
			profile, {"gid", "集团编码 GID", false, nil}, {"mid", "商户编码 MID", false, nil}, {"vsn", "终端编号 VSN", false, nil},
		}},
		{"xinjia_center", "租户销售接口", bojun, []MethodField{
			profile, {"mall_store_code", "商场店铺编码", false, nil}, {"product_code", "商品编码", false, nil}, {"tenant_code", "租户编码", false, nil},
		}},
	}
	for i, m := range methods {
		if slices.Contains(m.Sources, SourceBojun) {
			methods[i].Fields = append(m.Fields, MethodField{"recover_pending", "补传当日待推订单", false, bojun})
			if m.Code != MethodHenglong {
				methods[i].Fields = append(methods[i].Fields, MethodField{"use_completed_at", "使用订单完成时间", false, bojun})
			}
		}
	}
	return methods
}

var (
	routeCodePattern  = regexp.MustCompile(`^[a-zA-Z0-9_.-]{1,100}$`)
	envPrefixPattern  = regexp.MustCompile(`^SHANGHAI_[A-Z0-9][A-Z0-9_]{0,79}$`)
	bojunKerryPattern = regexp.MustCompile(`^BOJUN_KERRY_[A-Z0-9][A-Z0-9_]{0,79}$`)
	qimaiKerryPattern = regexp.MustCompile(`^QIMAI_KERRY_[A-Z0-9][A-Z0-9_]{0,79}$`)
	xianEnvPattern    = regexp.MustCompile(`^(QIMAI_XIAN_|XIAN_)[A-Z0-9_]{1,80}$`)
)

func (cfg RouteConfig) Normalized() (RouteConfig, error) {
	return cfg.normalized(Methods())
}

// Stored snapshots must remain readable after a delivery mode change.
// QimaiTableTarget checks the new mode's requirements before sending.
func (cfg RouteConfig) NormalizedSnapshot() (RouteConfig, error) {
	return cfg.normalized(methodsForDelivery(false))
}

func (cfg RouteConfig) normalized(catalog []Method) (RouteConfig, error) {
	if cfg.Routes == nil {
		return RouteConfig{}, fmt.Errorf("请提供店铺路由列表")
	}
	methods := map[string]Method{}
	for _, m := range catalog {
		methods[m.Code] = m
	}
	identities := map[string]bool{}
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
		}
		if r.Source != SourceQimai {
			r.Status = ""
		}
		if r.Enabled {
			if r.Store == "" || (r.Source == SourceQimai && r.Status == "") {
				return RouteConfig{}, fmt.Errorf("%s 缺少来源店铺编码或订单状态", r.Name)
			}
			if r.Source == SourceYouzan {
				id, err := strconv.ParseInt(r.Store, 10, 64)
				if err != nil || id <= 0 || strconv.FormatInt(id, 10) != r.Store {
					return RouteConfig{}, fmt.Errorf("%s 的有赞店铺 ID 无效", r.Name)
				}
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
		if r.Source == SourceQimai && r.Enabled {
			field := map[string]string{MethodHenglong: "mall_store_code", MethodXian: "shop_id", MethodKerry: "kerry_env_prefix"}[r.Method]
			identity := r.Method + ":" + strings.ToUpper(params[field])
			if identities[identity] {
				return RouteConfig{}, fmt.Errorf("%s 的商场身份已用于其他企迈店铺", r.Name)
			}
			identities[identity] = true
		}
		r.Params = params
		normalized.Routes = append(normalized.Routes, r)
	}
	return normalized, nil
}

func normalizeParams(r Route, m Method) (map[string]string, error) {
	params := make(map[string]string, len(r.Params))
	for _, f := range m.Fields {
		if len(f.Sources) > 0 && !slices.Contains(f.Sources, r.Source) {
			continue
		}
		v, provided := r.Params[f.Key]
		v = strings.TrimSpace(v)
		if r.Enabled && f.Required && v == "" {
			return nil, fmt.Errorf("%s 缺少%s", r.Name, f.Label)
		}
		if v != "" {
			switch f.Key {
			case "recover_pending", "use_completed_at":
				if v != "true" && v != "false" {
					return nil, fmt.Errorf("%s 的%s无效", r.Name, f.Label)
				}
			case "kerry_env_prefix":
				if !qimaiKerryPattern.MatchString(v) {
					return nil, fmt.Errorf("%s 的企迈凭据前缀无效", r.Name)
				}
			case "xian_app_secret_env", "xian_url_env":
				if !xianEnvPattern.MatchString(v) || (f.Key == "xian_url_env" && !strings.HasSuffix(v, "_URL")) || (f.Key == "xian_app_secret_env" && !strings.HasSuffix(v, "_SECRET")) {
					return nil, fmt.Errorf("%s 的环境变量名无效", r.Name)
				}
			case "env_prefix":
				if !envPrefixPattern.MatchString(v) && !(r.Method == MethodKerry && bojunKerryPattern.MatchString(v)) {
					return nil, fmt.Errorf("%s 的环境变量前缀无效", r.Name)
				}
			}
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
