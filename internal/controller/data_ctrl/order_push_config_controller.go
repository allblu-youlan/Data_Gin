package data_ctrl

import (
	"errors"
	"net/http"

	"github.com/gin-gonic/gin"

	"gin-biz-web-api/internal/msg"
	"gin-biz-web-api/internal/service/config_svc"
	"gin-biz-web-api/pkg/orderpush"
)

type OrderPushConfigController struct {
	service *config_svc.OrderPushSkipConfigService
}

func NewOrderPushConfigController() *OrderPushConfigController {
	return &OrderPushConfigController{
		service: config_svc.NewOrderPushSkipConfigService(),
	}
}

func (ctrl *OrderPushConfigController) GetSkipPolicy(c *gin.Context) {
	config, err := ctrl.service.Get(c.Request.Context())
	if err != nil {
		c.JSON(500, msg.ErrResponse("查询订单少推送配置失败", err))
		return
	}
	targets, err := ctrl.service.ListTargets(c.Request.Context())
	if err != nil {
		c.JSON(500, msg.ErrResponse("查询订单少推送目标失败", err))
		return
	}

	c.JSON(200, msg.SuccessResponse("查询订单少推送配置成功", &map[string]any{
		"config":  config,
		"targets": targets,
	}))
}

func (ctrl *OrderPushConfigController) SaveSkipPolicy(c *gin.Context) {
	var req orderpush.SkipConfig
	if err := c.ShouldBindJSON(&req); err != nil {
		c.JSON(400, msg.ErrResponse("无效的订单少推送配置", err))
		return
	}

	config, err := ctrl.service.Save(c.Request.Context(), req)
	if err != nil {
		c.JSON(400, msg.ErrResponse("保存订单少推送配置失败", err))
		return
	}

	c.JSON(200, msg.SuccessResponse("保存订单少推送配置成功", &map[string]any{
		"config": config,
	}))
}

func (ctrl *OrderPushConfigController) GetRoutes(c *gin.Context) {
	cfg, err := ctrl.service.GetRoutes(c.Request.Context())
	if err != nil {
		c.JSON(http.StatusInternalServerError, msg.ErrResponse("读取店铺推送配置失败", err))
		return
	}
	writeOrderPushRoutes(c, cfg)
}

func (ctrl *OrderPushConfigController) SaveRoutes(c *gin.Context) {
	var request orderpush.RouteConfig
	if err := c.ShouldBindJSON(&request); err != nil {
		c.JSON(http.StatusBadRequest, msg.ErrResponse("店铺推送配置格式无效", err))
		return
	}
	cfg, err := ctrl.service.SaveRoutes(c.Request.Context(), request)
	if errors.Is(err, config_svc.ErrInvalidOrderPushRoutes) {
		c.JSON(http.StatusBadRequest, msg.ErrResponseStr(err.Error()))
		return
	}
	if err != nil {
		c.JSON(http.StatusInternalServerError, msg.ErrResponse("保存店铺推送配置失败", err))
		return
	}
	writeOrderPushRoutes(c, cfg)
}

func writeOrderPushRoutes(c *gin.Context, cfg orderpush.RouteConfig) {
	c.JSON(http.StatusOK, msg.SuccessResponse("店铺推送配置", &map[string]any{
		"configured": cfg.Configured, "routes": cfg.Routes, "methods": orderpush.Methods(),
	}))
}
