package orderpush

import (
	"encoding/json"
	"fmt"
	"io"
	"os"
	"strconv"
	"strings"

	settings "gin-biz-web-api/pkg/config"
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

// QimaiMallTargets resolves the configured store mappings used for delivery and skip policies.
func QimaiMallTargets() ([]QimaiMallTarget, error) {
	var targets []QimaiMallTarget
	if raw := strings.TrimSpace(os.Getenv("QIMAI_DELIVERY_TARGETS_JSON")); raw != "" {
		decoder := json.NewDecoder(strings.NewReader(raw))
		decoder.DisallowUnknownFields()
		if err := decoder.Decode(&targets); err != nil || decoder.Decode(new(any)) != io.EOF {
			return nil, fmt.Errorf("invalid QIMAI_DELIVERY_TARGETS_JSON")
		}
	} else {
		if settings.Instance() != nil {
			h := QimaiMallTarget{Code: TargetQimaiHangzhouHenglong, Name: "企迈-杭州恒隆", Protocol: "henglong",
				ShopCode: settings.GetString("cfg.henglong.sync.shop_code"), SaleStatus: settings.GetString("cfg.henglong.sync.status"),
				StoreCode: settings.GetString("cfg.henglong.sync.store_code"), MallItemCode: settings.GetString("cfg.henglong.sync.mall_item_code")}
			x := QimaiMallTarget{Code: TargetQimaiXian, Name: "企迈-西岸野选", Protocol: "xian",
				ShopCode: settings.GetString("cfg.xian.sync.shop_code"), SaleStatus: settings.GetString("cfg.xian.sync.status")}
			for _, t := range []QimaiMallTarget{h, x} {
				if t.ShopCode != "" {
					targets = append(targets, t)
				}
			}
		}
		for _, t := range []QimaiMallTarget{
			{Code: "qimai_hangzhou_kerry_yexuan_1f", Name: "企迈-杭州嘉里城野选1楼", Protocol: "kerry", KerryEnvPrefix: "QIMAI_KERRY_YEXUAN_1F"},
			{Code: "qimai_hangzhou_kerry_yexuan_2f", Name: "企迈-杭州嘉里城野选2楼", Protocol: "kerry", KerryEnvPrefix: "QIMAI_KERRY_YEXUAN_2F"},
			{Code: "qimai_hangzhou_kerry_xiaoye_tea", Name: "企迈-杭州嘉里城小野茶坊", Protocol: "kerry", KerryEnvPrefix: "QIMAI_KERRY_XIAOYE_TEA"},
		} {
			t.ShopCode = strings.TrimSpace(os.Getenv(t.KerryEnvPrefix + "_SHOP_CODE"))
			if t.ShopCode != "" {
				targets = append(targets, t)
			}
		}
	}
	if len(targets) == 0 {
		return nil, fmt.Errorf("no Qimai delivery targets configured")
	}
	codes, stores := map[string]bool{}, map[string]bool{}
	xianStores := make(map[string]bool)
	henglongStores := make(map[string]bool)
	for i := range targets {
		t := &targets[i]
		t.Code = strings.TrimSpace(t.Code)
		t.ShopCode = strings.TrimSpace(t.ShopCode)
		if t.Code == "" || len(t.Code) > 100 || t.ShopCode == "" || codes[strings.ToLower(t.Code)] || stores[t.ShopCode] {
			return nil, fmt.Errorf("Qimai target %d requires a unique code and shop_code", i+1)
		}
		codes[strings.ToLower(t.Code)], stores[t.ShopCode] = true, true
		if t.Name == "" {
			t.Name = t.Code
		}
		if t.SaleStatus == "" {
			t.SaleStatus = "70"
		}
		if t.RefundStatus == "" {
			t.RefundStatus = "30"
		}
		switch t.Protocol {
		case "henglong":
			t.StoreCode = strings.TrimSpace(t.StoreCode)
			t.MallItemCode = strings.TrimSpace(t.MallItemCode)
			if t.StoreCode == "" || t.MallItemCode == "" {
				return nil, fmt.Errorf("Qimai target %s requires store_code and mall_item_code", t.Code)
			}
			if henglongStores[t.StoreCode] {
				return nil, fmt.Errorf("Henglong store_code is already mapped when registering %s", t.Code)
			}
			henglongStores[t.StoreCode] = true
		case "xian":
			t.XianShopID = strings.TrimSpace(t.XianShopID)
			storeID := t.XianShopID
			if t.XianShopID != "" || t.XianShopName != "" || t.XianAppSecretEnv != "" {
				if t.XianShopID == "" || t.XianShopName == "" || os.Getenv(t.XianAppSecretEnv) == "" {
					return nil, fmt.Errorf("incomplete Xian shop credentials for %s", t.Code)
				}
			} else if settings.Instance() != nil {
				storeID = strings.TrimSpace(settings.GetString("cfg.xian.shop_id"))
			}
			if xianStores[storeID] {
				return nil, fmt.Errorf("Xian shop identity is already mapped when registering %s", t.Code)
			}
			xianStores[storeID] = true
		case "kerry":
			t.KerryEnvPrefix = strings.TrimSpace(t.KerryEnvPrefix)
			if err := shanghaimall.ValidateKerryPrefix(t.KerryEnvPrefix); err != nil {
				return nil, fmt.Errorf("invalid Kerry configuration for %s: %w", t.Code, err)
			}
		default:
			return nil, fmt.Errorf("unsupported Qimai mall protocol for %s", t.Code)
		}
	}
	return targets, nil
}
