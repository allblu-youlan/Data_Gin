package shanghaimall

import (
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"testing"
)

func TestPushStoresShareMethodWithSeparateTerminals(t *testing.T) {
	setupMallClientTest(t)
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		var data struct {
			Terminal string `json:"terminalNumber"`
			Order    string `json:"billSerialNumber"`
		}
		if err := json.Unmarshal([]byte(r.FormValue("data")), &data); err != nil {
			t.Error(err)
		}
		if data.Terminal != data.Order || r.FormValue("appId") != "new-profile" {
			t.Errorf("wrong store: %+v", data)
		}
		fmt.Fprint(w, `{"rescode":"OPEN_SUCCESS"}`)
	}))
	defer server.Close()
	for key, value := range map[string]string{
		"URL": server.URL, "APP_KEY": "key", "APP_ID": "new-profile", "APP_SECRET": "test", "TERMINAL_NUMBER": "old",
	} {
		t.Setenv("SHANGHAI_NEW_SYANDATA_"+key, value)
		t.Setenv("SHANGHAI_PANLONG_SYANDATA_"+key, value)
	}
	t.Setenv("SHANGHAI_PANLONG_SYANDATA_APP_ID", "original")
	for _, terminal := range []string{"001", "002"} {
		order := RetailOrder{DocNo: terminal, SaleTime: "2026-10-10 10:00:00", Amount: 12}
		result, err := PushWithParams(t.Context(), TargetSyandata, order, map[string]string{"terminal_number": terminal, "env_prefix": "SHANGHAI_NEW"})
		if err != nil || result == nil || !result.Success {
			t.Fatalf("result=%+v err=%v", result, err)
		}
	}
	t.Setenv("SHANGHAI_NEW_SYANDATA_APP_SECRET", "")
	_, err := PushWithParams(t.Context(), TargetSyandata, RetailOrder{DocNo: "003", SaleTime: "2026-10-10 10:00:00", Amount: 12}, map[string]string{"env_prefix": "SHANGHAI_NEW"})
	if err == nil {
		t.Fatal("incomplete credential profile used original credentials")
	}
}

func TestXinjiaStoreOverridesDoNotMutateDefaults(t *testing.T) {
	setupMallClientTest(t)
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Header.Get("Authorization") != "server-managed" {
			t.Error("missing server credentials")
		}
		fmt.Fprint(w, `{"success":true}`)
	}))
	defer server.Close()
	for key, value := range map[string]string{"URL": server.URL, "PRODUCT_CODE": "P1", "STORE_CODE": "S1", "TENANT_CODE": "T1", "AUTHORIZATION": "server-managed"} {
		t.Setenv("SHANGHAI_XINJIA_CENTER_"+key, value)
	}
	order := RetailOrder{DocNo: "sale", SaleTime: "2026-10-10 10:00:00", Amount: 42}
	result, err := PushWithParams(t.Context(), TargetXinjiaCenter, order, map[string]string{"env_prefix": "SHANGHAI_XINJIA_CENTER", "mall_store_code": "S2", "product_code": "P2", "tenant_code": "T2"})
	if err != nil || result.RequestBody["storeCode"] != "S2" || result.RequestBody["tenantCode"] != "T2" || result.RequestBody["productCode"] != "P2" {
		t.Fatalf("custom result=%+v err=%v", result, err)
	}
	result, err = PushWithParams(t.Context(), TargetXinjiaCenter, order, map[string]string{"env_prefix": "SHANGHAI_XINJIA_CENTER"})
	if err != nil || result.RequestBody["storeCode"] != "S1" {
		t.Fatalf("default result=%+v err=%v", result, err)
	}
}
