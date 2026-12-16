package qimaisync

import (
	"io"
	"reflect"
	"strings"
	"testing"
	"time"

	"github.com/godror/godror"
)

func TestTablesPreserveEverySalesAndRefundColumn(t *testing.T) {
	tables := Tables()
	if len(tables) != 2 {
		t.Fatalf("got %d tables, want 2", len(tables))
	}
	for index, test := range []struct {
		source, target, stage string
		keys, targets         []string
	}{
		{
			"qimai_01_sales_order", "QIMAI_01_SALES_ORDER", "QIMAI_SALES_STAGE", []string{"STORE_ID", "ORDER_NO"},
			[]string{"ORDER_NO", "STORE_ID", "STORE_NAME", "STORE_CODE", "ORDERED_AT", "PAID_AT", "COMPLETED_AT", "ORDER_STATUS_CODE", "ORDER_STATUS", "PAY_STATUS_CODE", "PAY_STATUS", "PAYABLE_AMOUNT_FEN", "DISCOUNT_AMOUNT_FEN", "PAID_AMOUNT_FEN", "MERCHANT_RECEIPT_FEN", "REFUND_AMOUNT_FEN", "BALANCE_REFUND_FEN", "REFUND_STATUS_CODE", "REFUND_STATUS", "TABLE_NAME", "TABLE_AREA_NAME", "BUYER_PHONE", "PAYER_PHONE"},
		},
		{
			"qimai_05_refund_order", "QIMAI_05_REFUND_ORDER", "QIMAI_REFUND_STAGE", []string{"STORE_ID", "REFUND_NO"},
			[]string{"ORDER_NO", "STORE_ID", "STORE_NAME", "STORE_CODE", "REFUND_NO", "ORIGINAL_ORDER_NO", "MERCHANT_DEDUCT_AMOUNT", "PAID_REFUND_AMOUNT_FEN", "BALANCE_REFUND_FEN", "REFUND_APPLIED_AT", "REFUND_PROCESSED_AT", "REFUND_STATUS_CODE", "REFUND_STATUS", "REFUND_REASON", "REFUND_AMOUNT_CHECK_RESULT", "REFUND_LEVEL_CODE", "REFUND_LEVEL"},
		},
	} {
		table := tables[index]
		if table.Source != test.source || table.Target != test.target || table.Stage != test.stage || !reflect.DeepEqual(table.Keys, test.keys) {
			t.Errorf("incorrect table identity or keys at %d", index)
		}
		var targets []string
		for _, column := range table.Columns {
			targets = append(targets, column.Target)
			if column.Source == "" || column.DataType == "" || column.DDLType == "" {
				t.Errorf("incomplete mapping for %s", column.Target)
			}
		}
		if !reflect.DeepEqual(targets, test.targets) {
			t.Errorf("mapped targets = %v, want %v", targets, test.targets)
		}
	}
	// Callers must not be able to modify the shared allowlist or key definition.
	tables[0].Columns[0].Source = "unexpected"
	tables[0].Keys[0] = "unexpected"
	if Tables()[0].Columns[0].Source != "订单号" || Tables()[0].Keys[0] != "STORE_ID" {
		t.Fatal("table metadata was mutated through a previous result")
	}
}

func TestNormalizeRowPreservesDecimalNullDateAndLongText(t *testing.T) {
	table := Table{Columns: []Column{
		{Target: "AMOUNT", DataType: "NUMBER"},
		{Target: "MISSING", DataType: "NUMBER"},
		{Target: "PAID_AT", DataType: "TIMESTAMP"},
		{Target: "REASON", DataType: "NCLOB"},
	}}
	longText := strings.Repeat("退款原因", 2000)
	row, err := NormalizeRow(table, []any{[]byte("999999999999999999.12"), nil, "2026-12-16 08:31:15.1234567", longText})
	if err != nil {
		t.Fatal(err)
	}
	if row[0] != godror.Number("999999999999999999.12") || row[1] != nil {
		t.Fatal("decimal precision or NULL was lost")
	}
	date, ok := row[2].(time.Time)
	if !ok || date.Format("2006-01-02 15:04:05.999999999 -0700") != "2026-12-16 08:31:15.1234567 +0800" {
		t.Fatalf("incorrect date value: %v", row[2])
	}
	lob, ok := row[3].(godror.Lob)
	if !ok || !lob.IsClob {
		t.Fatal("long text was not bound as a CLOB")
	}
	text, err := io.ReadAll(lob.Reader)
	if err != nil || string(text) != longText {
		t.Fatal("long text was truncated")
	}
}

func TestNormalizeRowConvertsSQLServerTimeWithoutChangingWallClock(t *testing.T) {
	value := time.Date(2026, 12, 16, 8, 30, 0, 500, time.UTC)
	row, err := NormalizeRow(Table{Columns: []Column{{Target: "ORDERED_AT", DataType: "TIMESTAMP"}, {Target: "NUMBER", DataType: "NUMBER"}}}, []any{value, int64(170001)})
	if err != nil {
		t.Fatal(err)
	}
	if got, ok := row[0].(time.Time); !ok || got.Hour() != 8 || got.Nanosecond() != 500 || row[1] != godror.Number("170001") {
		t.Fatal("SQL Server datetime or numeric value changed")
	}
}

func TestSourceDatetimePrecisionFitsTargetDDL(t *testing.T) {
	for _, table := range Tables() {
		for _, column := range table.Columns {
			if column.DataType == "TIMESTAMP" && column.DDLType != "TIMESTAMP(9)" {
				t.Errorf("%s.%s would round SQL Server datetime2 values", table.Target, column.Target)
			}
		}
	}
}

func TestNormalizeRowRejectsMalformedValuesWithoutExposingThem(t *testing.T) {
	for _, test := range []struct{ name, dataType, value string }{
		{"number", "NUMBER", "private-invalid-amount"},
		{"date", "TIMESTAMP", "private-invalid-date"},
	} {
		t.Run(test.name, func(t *testing.T) {
			_, err := NormalizeRow(Table{Columns: []Column{{Target: "FIELD", DataType: test.dataType}}}, []any{test.value})
			if err == nil || strings.Contains(err.Error(), test.value) {
				t.Fatal("malformed value was accepted or exposed")
			}
		})
	}
	if _, err := NormalizeRow(Table{Columns: []Column{{Target: "FIELD", DataType: "NUMBER"}}}, nil); err == nil {
		t.Fatal("mismatched row width was accepted")
	}
}

func TestNormalizeRowRejectsOraclePrecisionLoss(t *testing.T) {
	table := Table{Columns: []Column{{Target: "AMOUNT", DataType: "NUMBER", DDLType: "NUMBER"}}}
	if _, err := NormalizeRow(table, []any{"123456789012345678901234567890123456789"}); err == nil {
		t.Fatal("more than 38 significant digits would be rounded by Oracle")
	}
	row, err := NormalizeRow(table, []any{"12345678901234567890123456789012345678"})
	if err != nil || row[0] != godror.Number("12345678901234567890123456789012345678") {
		t.Fatal("38 significant digits were not preserved")
	}
}
