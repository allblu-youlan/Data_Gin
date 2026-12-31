package config

import "gin-biz-web-api/pkg/config"

func init() {
	config.Add("cfg.shanghai_mall", func() map[string]interface{} {
		return map[string]interface{}{
			"timeout_seconds": config.GetInt("ShanghaiMall.TimeoutSeconds", 10),
		}
	})
}
