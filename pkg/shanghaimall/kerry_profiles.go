package shanghaimall

import (
	"context"
	"fmt"
	"regexp"
	"strconv"
	"strings"
)

var kerryPrefixPattern = regexp.MustCompile(`^[A-Za-z_][A-Za-z0-9_]*$`)

// ValidateKerryPrefix checks the required environment configuration for one store.
// Prefixes may include a trailing underscore; no other store's values are used.
func ValidateKerryPrefix(prefix string) error {
	cfg, err := kerryConfigForPrefix(prefix)
	if err != nil {
		return err
	}
	return validateKerryConfig(cfg)
}

// PushKerryWithPrefix sends an order using one store's environment configuration
// and a positive, caller-assigned transaction serial.
// Preflight/login failures return no result. After a sales attempt, an error
// means the outcome is unknown; a confirmed rejection returns Success=false
// without an error. Returned payloads and errors exclude login credentials.
func PushKerryWithPrefix(ctx context.Context, prefix string, order RetailOrder) (*PushResult, error) {
	if order.TransactionSerial == 0 {
		return nil, fmt.Errorf("kerry transaction serial is required")
	}
	cfg, err := kerryConfigForPrefix(prefix)
	if err != nil {
		return nil, err
	}
	return pushKerryOrder(ctx, cfg, order, strconv.FormatUint(order.TransactionSerial, 10), true)
}

func kerryConfigForPrefix(prefix string) (kerryConfig, error) {
	prefix = strings.TrimSuffix(strings.TrimSpace(prefix), "_")
	if !kerryPrefixPattern.MatchString(prefix) {
		return kerryConfig{}, fmt.Errorf("kerry environment prefix is invalid")
	}
	value := func(suffix string) string { return envString(prefix+"_"+suffix, "") }
	tenderCode := value("TENDER_CODE")
	if tenderCode == "" {
		tenderCode = "OT"
	}
	return kerryConfig{
		LoginURL: value("LOGIN_URL"), SalesURL: value("SALES_URL"),
		ProgramName: value("PROGRAM_NAME"), DeviceID: value("DEVICE_ID"),
		ActivationCode: value("ACTIVATION_CODE"), LocationCode: value("LOCATION_CODE"),
		ItemCode: value("ITEM_CODE"), Cashier: value("CASHIER"),
		StoreCode: value("STORE_CODE"), TillID: value("TILL_ID"), StaffCode: value("STAFF_CODE"),
		TenderCode: tenderCode,
	}, nil
}
