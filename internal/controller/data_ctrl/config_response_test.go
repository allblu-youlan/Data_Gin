package data_ctrl

import (
	"strings"
	"testing"
	"unicode/utf8"

	"gin-biz-web-api/model"
)

func TestSafeDeliveryLogsDistinguishesKerryCitiesForHistoricalNames(t *testing.T) {
	for _, tc := range []struct {
		name string
		log  model.DeliveryLog
		want string
	}{
		{name: "historical Shanghai", log: model.DeliveryLog{DestinationCode: "jialicheng", DestinationName: "嘉里城"}, want: "上海嘉里城"},
		{name: "historical Hangzhou", log: model.DeliveryLog{DestinationCode: "hangzhou_kerry_allblu", DestinationName: "嘉里城"}, want: "杭州嘉里城allblu正式店"},
		{name: "Qimai branch retained", log: model.DeliveryLog{DestinationCode: "qimai_hangzhou_kerry_xiaoye_tea", DestinationName: "企迈-杭州嘉里城小野茶坊"}, want: "企迈-杭州嘉里城小野茶坊"},
		{name: "custom destination retained", log: model.DeliveryLog{DestinationID: 17, DestinationCode: "jialicheng", DestinationName: "自定义商场"}, want: "自定义商场"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			got := safeDeliveryLogs([]model.DeliveryLog{tc.log})[0]
			if got.DestinationName != tc.want {
				t.Fatalf("destination name=%q, want %q", got.DestinationName, tc.want)
			}
			if tc.log.DestinationName == "嘉里城" && got.DestinationCode != tc.log.DestinationCode {
				t.Fatal("display name normalization changed the destination identity")
			}
		})
	}
}

func TestRedactConfigJSON(t *testing.T) {
	value, hasSecret := redactConfigJSON(`{"endpoint":"https://example.test","headers":{"Authorization":"Bearer top-secret","Content-Type":"application/json"},"token":"abc"}`)
	if !hasSecret {
		t.Fatal("hasSecret = false, want true")
	}
	if value == "" || containsSensitiveValue(value, "top-secret") || containsSensitiveValue(value, "abc") {
		t.Fatalf("redacted config leaked a secret: %s", value)
	}
}

func TestRedactConfigJSONRedactsDataSourceDSNAndURLCredentials(t *testing.T) {
	value, hasSecret := redactConfigJSON(`{"dsn":"mysql://admin:db-password@db.internal/orders","url":"https://api-user:api-password@example.test/orders?access_token=query-token&store=all"}`)
	if !hasSecret {
		t.Fatal("hasSecret = false, want true")
	}
	for _, secret := range []string{"db-password", "api-user", "api-password", "query-token"} {
		if containsSensitiveValue(value, secret) {
			t.Fatalf("redacted source config leaked %q: %s", secret, value)
		}
	}
	if !strings.Contains(value, "store=all") {
		t.Fatalf("redacted source config lost non-sensitive URL query: %s", value)
	}
}

func containsSensitiveValue(value, secret string) bool { return strings.Contains(value, secret) }

func TestSafeDeliveryLogTextKeepsFrontendLengthLimit(t *testing.T) {
	tests := []struct {
		name  string
		value string
		want  string
	}{
		{name: "ASCII at limit", value: strings.Repeat("a", 240), want: strings.Repeat("a", 240)},
		{name: "ASCII over limit", value: strings.Repeat("a", 241), want: strings.Repeat("a", 239) + "…"},
		{name: "Chinese over limit", value: strings.Repeat("数", 241), want: strings.Repeat("数", 239) + "…"},
		{name: "emoji at limit", value: strings.Repeat("😀", 120), want: strings.Repeat("😀", 120)},
		{name: "emoji over limit", value: strings.Repeat("😀", 121), want: strings.Repeat("😀", 119) + "…"},
		{name: "mixed BMP and non-BMP boundary", value: strings.Repeat("数", 237) + "😀ab", want: strings.Repeat("数", 237) + "😀…"},
		{name: "invalid UTF-8", value: strings.Repeat("a", 238) + string([]byte{0xff}) + "😀", want: strings.Repeat("a", 238) + "�…"},
	}

	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			got := safeDeliveryLogText(test.value)
			if got != test.want {
				t.Fatalf("safeDeliveryLogText() = %q, want %q", got, test.want)
			}
			if !utf8.ValidString(got) {
				t.Fatalf("safeDeliveryLogText() returned invalid UTF-8: %q", got)
			}
			if length := deliveryLogTextLength(got); length > 240 {
				t.Fatalf("safeDeliveryLogText() UTF-16 length = %d, want <= 240", length)
			}
		})
	}
}
