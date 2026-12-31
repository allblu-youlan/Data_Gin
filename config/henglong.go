package config

import (
	"gin-biz-web-api/pkg/config"
)

func init() {
	config.Add("cfg.henglong", func() map[string]interface{} {
		return map[string]interface{}{
			"sales_api_url": config.Get("HengLong.SalesAPIURL", "https://wlkpos.hanglung.com.cn:8280/HLD/salestrans.asmx"),
			"username":      config.Get("HengLong.Username", ""),
			"password":      config.Get("HengLong.Password", ""),
			"license_key":   config.Get("HengLong.LicenseKey", ""),
			"till_id":       config.Get("HengLong.TillID", "01"),
			"mall_id":       config.Get("HengLong.MallID", ""),
			"plu_code":      config.Get("HengLong.PLUCode", ""),
		}
	})
}
