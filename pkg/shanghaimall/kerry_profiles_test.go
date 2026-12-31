package shanghaimall

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"os"
	"os/exec"
	"strings"
	"testing"
)

func TestKerryPrefixWorksWithoutSettingsInitialization(t *testing.T) {
	if os.Getenv("KERRY_PROFILE_UNINITIALIZED_CHILD") != "1" {
		command := exec.Command(os.Args[0], "-test.run=^TestKerryPrefixWorksWithoutSettingsInitialization$")
		command.Env = append(os.Environ(), "KERRY_PROFILE_UNINITIALIZED_CHILD=1")
		if output, err := command.CombinedOutput(); err != nil {
			t.Fatalf("prefix API without initialized settings: %v\n%s", err, output)
		}
		return
	}
	setKerryProfileEnv(t, "KERRY_ENV_ONLY", "envonly")
	if err := ValidateKerryPrefix("KERRY_ENV_ONLY"); err != nil {
		t.Fatal(err)
	}
	installKerryProfileTransport(t, func(request *http.Request) (*http.Response, error) {
		if request.URL.Path == "/login" {
			return kerryProfileResponse(request, 200, `{"content":{"status":"SUCCESS","loginSecretId":"sample-key"}}`), nil
		}
		return kerryProfileResponse(request, 200, `{"error":false,"errorCode":0}`), nil
	})
	result, err := PushKerryWithPrefix(t.Context(), "KERRY_ENV_ONLY", kerryProfileOrder())
	if err != nil || result == nil || !result.Success {
		t.Fatalf("result=%+v error=%v", result, err)
	}
}

func TestValidateKerryPrefixDoesNotBorrowAnotherStoreConfiguration(t *testing.T) {
	setupMallClientTest(t)
	setKerryProfileEnv(t, "SHANGHAI_JIALICHENG_KERRY", "legacy")
	setKerryProfileEnv(t, "KERRY_OTHER", "other")
	setKerryProfileEnv(t, "KERRY_CURRENT", "current")
	if err := ValidateKerryPrefix("KERRY_CURRENT"); err != nil {
		t.Fatalf("complete profile rejected: %v", err)
	}
	t.Setenv("KERRY_CURRENT_ACTIVATION_CODE", "")
	if err := ValidateKerryPrefix("KERRY_CURRENT"); err == nil {
		t.Fatal("incomplete profile borrowed activation code from another store")
	}
	for _, prefix := range []string{"", "KERRY.BAD", "KERRY STORE"} {
		if err := ValidateKerryPrefix(prefix); err == nil {
			t.Errorf("invalid prefix %q accepted", prefix)
		}
	}
}

func TestPushKerryWithPrefixKeepsFourStoreIdentitiesIsolated(t *testing.T) {
	setupMallClientTest(t)
	installKerryProfileTransport(t, func(request *http.Request) (*http.Response, error) {
		var body map[string]interface{}
		if err := json.NewDecoder(request.Body).Decode(&body); err != nil {
			t.Fatal(err)
		}
		store := strings.TrimSuffix(request.URL.Host, ".test")
		if request.URL.Path == "/login" {
			content := body["content"].(map[string]interface{})
			if content["locationCode"] != "location-"+store || content["deviceId"] != "device-"+store || content["activationCode"] != "sample-activation" {
				t.Errorf("login used another store identity: %#v", content)
			}
			return kerryProfileResponse(request, 200, `{"content":{"status":"SUCCESS","loginSecretId":"sample-key"}}`), nil
		}
		header := body["transHeader"].(map[string]interface{})
		item := body["salesItem"].([]interface{})[0].(map[string]interface{})
		total := body["salesTotal"].(map[string]interface{})
		tender := body["salesTender"].([]interface{})[0].(map[string]interface{})
		if header["storeCode"] != "store-"+store || header["tillId"] != "till-"+store || header["staffCode"] != "staff-"+store || header["programName"] != "program-"+store || item["itemCode"] != "item-"+store || total["cashier"] != "cashier-"+store {
			t.Errorf("sales used another store configuration: %#v", body)
		}
		if body["apiKey"] != "sample-key" || tender["tenderCode"] != "OT" {
			t.Errorf("wire credentials or default tender incorrect: %#v", body)
		}
		return kerryProfileResponse(request, 200, `{"error":false,"errorCode":0}`), nil
	})
	for _, store := range []string{"first", "second", "third", "fourth"} {
		prefix := "KERRY_" + strings.ToUpper(store)
		setKerryProfileEnv(t, prefix, store)
		result, err := PushKerryWithPrefix(t.Context(), prefix+"_", kerryProfileOrder())
		if err != nil || result == nil || !result.Success {
			t.Fatalf("store %s result=%+v error=%v", store, result, err)
		}
		assertKerrySecretsAbsent(t, result, err)
	}
}

func TestPushKerryWithPrefixRequiresTransactionSerialBeforeSending(t *testing.T) {
	setupMallClientTest(t)
	setKerryProfileEnv(t, "KERRY_NO_SERIAL", "noserial")
	requests := 0
	installKerryProfileTransport(t, func(request *http.Request) (*http.Response, error) {
		requests++
		if request.URL.Path == "/login" {
			return kerryProfileResponse(request, 200, `{"content":{"status":"SUCCESS","loginSecretId":"sample-key"}}`), nil
		}
		return kerryProfileResponse(request, 200, `{"error":false,"errorCode":0}`), nil
	})
	order := kerryProfileOrder()
	order.TransactionSerial = 0
	result, err := PushKerryWithPrefix(t.Context(), "KERRY_NO_SERIAL", order)
	if result != nil || err == nil || requests != 0 {
		t.Fatalf("missing serial result=%+v error=%v requests=%d, want preflight failure without HTTP", result, err, requests)
	}
}

func TestPushKerryWithPrefixSalesAndRefundPayloads(t *testing.T) {
	setupMallClientTest(t)
	for _, tc := range []struct {
		name, docNo, docKey, wantKey, orderType, amount, wantSerial string
		serial                                                      uint64
		value, list                                                 float64
		qty                                                         float64
	}{
		{name: "sale", docNo: "QD00325985056315822080", docKey: "D00325985056315822080", wantKey: "D00325985056315822080", serial: 55413, wantSerial: "55413", amount: "68.00", value: 68, list: 68, qty: 1},
		{name: "refund", docNo: "QR00325985471786242048", docKey: "R00325985471786242048", wantKey: "R00325985471786242048", serial: 55415, wantSerial: "55415", orderType: "RET", amount: "-68.00", value: -68, list: -68, qty: -1},
		{name: "default doc key", docNo: "SALE-42", wantKey: "SALE-42", serial: 55418, wantSerial: "55418", amount: "12.34", value: 12.34, list: 15, qty: 1},
	} {
		t.Run(tc.name, func(t *testing.T) {
			setKerryProfileEnv(t, "KERRY_PAYLOAD", "payload")
			var sales map[string]interface{}
			installKerryProfileTransport(t, func(request *http.Request) (*http.Response, error) {
				if request.URL.Path == "/login" {
					return kerryProfileResponse(request, 200, `{"content":{"status":"SUCCESS","loginSecretId":"sample-key"}}`), nil
				}
				if request.Method != http.MethodPost || request.Header.Get("Content-Type") != "application/json" {
					t.Errorf("sales method=%s content-type=%s", request.Method, request.Header.Get("Content-Type"))
				}
				if err := json.NewDecoder(request.Body).Decode(&sales); err != nil {
					t.Fatal(err)
				}
				return kerryProfileResponse(request, 200, `{"error":false,"errorCode":0}`), nil
			})
			order := RetailOrder{
				DocNo: tc.docNo, DocKey: tc.docKey, TransactionSerial: tc.serial,
				SaleTime: "2026-12-17 11:22:33", OrderTypeCode: tc.orderType, Amount: tc.value, ListAmount: tc.list,
			}
			if _, err := PushKerryWithPrefix(t.Context(), "KERRY_PAYLOAD", order); err != nil {
				t.Fatal(err)
			}
			item := sales["salesItem"].([]interface{})[0].(map[string]interface{})
			tender := sales["salesTender"].([]interface{})[0].(map[string]interface{})
			header := sales["transHeader"].(map[string]interface{})
			if item["qty"] != tc.qty || item["netAmount"] != tc.amount || tender["payAmount"] != tc.amount || sales["docKey"] != tc.wantKey || header["docNo"] != tc.docNo || header["txSerial"] != tc.wantSerial || header["txDate"] != "2026-12-17" || header["ledgerDatetime"] != order.SaleTime {
				t.Errorf("wrong sale/refund payload: %#v", sales)
			}
		})
	}
}

func TestPushKerryWithPrefixClassifiesSalesResponses(t *testing.T) {
	setupMallClientTest(t)
	for _, tc := range []struct {
		name, body string
		status     int
		success    bool
		wantErr    bool
	}{
		{name: "success", status: 200, body: `{"error":false,"errorCode":0,"echo":"sample-key sample-activation"}`, success: true},
		{name: "duplicate", status: 200, body: `{"error":true,"errorCode":551510}`, success: true},
		{name: "business rejection", status: 200, body: `{"error":true,"errorCode":551511,"errorMessage":"sample-key sample-activation"}`},
		{name: "missing error flag", status: 200, body: `{"errorCode":0}`, wantErr: true},
		{name: "missing error code", status: 200, body: `{"error":false}`, wantErr: true},
		{name: "contradictory success", status: 200, body: `{"error":false,"errorCode":551511}`, wantErr: true},
		{name: "contradictory failure", status: 200, body: `{"error":true,"errorCode":0}`, wantErr: true},
		{name: "malformed", status: 200, body: `sample-key sample-activation`, wantErr: true},
		{name: "trailing content", status: 200, body: `{"error":false,"errorCode":0} garbage`, wantErr: true},
		{name: "http failure", status: 503, body: `{"error":false,"errorCode":0,"echo":"sample-key sample-activation"}`, wantErr: true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			setKerryProfileEnv(t, "KERRY_OUTCOME", "outcome")
			installKerryProfileTransport(t, func(request *http.Request) (*http.Response, error) {
				if request.URL.Path == "/login" {
					return kerryProfileResponse(request, 200, `{"content":{"status":"SUCCESS","loginSecretId":"sample-key"}}`), nil
				}
				return kerryProfileResponse(request, tc.status, tc.body), nil
			})
			result, err := PushKerryWithPrefix(t.Context(), "KERRY_OUTCOME", kerryProfileOrder())
			if result == nil || result.Success != tc.success || (err != nil) != tc.wantErr || result.HTTPStatus != tc.status {
				t.Fatalf("result=%+v error=%v, want success=%t error=%t", result, err, tc.success, tc.wantErr)
			}
			assertKerrySecretsAbsent(t, result, err)
		})
	}
}

func TestPushKerryWithPrefixKeepsAttemptedSalesFailuresUnknown(t *testing.T) {
	setupMallClientTest(t)
	for _, mode := range []string{"network", "read"} {
		t.Run(mode, func(t *testing.T) {
			setKerryProfileEnv(t, "KERRY_UNKNOWN", "unknown")
			installKerryProfileTransport(t, func(request *http.Request) (*http.Response, error) {
				if request.URL.Path == "/login" {
					return kerryProfileResponse(request, 200, `{"content":{"status":"SUCCESS","loginSecretId":"sample-key"}}`), nil
				}
				if mode == "network" {
					return nil, errors.New("sample-key sample-activation transport failed")
				}
				response := kerryProfileResponse(request, 200, "")
				response.Body = io.NopCloser(io.MultiReader(strings.NewReader(`{"echo":"sample-key sample-activation"}`), kerryProfileFailedReader{}))
				return response, nil
			})
			result, err := PushKerryWithPrefix(t.Context(), "KERRY_UNKNOWN", kerryProfileOrder())
			if result == nil || result.Success || err == nil || result.RequestBody == nil {
				t.Fatalf("attempt outcome result=%+v error=%v, want nonnil failed result and error", result, err)
			}
			assertKerrySecretsAbsent(t, result, err)
		})
	}
}

func TestPushKerryWithPrefixPreflightAndLoginFailuresReturnNoSalesResult(t *testing.T) {
	setupMallClientTest(t)
	for _, mode := range []string{"missing config", "missing order", "login rejection", "login network", "login malformed", "login http failure"} {
		t.Run(mode, func(t *testing.T) {
			setKerryProfileEnv(t, "KERRY_PREFLIGHT", "preflight")
			order := kerryProfileOrder()
			if mode == "missing config" {
				t.Setenv("KERRY_PREFLIGHT_SALES_URL", "")
			}
			if mode == "missing order" {
				order.DocNo = ""
			}
			installKerryProfileTransport(t, func(request *http.Request) (*http.Response, error) {
				if request.URL.Path != "/login" || mode == "missing config" || mode == "missing order" {
					t.Fatalf("unexpected HTTP request before preflight/login succeeded: %s", request.URL)
				}
				if mode == "login network" {
					return nil, errors.New("sample-activation transport failed")
				}
				if mode == "login malformed" {
					return kerryProfileResponse(request, 200, "sample-activation"), nil
				}
				if mode == "login http failure" {
					return kerryProfileResponse(request, 503, `{"content":{"status":"SUCCESS","loginSecretId":"sample-key"}}`), nil
				}
				return kerryProfileResponse(request, 200, `{"content":{"status":"FAILED"},"echo":"sample-activation"}`), nil
			})
			result, err := PushKerryWithPrefix(t.Context(), "KERRY_PREFLIGHT", order)
			if result != nil || err == nil {
				t.Fatalf("preflight result=%+v error=%v, want nil result and error", result, err)
			}
			assertKerrySecretsAbsent(t, result, err)
		})
	}
}

func TestPushJialiChengKeepsLegacyPayloadAndRejectionContract(t *testing.T) {
	setupMallClientTest(t)
	setKerryProfileEnv(t, "SHANGHAI_JIALICHENG_KERRY", "legacy")
	installKerryProfileTransport(t, func(request *http.Request) (*http.Response, error) {
		if request.URL.Path == "/login" {
			return kerryProfileResponse(request, 200, `{"content":{"status":"SUCCESS","loginSecretId":"sample-key"}}`), nil
		}
		var body map[string]interface{}
		if err := json.NewDecoder(request.Body).Decode(&body); err != nil {
			t.Fatal(err)
		}
		header := body["transHeader"].(map[string]interface{})
		if body["docKey"] != "SALE-1" || header["docNo"] != "SALE-1" || header["docType"] != "S" || header["storeCode"] != "store-legacy" {
			t.Errorf("legacy payload changed: %#v", body)
		}
		if _, ok := header["txSerial"].(float64); !ok {
			t.Errorf("legacy txSerial type changed: %#v", header["txSerial"])
		}
		return kerryProfileResponse(request, 200, `{"error":true,"errorCode":551511}`), nil
	})
	result, err := PushWithParams(t.Context(), TargetKerry, kerryProfileOrder(), map[string]string{"env_prefix": "SHANGHAI_JIALICHENG"})
	if result == nil || result.Success || err == nil {
		t.Fatalf("legacy rejection result=%+v error=%v", result, err)
	}
	assertKerrySecretsAbsent(t, result, err)
}

func TestPushJialiChengAcceptsLegacySuccessWithoutErrorCode(t *testing.T) {
	setupMallClientTest(t)
	setKerryProfileEnv(t, "SHANGHAI_JIALICHENG_KERRY", "legacy")
	installKerryProfileTransport(t, func(request *http.Request) (*http.Response, error) {
		if request.URL.Path == "/login" {
			return kerryProfileResponse(request, 200, `{"content":{"status":"SUCCESS","loginSecretId":"sample-key"}}`), nil
		}
		return kerryProfileResponse(request, 200, `{"error":false}`), nil
	})
	result, err := PushWithParams(t.Context(), TargetKerry, kerryProfileOrder(), map[string]string{"env_prefix": "SHANGHAI_JIALICHENG"})
	if err != nil || result == nil || !result.Success {
		t.Fatalf("legacy successful response result=%+v error=%v", result, err)
	}
	assertKerrySecretsAbsent(t, result, err)
}

func TestKerryLoginUsesDocumentedBooleanFlags(t *testing.T) {
	var content map[string]interface{}
	client := &http.Client{Transport: kerryRoundTripFunc(func(request *http.Request) (*http.Response, error) {
		var body map[string]interface{}
		if err := json.NewDecoder(request.Body).Decode(&body); err != nil {
			t.Fatal(err)
		}
		content = body["content"].(map[string]interface{})
		return kerryProfileResponse(request, http.StatusOK, `{"content":{"status":"SUCCESS","loginSecretId":"sample-key"}}`), nil
	})}
	if _, err := getKerryAPIKey(t.Context(), kerryConfig{LoginURL: "https://login.test", Client: client}); err != nil {
		t.Fatal(err)
	}
	if content["checkStoreCode"] != true || content["checkTillId"] != false {
		t.Fatalf("login flags = %#v, want boolean checkStoreCode=true and checkTillId=false", content)
	}
}

func TestPostKerrySalesRedactsCredentialsInLegacyResults(t *testing.T) {
	result, err := postKerrySales(t.Context(), kerryConfig{
		SalesURL: "https://sales.test", ActivationCode: "sample-activation",
		Client: kerryTestClient(`{"error":false,"errorCode":0,"echo":"sample-key sample-activation"}`),
	}, map[string]interface{}{"apiKey": "sample-key", "docKey": "S-1"})
	if err != nil || result == nil || !result.Success {
		t.Fatalf("result=%+v error=%v", result, err)
	}
	assertKerrySecretsAbsent(t, result, err)
}

func kerryProfileResponse(request *http.Request, status int, body string) *http.Response {
	return &http.Response{StatusCode: status, Header: make(http.Header), Body: io.NopCloser(strings.NewReader(body)), Request: request}
}

func assertKerrySecretsAbsent(t *testing.T, result *PushResult, err error) {
	t.Helper()
	encoded, marshalErr := json.Marshal(result)
	if marshalErr != nil {
		t.Fatal(marshalErr)
	}
	for _, secret := range []string{"sample-key", "sample-activation"} {
		if strings.Contains(string(encoded), secret) || strings.Contains(fmt.Sprint(err), secret) {
			t.Fatalf("Kerry result or error exposed a credential: result=%s error=%v", encoded, err)
		}
	}
}

func setKerryProfileEnv(t *testing.T, prefix, store string) {
	t.Helper()
	for key, value := range map[string]string{
		"LOGIN_URL": "https://" + store + ".test/login", "SALES_URL": "https://" + store + ".test/sales",
		"PROGRAM_NAME": "program-" + store, "DEVICE_ID": "device-" + store,
		"ACTIVATION_CODE": "sample-activation", "LOCATION_CODE": "location-" + store,
		"ITEM_CODE": "item-" + store, "CASHIER": "cashier-" + store,
		"STORE_CODE": "store-" + store, "TILL_ID": "till-" + store, "STAFF_CODE": "staff-" + store,
		"TENDER_CODE": "",
	} {
		t.Setenv(prefix+"_"+key, value)
	}
}

func installKerryProfileTransport(t *testing.T, roundTrip kerryRoundTripFunc) {
	t.Helper()
	original := http.DefaultTransport
	http.DefaultTransport = roundTrip
	t.Cleanup(func() { http.DefaultTransport = original })
}

func kerryProfileOrder() RetailOrder {
	return RetailOrder{DocNo: "SALE-1", TransactionSerial: 55413, SaleTime: "2026-12-17 11:22:33", Amount: 12.34, ListAmount: 15, Quantity: 2}
}

type kerryProfileFailedReader struct{}

func (kerryProfileFailedReader) Read([]byte) (int, error) {
	return 0, fmt.Errorf("sample-key sample-activation: %w", context.DeadlineExceeded)
}
