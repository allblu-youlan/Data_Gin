package config

import (
	"gin-biz-web-api/pkg/config"
)

func init() {
	config.Add("cfg.xian", func() map[string]interface{} {
		return map[string]interface{}{
			"app_secret": config.Get("Xian.AppSecret", ""),
			"url":        config.Get("Xian.URL", ""),
		}
	})
}
