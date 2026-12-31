package shanghaimall

import (
	"cmp"
	"net/http"
	"os"
	"strconv"
	"strings"
	"time"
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

func (s storeSettings) env(suffix string) string {
	return envString(s.prefix+"_"+suffix, "")
}

func (s storeSettings) field(name, suffix string) string {
	return cmp.Or(s.params[name], s.env(suffix))
}

func (s storeSettings) syandata() syandataConfig {
	return syandataConfig{
		URL:            s.env("SYANDATA_URL"),
		AppKey:         s.env("SYANDATA_APP_KEY"),
		AppID:          s.env("SYANDATA_APP_ID"),
		AppSecret:      s.env("SYANDATA_APP_SECRET"),
		TerminalNumber: s.field("terminal_number", "SYANDATA_TERMINAL_NUMBER"),
		Client:         defaultClient(),
	}
}

func (s storeSettings) qiantan() xianConfig {
	return xianConfig{
		TokenURL: s.env("XIAN_TOKEN_URL"),
		PostURL:  s.env("XIAN_POST_URL"),
		Account:  s.env("XIAN_ACCOUNT"),
		Password: s.env("XIAN_PASSWORD"),
		ShopID:   s.field("shop_id", "XIAN_SHOP_ID"),
		BranchID: s.field("branch_id", "XIAN_BRANCH_ID"),
		Num:      s.field("num", "XIAN_NUM"),
		Client:   defaultClient(),
	}
}

func (s storeSettings) shangsheng() shangshengConfig {
	return shangshengConfig{
		URL:    s.env("URL"),
		GID:    s.field("gid", "GID"),
		MID:    s.field("mid", "MID"),
		VSN:    s.field("vsn", "VSN"),
		Client: defaultClient(),
	}
}

func (s storeSettings) kerry() (kerryConfig, error) {
	prefix := s.prefix
	// Legacy profiles group provider settings under a KERRY_ sub-prefix.
	if strings.HasPrefix(prefix, "SHANGHAI_") {
		prefix += "_KERRY"
	}
	cfg, err := kerryConfigForPrefix(prefix)
	if err != nil {
		return kerryConfig{}, err
	}
	cfg.StoreCode = cmp.Or(s.params["mall_store_code"], cfg.StoreCode)
	cfg.ItemCode = cmp.Or(s.params["mall_item_code"], cfg.ItemCode)
	cfg.LocationCode = cmp.Or(s.params["location_code"], cfg.LocationCode)
	cfg.Cashier = cmp.Or(s.params["cashier"], cfg.Cashier)
	cfg.StaffCode = cmp.Or(s.params["staff_code"], cfg.StaffCode)
	cfg.TillID = cmp.Or(s.params["till_id"], cfg.TillID)
	return cfg, nil
}

func (s storeSettings) xinjia() xinjiaCenterConfig {
	return xinjiaCenterConfig{
		URL:           s.env("URL"),
		ProductCode:   s.field("product_code", "PRODUCT_CODE"),
		StoreCode:     s.field("mall_store_code", "STORE_CODE"),
		TenantCode:    s.field("tenant_code", "TENANT_CODE"),
		Authorization: s.env("AUTHORIZATION"),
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
