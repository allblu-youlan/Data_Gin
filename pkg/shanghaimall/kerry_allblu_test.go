package shanghaimall

import (
	"encoding/json"
	"net/http"
	"testing"
)

func TestPushKeepsShanghaiAndHangzhouKerryStoresIsolated(t *testing.T) {
	setupMallClientTest(t)
	setKerryProfileEnv(t, "SHANGHAI_JIALICHENG_KERRY", "shanghai")
	setKerryProfileEnv(t, "BOJUN_KERRY_ALLBLU", "hangzhou")
	for _, tc := range []struct {
		name, target, store, doc, orderType, amount string
		value, qty                                  float64
	}{
		{"Shanghai sale", "SHANGHAI_JIALICHENG", "shanghai", "SH-SALE-1", "NOR", "12.34", 12.34, 1},
		{"Hangzhou sale", "BOJUN_KERRY_ALLBLU", "hangzhou", "HZ-SALE-1", "NOR", "12.34", 12.34, 1},
		{"Shanghai refund", "SHANGHAI_JIALICHENG", "shanghai", "SH-REFUND-1", "RET", "-3.21", -3.21, -1},
		{"Hangzhou refund", "BOJUN_KERRY_ALLBLU", "hangzhou", "HZ-REFUND-1", "RET", "-3.21", -3.21, -1},
	} {
		t.Run(tc.name, func(t *testing.T) {
			calls := 0
			installKerryProfileTransport(t, func(request *http.Request) (*http.Response, error) {
				calls++
				if request.URL.Host != tc.store+".test" {
					t.Errorf("target %s used another store endpoint: %s", tc.target, request.URL.Host)
				}
				var body map[string]interface{}
				if err := json.NewDecoder(request.Body).Decode(&body); err != nil {
					t.Fatal(err)
				}
				if request.URL.Path == "/login" {
					content := body["content"].(map[string]interface{})
					if content["locationCode"] != "location-"+tc.store || content["deviceId"] != "device-"+tc.store || content["programName"] != "program-"+tc.store {
						t.Errorf("target %s used another login identity", tc.target)
					}
					return kerryProfileResponse(request, 200, `{"content":{"status":"SUCCESS","loginSecretId":"sample-key"}}`), nil
				}
				header := body["transHeader"].(map[string]interface{})
				item := body["salesItem"].([]interface{})[0].(map[string]interface{})
				if header["storeCode"] != "store-"+tc.store || header["tillId"] != "till-"+tc.store || header["staffCode"] != "staff-"+tc.store || item["itemCode"] != "item-"+tc.store {
					t.Errorf("target %s used another sales identity", tc.target)
				}
				if header["docNo"] != tc.doc || body["docKey"] != tc.doc || item["netAmount"] != tc.amount || item["qty"] != tc.qty {
					t.Errorf("incorrect transaction for %s: header=%v item=%v", tc.target, header, item)
				}
				if _, ok := header["txSerial"].(float64); !ok {
					t.Error("Bojun legacy numeric transaction serial changed")
				}
				return kerryProfileResponse(request, 200, `{"error":false}`), nil
			})
			result, err := PushWithParams(t.Context(), TargetKerry, RetailOrder{
				DocNo: tc.doc, OrderTypeCode: tc.orderType, SaleTime: "2026-12-17 11:22:33", Amount: tc.value, ListAmount: tc.value,
			}, map[string]string{"env_prefix": tc.target})
			if err != nil || result == nil || !result.Success || result.Target != TargetKerry || calls != 2 {
				t.Fatalf("result=%+v error=%v calls=%d", result, err, calls)
			}
			assertKerrySecretsAbsent(t, result, err)
		})
	}
}

func TestPushHangzhouKerryDoesNotBorrowShanghaiConfiguration(t *testing.T) {
	setupMallClientTest(t)
	setKerryProfileEnv(t, "SHANGHAI_JIALICHENG_KERRY", "shanghai")
	for _, suffix := range []string{"LOGIN_URL", "DEVICE_ID", "ACTIVATION_CODE", "STAFF_CODE"} {
		t.Run(suffix, func(t *testing.T) {
			setKerryProfileEnv(t, "BOJUN_KERRY_ALLBLU", "hangzhou")
			t.Setenv("BOJUN_KERRY_ALLBLU_"+suffix, "")
			installKerryProfileTransport(t, func(request *http.Request) (*http.Response, error) {
				t.Fatal("incomplete Hangzhou configuration contacted a mall")
				return nil, nil
			})
			result, err := PushWithParams(t.Context(), TargetKerry, kerryProfileOrder(), map[string]string{"env_prefix": "BOJUN_KERRY_ALLBLU"})
			if result != nil || err == nil {
				t.Fatalf("incomplete Hangzhou result=%+v error=%v", result, err)
			}
		})
	}
}

func TestPushHangzhouKerryPreservesLegacyFailureContracts(t *testing.T) {
	setupMallClientTest(t)
	for _, tc := range []struct {
		name             string
		loginStatus      int
		wantLoginRetry   bool
		wantResultStatus int
	}{
		{"business rejection", 200, false, 200},
		{"retryable login failure", 503, true, 503},
	} {
		t.Run(tc.name, func(t *testing.T) {
			setKerryProfileEnv(t, "BOJUN_KERRY_ALLBLU", "hangzhou")
			installKerryProfileTransport(t, func(request *http.Request) (*http.Response, error) {
				if request.URL.Path == "/login" {
					return kerryProfileResponse(request, tc.loginStatus, `{"content":{"status":"SUCCESS","loginSecretId":"sample-key"}}`), nil
				}
				return kerryProfileResponse(request, 200, `{"error":true,"errorCode":551511}`), nil
			})
			result, err := PushWithParams(t.Context(), TargetKerry, kerryProfileOrder(), map[string]string{"env_prefix": "BOJUN_KERRY_ALLBLU"})
			if err == nil || result == nil || result.Success || result.Target != TargetKerry || result.HTTPStatus != tc.wantResultStatus || IsRetryableLoginFailure(err) != tc.wantLoginRetry {
				t.Fatalf("result=%+v error=%v login retry=%t", result, err, IsRetryableLoginFailure(err))
			}
			assertKerrySecretsAbsent(t, result, err)
		})
	}
}
