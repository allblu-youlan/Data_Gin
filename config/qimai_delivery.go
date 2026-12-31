package config

import "gin-biz-web-api/pkg/orderpush"

type QimaiMallTarget = orderpush.QimaiMallTarget

// QimaiTableDeliveryRequested is available before database and worker startup.
func QimaiTableDeliveryRequested() bool { return orderpush.QimaiTableDeliveryRequested() }
