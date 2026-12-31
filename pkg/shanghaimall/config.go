package shanghaimall

import (
	"net/http"
	"os"
	"strconv"
	"strings"
	"time"

	"gin-biz-web-api/pkg/config"
)

type syandataConfig struct {
	URL            string
	AppKey         string
	AppID          string
	AppSecret      string
	TerminalNumber string
	Client         *http.Client
}

type xianConfig struct {
	TokenURL string
	PostURL  string
	Account  string
	Password string
	ShopID   string
	BranchID string
	Num      string
	Client   *http.Client
}

type shangshengConfig struct {
	URL    string
	GID    string
	MID    string
	VSN    string
	Client *http.Client
}

type kerryConfig struct {
	LoginURL       string
	SalesURL       string
	ProgramName    string
	DeviceID       string
	ActivationCode string
	LocationCode   string
	ItemCode       string
	Cashier        string
	StoreCode      string
	TillID         string
	StaffCode      string
	TenderCode     string
	Client         *http.Client
}

type xinjiaCenterConfig struct {
	URL           string
	ProductCode   string
	StoreCode     string
	TenantCode    string
	Authorization string
	Client        *http.Client
	Now           func() time.Time
}

type storeSettings struct {
	prefix string
	params map[string]string
}

func newStoreSettings(target Target, params map[string]string) storeSettings {
	prefix := params["env_prefix"]
	if prefix == "" {
		prefix = "SHANGHAI_" + strings.ToUpper(string(target))
	}
	return storeSettings{prefix: prefix, params: params}
}

func (s storeSettings) env(suffix, fallback string) string {
	// A separate profile may never inherit credentials or identifiers from another store.
	if s.params["env_prefix"] != "" && suffix != "KERRY_TENDER_CODE" {
		fallback = ""
	}
	return envString(s.prefix+"_"+suffix, fallback)
}

func (s storeSettings) field(name, suffix, fallback string) string {
	if v := s.params[name]; v != "" {
		return v
	}
	return s.env(suffix, fallback)
}

func (s storeSettings) syandata() syandataConfig {
	return syandataConfig{
		URL:            s.env("SYANDATA_URL", config.GetString("ShanghaiMall.Syandata.URL", "http://api.syandata.com/oapi/rest")),
		AppKey:         s.env("SYANDATA_APP_KEY", ""),
		AppID:          s.env("SYANDATA_APP_ID", ""),
		AppSecret:      s.env("SYANDATA_APP_SECRET", ""),
		TerminalNumber: s.field("terminal_number", "SYANDATA_TERMINAL_NUMBER", ""),
		Client:         defaultClient(),
	}
}

func (s storeSettings) qiantan() xianConfig {
	return xianConfig{
		TokenURL: s.env("XIAN_TOKEN_URL", config.GetString("ShanghaiMall.Qiantan.TokenURL", "")),
		PostURL:  s.env("XIAN_POST_URL", config.GetString("ShanghaiMall.Qiantan.PostURL", "")),
		Account:  s.env("XIAN_ACCOUNT", ""),
		Password: s.env("XIAN_PASSWORD", ""),
		ShopID:   s.field("shop_id", "XIAN_SHOP_ID", ""),
		BranchID: s.field("branch_id", "XIAN_BRANCH_ID", ""),
		Num:      s.field("num", "XIAN_NUM", ""),
		Client:   defaultClient(),
	}
}

func (s storeSettings) shangsheng() shangshengConfig {
	return shangshengConfig{
		URL:    s.env("URL", config.GetString("ShanghaiMall.Shangsheng.URL", "")),
		GID:    s.field("gid", "GID", ""),
		MID:    s.field("mid", "MID", ""),
		VSN:    s.field("vsn", "VSN", ""),
		Client: defaultClient(),
	}
}

func (s storeSettings) kerry() kerryConfig {
	return kerryConfig{
		LoginURL:       s.env("KERRY_LOGIN_URL", config.GetString("ShanghaiMall.Jialicheng.LoginURL", "")),
		SalesURL:       s.env("KERRY_SALES_URL", config.GetString("ShanghaiMall.Jialicheng.SalesURL", "")),
		ProgramName:    s.env("KERRY_PROGRAM_NAME", ""),
		DeviceID:       s.env("KERRY_DEVICE_ID", ""),
		ActivationCode: s.env("KERRY_ACTIVATION_CODE", ""),
		LocationCode:   s.field("location_code", "KERRY_LOCATION_CODE", ""),
		ItemCode:       s.field("mall_item_code", "KERRY_ITEM_CODE", ""),
		Cashier:        s.field("cashier", "KERRY_CASHIER", ""),
		StoreCode:      s.field("mall_store_code", "KERRY_STORE_CODE", ""),
		TillID:         s.field("till_id", "KERRY_TILL_ID", ""),
		StaffCode:      s.field("staff_code", "KERRY_STAFF_CODE", ""),
		TenderCode:     s.env("KERRY_TENDER_CODE", "OT"),
		Client:         defaultClient(),
	}
}

func (s storeSettings) xinjia() xinjiaCenterConfig {
	return xinjiaCenterConfig{
		URL:           s.env("URL", config.GetString("ShanghaiMall.XinjiaCenter.URL", "")),
		ProductCode:   s.field("product_code", "PRODUCT_CODE", config.GetString("ShanghaiMall.XinjiaCenter.ProductCode", "")),
		StoreCode:     s.field("mall_store_code", "STORE_CODE", config.GetString("ShanghaiMall.XinjiaCenter.StoreCode", "")),
		TenantCode:    s.field("tenant_code", "TENANT_CODE", config.GetString("ShanghaiMall.XinjiaCenter.TenantCode", "")),
		Authorization: s.env("AUTHORIZATION", config.GetString("ShanghaiMall.XinjiaCenter.Authorization", "")),
		Client:        defaultClient(),
	}
}

func envString(key, fallback string) string {
	if value := strings.TrimSpace(os.Getenv(key)); value != "" {
		return value
	}
	return fallback
}

func envInt(key string, fallback int) int {
	if value := strings.TrimSpace(os.Getenv(key)); value != "" {
		if parsed, err := strconv.Atoi(value); err == nil {
			return parsed
		}
	}
	return fallback
}
