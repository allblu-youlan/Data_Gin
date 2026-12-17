package shanghaimall

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"strconv"
	"strings"
	"time"
)

const kerrySalesDocAlreadyExistsCode = 551510

type kerrySalesResponse struct {
	Error     *bool `json:"error"`
	ErrorCode *int  `json:"errorCode"`
}

func PushJialiCheng(ctx context.Context, order RetailOrder) (*PushResult, error) {
	return pushKerry(ctx, kerryConfigFromEnv(), order)
}

func pushKerry(ctx context.Context, cfg kerryConfig, order RetailOrder) (*PushResult, error) {
	txSerial, err := strconv.Atoi(time.Now().Format("150405"))
	if err != nil {
		return nil, fmt.Errorf("kerry transaction serial is invalid")
	}
	result, err := pushKerryOrder(ctx, cfg, order, txSerial, false)
	return legacyKerryResult(result, err)
}

func pushKerryOrder(ctx context.Context, cfg kerryConfig, order RetailOrder, txSerial interface{}, strictResponse bool) (*PushResult, error) {
	if err := order.validate(); err != nil {
		return nil, err
	}
	if err := validateKerryConfig(cfg); err != nil {
		return nil, err
	}
	if cfg.Client == nil {
		cfg.Client = defaultClient()
	}
	apiKey, err := getKerryAPIKey(ctx, cfg)
	if err != nil {
		return nil, err
	}

	qty := order.normalizedQuantity()
	discount := order.ListAmount - order.Amount
	txDate := saleDate(order.SaleTime)
	docKey := order.DocKey
	if docKey == "" {
		docKey = order.DocNo
	}
	body := map[string]interface{}{
		"apiKey":             apiKey,
		"completeSalesTrans": true,
		"docKey":             docKey,
		"refundItem":         nil,
		"refundTender":       nil,
		"salesItem": []map[string]interface{}{
			{
				"salesLineNumber":   0,
				"itemCode":          cfg.ItemCode,
				"inventoryType":     0,
				"qty":               qty,
				"itemDiscountLess":  money(discount),
				"totalDiscountLess": money(discount),
				"netAmount":         money(order.Amount),
				"originalPrice":     money(order.ListAmount),
				"sellingPrice":      money(order.Amount),
			},
		},
		"salesTender": []map[string]interface{}{
			{
				"tenderLineNum":    0,
				"baseCurrencyCode": "RMB",
				"tenderCode":       cfg.TenderCode,
				"payAmount":        money(order.Amount),
				"baseAmount":       money(order.Amount),
				"excessAmount":     0,
				"tenderType":       0,
			},
		},
		"salesTotal": map[string]interface{}{
			"cashier":   cfg.Cashier,
			"netQty":    qty,
			"netAmount": money(order.Amount),
		},
		"transHeader": map[string]interface{}{
			"ledgerDatetime": order.SaleTime,
			"programName":    cfg.ProgramName,
			"storeCode":      cfg.StoreCode,
			"tillId":         cfg.TillID,
			"docType":        "S",
			"staffCode":      cfg.StaffCode,
			"docNo":          order.DocNo,
			"txSerial":       txSerial,
			"txDate":         txDate,
		},
	}
	return sendKerrySales(ctx, cfg, body, strictResponse)
}

func getKerryAPIKey(ctx context.Context, cfg kerryConfig) (string, error) {
	body := map[string]interface{}{
		"content": map[string]interface{}{
			"programName":    cfg.ProgramName,
			"deviceId":       cfg.DeviceID,
			"activationCode": cfg.ActivationCode,
			"locationCode":   cfg.LocationCode,
			"checkStoreCode": true,
			"checkTillId":    false,
		},
	}
	bodyBytes, err := json.Marshal(body)
	if err != nil {
		return "", fmt.Errorf("kerry login payload is invalid")
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, cfg.LoginURL, bytes.NewReader(bodyBytes))
	if err != nil {
		return "", fmt.Errorf("kerry login request is invalid")
	}
	req.Header.Set("Content-Type", "application/json")
	resp, err := cfg.Client.Do(req)
	if err != nil {
		return "", loginTransportError("kerry", err)
	}
	defer resp.Body.Close()

	var payload map[string]interface{}
	if err := decodeLoginResponse("kerry", resp, &payload); err != nil {
		return "", err
	}
	content, _ := payload["content"].(map[string]interface{})
	if content["status"] != "SUCCESS" {
		return "", fmt.Errorf("kerry login failed")
	}
	apiKey, _ := content["loginSecretId"].(string)
	if apiKey == "" {
		return "", fmt.Errorf("kerry api key is empty")
	}
	return apiKey, nil
}

func postKerrySales(ctx context.Context, cfg kerryConfig, body map[string]interface{}) (*PushResult, error) {
	result, err := sendKerrySales(ctx, cfg, body, false)
	return legacyKerryResult(result, err)
}

func legacyKerryResult(result *PushResult, err error) (*PushResult, error) {
	if result == nil && err != nil {
		return loginFailureResult(TargetJialiCheng, err), err
	}
	if err == nil && result != nil && !result.Success {
		return result, fmt.Errorf("kerry sales push failed: %s", result.ResponseBody)
	}
	return result, err
}

func sendKerrySales(ctx context.Context, cfg kerryConfig, body map[string]interface{}, strictResponse bool) (*PushResult, error) {
	bodyBytes, err := json.Marshal(body)
	if err != nil {
		return nil, fmt.Errorf("kerry sales payload is invalid")
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, cfg.SalesURL, bytes.NewReader(bodyBytes))
	if err != nil {
		return nil, fmt.Errorf("kerry sales request is invalid")
	}
	req.Header.Set("Content-Type", "application/json")
	apiKey, _ := body["apiKey"].(string)
	redact := func(value string) string { return redactKerryCredentials(value, apiKey, cfg.ActivationCode) }
	result := &PushResult{Target: TargetJialiCheng}
	if err := json.Unmarshal([]byte(redact(string(bodyBytes))), &result.RequestBody); err != nil {
		return nil, fmt.Errorf("kerry sales log payload is invalid")
	}
	resp, err := cfg.Client.Do(req)
	if err != nil {
		return result, kerrySalesFailure("request failed", err)
	}
	defer resp.Body.Close()
	result.HTTPStatus = resp.StatusCode
	respBytes, err := io.ReadAll(resp.Body)
	result.ResponseBody = redact(string(respBytes))
	if err != nil {
		return result, kerrySalesFailure("response read failed", err)
	}
	if err := json.Unmarshal([]byte(result.ResponseBody), &result.ResponseJSON); err != nil {
		result.ResponseJSON = nil
	}
	if resp.StatusCode < http.StatusOK || resp.StatusCode >= http.StatusMultipleChoices {
		return result, fmt.Errorf("kerry sales returned http status %d", resp.StatusCode)
	}
	var response kerrySalesResponse
	if err := json.Unmarshal(respBytes, &response); err != nil {
		return result, fmt.Errorf("kerry sales response is invalid")
	}
	if response.Error == nil || (strictResponse && response.ErrorCode == nil) {
		return result, fmt.Errorf("kerry sales response is incomplete")
	}
	// Legacy integrations trust error=false even when errorCode is absent. New
	// prefix callers need a complete response before confirming a sales outcome.
	if (!*response.Error && (!strictResponse || *response.ErrorCode == 0)) ||
		(response.ErrorCode != nil && *response.ErrorCode == kerrySalesDocAlreadyExistsCode) {
		result.Success = true
		return result, nil
	}
	if !strictResponse || (*response.Error && *response.ErrorCode != 0) {
		return result, nil
	}
	return result, fmt.Errorf("kerry sales response flags are inconsistent")
}

func redactKerryCredentials(value string, secrets ...string) string {
	for _, secret := range secrets {
		if secret == "" {
			continue
		}
		encoded, err := json.Marshal(secret)
		if err == nil {
			value = strings.ReplaceAll(value, string(encoded[1:len(encoded)-1]), "***")
		}
		value = strings.ReplaceAll(value, secret, "***")
	}
	return value
}

func kerrySalesFailure(reason string, cause error) error {
	for _, sentinel := range []error{context.Canceled, context.DeadlineExceeded, io.ErrUnexpectedEOF, io.EOF} {
		if errors.Is(cause, sentinel) {
			return fmt.Errorf("kerry sales %s: %w", reason, sentinel)
		}
	}
	return fmt.Errorf("kerry sales %s", reason)
}

func validateKerryConfig(cfg kerryConfig) error {
	if cfg.LoginURL == "" || cfg.SalesURL == "" || cfg.ProgramName == "" || cfg.DeviceID == "" {
		return fmt.Errorf("jialicheng kerry config is incomplete")
	}
	if cfg.ActivationCode == "" || cfg.LocationCode == "" || cfg.ItemCode == "" || cfg.Cashier == "" {
		return fmt.Errorf("jialicheng kerry config is incomplete")
	}
	if cfg.StoreCode == "" || cfg.TillID == "" || cfg.StaffCode == "" {
		return fmt.Errorf("jialicheng kerry config is incomplete")
	}
	return nil
}

func money(value float64) string {
	return fmt.Sprintf("%.2f", value)
}
