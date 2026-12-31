package orderpush

import (
	"errors"
	"fmt"
	"os"
	"strconv"
	"strings"

	"gin-biz-web-api/pkg/shanghaimall"
)

// A target maps one source store to a mall protocol. Code is also its skip-policy key.
type QimaiMallTarget struct {
	Code             string `json:"code"`
	Name             string `json:"name"`
	Protocol         string `json:"protocol"`
	ShopCode         string `json:"shop_code"`
	SaleStatus       string `json:"sale_status"`
	RefundStatus     string `json:"refund_status"`
	StoreCode        string `json:"store_code"`
	MallItemCode     string `json:"mall_item_code"`
	XianURL          string `json:"xian_url"`
	XianShopID       string `json:"xian_shop_id"`
	XianShopName     string `json:"xian_shop_name"`
	XianAppSecretEnv string `json:"xian_app_secret_env"`
	KerryEnvPrefix   string `json:"kerry_env_prefix"`
}

// QimaiTableDeliveryRequested also stops the old ingress and workers if the
// operator enabled cutover but the new target configuration is incomplete.
func QimaiTableDeliveryRequested() bool {
	value, _ := strconv.ParseBool(strings.TrimSpace(os.Getenv("QIMAI_DELIVERY_ENABLED")))
	return value
}

// ErrQimaiTargetRemoved indicates a queued task or retry that is no longer eligible.
var ErrQimaiTargetRemoved = errors.New("企迈目标未配置或已停用")

// QimaiTableTarget resolves a single queued identity against a fresh API snapshot.
// Missing credentials on another store must not prevent this store from running.
func (cfg RouteConfig) QimaiTableTarget(code string) (QimaiMallTarget, error) {
	if cfg.Configured {
		for _, r := range cfg.Routes {
			if r.Code == code && r.Source == SourceQimai && r.Enabled {
				if r.Params["refund_status"] == "" {
					return QimaiMallTarget{}, fmt.Errorf("企迈目标 %s 未配置退款状态", code)
				}
				return r.QimaiTarget()
			}
		}
	}
	return QimaiMallTarget{}, fmt.Errorf("%w: %s", ErrQimaiTargetRemoved, code)
}

// QimaiTarget translates a validated store route into the existing protocol adapter.
func (r Route) QimaiTarget() (QimaiMallTarget, error) {
	if !r.Enabled || r.Source != SourceQimai || r.Store == "" || r.Status == "" || r.Code == "" || r.Name == "" {
		return QimaiMallTarget{}, ErrQimaiTargetRemoved
	}
	target := QimaiMallTarget{
		Code: r.Code, Name: "企迈-" + r.Name, ShopCode: r.Store, Protocol: r.Method,
		SaleStatus: r.Status, RefundStatus: r.Params["refund_status"],
	}
	switch r.Method {
	case MethodHenglong:
		target.StoreCode, target.MallItemCode = r.Params["mall_store_code"], r.Params["mall_item_code"]
		if target.StoreCode == "" || target.MallItemCode == "" {
			return QimaiMallTarget{}, fmt.Errorf("企迈目标 %s 缺少商场店铺或商品编码", r.Code)
		}
	case MethodXian:
		target.XianShopID, target.XianShopName = r.Params["shop_id"], r.Params["shop_name"]
		if target.XianShopID == "" {
			return QimaiMallTarget{}, fmt.Errorf("企迈目标 %s 缺少西岸店铺 ID", r.Code)
		}
		if target.XianShopName == "" {
			target.XianShopName = r.Name
		}
		target.XianAppSecretEnv = r.Params["xian_app_secret_env"]
		if target.XianAppSecretEnv != "" && os.Getenv(target.XianAppSecretEnv) == "" {
			return QimaiMallTarget{}, fmt.Errorf("企迈目标 %s 的西岸密钥未配置", r.Code)
		}
		if key := r.Params["xian_url_env"]; key != "" {
			target.XianURL = strings.TrimSpace(os.Getenv(key))
			if target.XianURL == "" {
				return QimaiMallTarget{}, fmt.Errorf("企迈目标 %s 的西岸接口地址未配置", r.Code)
			}
		}
	case MethodKerry:
		target.KerryEnvPrefix = r.Params["kerry_env_prefix"]
		if err := shanghaimall.ValidateKerryPrefix(target.KerryEnvPrefix); err != nil {
			return QimaiMallTarget{}, fmt.Errorf("企迈目标 %s 的嘉里配置无效: %w", r.Code, err)
		}
	default:
		return QimaiMallTarget{}, fmt.Errorf("企迈目标 %s 不支持该推送方法", r.Code)
	}
	return target, nil
}
