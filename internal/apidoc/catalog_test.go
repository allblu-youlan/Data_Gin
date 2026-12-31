package apidoc

import (
	"encoding/json"
	"reflect"
	"slices"
	"strings"
	"testing"

	"gin-biz-web-api/internal/reportoracle"
	"gin-biz-web-api/model"
)

func TestCatalogIncludesCompleteReferenceFields(t *testing.T) {
	var source struct {
		Title      string      `json:"title"`
		Operations []Operation `json:"operations"`
	}
	if err := json.Unmarshal(catalogJSON, &source); err != nil {
		t.Fatal(err)
	}
	if source.Title != "allblu开放接口文档" || len(source.Operations) != 45 {
		t.Fatalf("unexpected reference: %s, %d operations", source.Title, len(source.Operations))
	}
	seen := map[string]bool{}
	counts := map[string]int{"tmall-orders-realtime": 27, "tmall-sycm": 35, "tmall-sycm-hourly": 46, "tmall-sycm-overview-hourly": 60, "tmall-qztg": 90, "tmall-qztg-hourly": 102, "tmall-rqtg": 91, "tmall-rqtg-hourly": 119, "tmall-tot": 31}
	for _, operation := range source.Operations {
		t.Run(operation.ID, func(t *testing.T) {
			if seen[operation.ID] || model.OpenAPIPermissionLevel(operation.Permission) == 0 {
				t.Fatalf("duplicate ID or unknown permission: %s", operation.ID)
			}
			seen[operation.ID] = true
			assertNonNullableResponseFields(t, operation.ResponseFields, "")
			var example any
			if err := json.Unmarshal(operation.ResponseExample, &example); err != nil {
				t.Fatal(err)
			}
			assertExampleFields(t, example, operation.ResponseFields, "")
			if count, ok := counts[operation.ID]; ok {
				items := findField(operation.ResponseFields, "data", "items")
				if items == nil || len(items.Children) != count {
					t.Fatalf("expected all %d source fields inline", count)
				}
				for _, field := range items.Children {
					if !strings.Contains(field.Description, "单位/格式与使用说明") {
						t.Errorf("lost source type or units: %s", field.Name)
					}
				}
			}
		})
	}
}

func TestFeishuAttendanceContracts(t *testing.T) {
	common := "ID USER_ID USER_NAME EMPLOYEE_NO DEPARTMENT_NAME WORK_DATE MODIFIED_TIME"
	extras := map[string]string{
		"daily": "ATTENDANCE_GROUP_NAME SHIFT_NAME TIME_ZONE RESIGN_DATE REQUIRED_MINUTES ACTUAL_MINUTES OVERTIME_MINUTES LEAVE_MINUTES",
		"punch": "SOURCE_ROW_NO PUNCH_INDEX PUNCH_TYPE TIME_CODE RESULT_CODE PUNCH_TIME_TEXT RESULT_TEXT FEATURE_DATE GROUP_NAME GROUP_TYPE DAY_TYPE SOURCE_PUNCH_NO PUNCH_TITLE FEATURE_PUNCH_TIME_TEXT SHIFT_TIME_TEXT PUNCH_SHIFT_TIME_TEXT PUNCH_STATUS PUNCH_SUB_STATUS STATUS_MESSAGE PUNCH_LOCATION_NAME REMARK",
		"item":  "SOURCE_ROW_NO ITEM_SEQ METRIC_CODE METRIC_TITLE VALUE_TEXT DURATION_DAY DURATION_HALF_DAY DURATION_HOUR DURATION_HALF_HOUR DURATION_MINUTE",
	}
	registered := map[string]bool{}
	for kind := range extras {
		registered["POST /api/open/feishu/attendance/"+kind+"/query"] = true
	}
	document, err := Build(registered)
	if err != nil {
		t.Fatal(err)
	}
	if len(document.Groups) != 1 || document.Groups[0].Code != "feishu_attendance.read" || len(document.Groups[0].Children) != 3 {
		t.Fatalf("missing attendance documentation group: %+v", document.Groups)
	}
	for _, category := range document.Groups[0].Children {
		if len(category.Operations) != 1 {
			t.Fatalf("expected one operation per attendance permission: %+v", category)
		}
		op := category.Operations[0]
		kind := strings.TrimSuffix(strings.TrimPrefix(op.Permission, "feishu_attendance."), ".read")
		t.Run(kind, func(t *testing.T) {
			if op.Method != "POST" || op.Path != "/api/open/feishu/attendance/"+kind+"/query" || !strings.Contains(op.Authentication, "token") {
				t.Fatalf("incorrect route or authentication: %+v", op)
			}
			for _, name := range []string{"startDate", "endDate", "filters"} {
				field := findField(op.RequestFields, name)
				if field == nil || !field.Required || field.Location != "body" {
					t.Errorf("missing required body field: %s", name)
				}
			}
			filters := findField(op.RequestFields, "filters")
			if filters == nil || len(filters.Children) != 2 {
				t.Fatal("expected exactly the name and department filters")
			}
			for _, name := range []string{"USER_NAME", "DEPARTMENT_NAME"} {
				field := findField(filters.Children, name)
				if field == nil || !field.Required || field.Type != "string" {
					t.Errorf("missing required exact filter %s", name)
				}
			}
			items := findField(op.ResponseFields, "data", "items")
			if items == nil {
				t.Fatal("missing items")
			}
			var names []string
			columns := reportoracle.FeishuAttendanceColumns(reportoracle.FeishuAttendanceDataset(kind))
			if len(columns) != len(items.Children) {
				t.Fatal("attendance column count mismatch")
			}
			for i, field := range items.Children {
				wantType := "string"
				if columns[i].DataType == "NUMBER" {
					wantType = "number"
				}
				names = append(names, field.Name)
				if field.Type != wantType || field.Name != columns[i].Name || field.Nullable || field.Description == "" {
					t.Errorf("source column type or description mismatch: %+v", field)
				}
			}
			if want := strings.Fields(common + " " + extras[kind]); !reflect.DeepEqual(names, want) {
				t.Errorf("source field contract = %v, want %v", names, want)
			}
			pagination := findField(op.ResponseFields, "data", "pagination")
			if pagination == nil || len(pagination.Children) != 3 || findField(pagination.Children, "hasMore") == nil || findField(op.ResponseFields, "data", "total") != nil {
				t.Error("expected page/pageSize/hasMore pagination without total")
			}
			errors := map[int]string{}
			for _, entry := range op.Errors {
				errors[entry.Status] = entry.Code
			}
			if want := (map[int]string{401: "100401", 403: "100403", 422: "100422", 429: "100429", 500: "100500", 503: "100503"}); !reflect.DeepEqual(errors, want) {
				t.Errorf("errors = %v", errors)
			}
			var notes strings.Builder
			for _, note := range op.Notes {
				notes.WriteString(note.Title + note.Body)
			}
			for _, term := range []string{"31", "300", "30", "手机号", "USER_ID", "部门全称", "数据范围授权", "MODIFIED_TIME", "02:00", "非实时", "URL", "未知字段"} {
				if !strings.Contains(notes.String(), term) {
					t.Errorf("missing contract explanation: %s", term)
				}
			}
		})
	}
}

func TestBuildUsesRegisteredRoutesAndSharedPermissionHierarchy(t *testing.T) {
	document, err := Build(map[string]bool{
		"POST /api/open/tmall/sycm/overview/hourly/query": true,
		"POST /api/open/tmall/rqtg/query":                 true,
		"POST /api/open/tmall/rqtg/hourly/query":          true,
		"GET /api/open/bojun/orders/query":                true,
		"POST /api/unknown":                               true,
	})
	if err != nil {
		t.Fatal(err)
	}
	if len(document.Groups) != 1 || document.Groups[0].Code != model.PermissionTmallRead {
		t.Fatalf("unexpected groups: %+v", document.Groups)
	}
	children := document.Groups[0].Children
	want := map[string][]string{
		model.PermissionTmallSycmRead: {"tmall-sycm-overview-hourly"},
		model.PermissionTmallRqtgRead: {"tmall-rqtg", "tmall-rqtg-hourly"},
	}
	if len(children) != len(want) {
		t.Fatalf("unexpected Tmall categories: %+v", children)
	}
	for _, child := range children {
		var ids []string
		for _, operation := range child.Operations {
			if operation.ParentPermission != model.PermissionTmallRead {
				t.Fatalf("incorrect parent for %s: %s", operation.ID, operation.ParentPermission)
			}
			ids = append(ids, operation.ID)
		}
		if !slices.Equal(ids, want[child.Code]) {
			t.Fatalf("%s operations = %v, want %v", child.Code, ids, want[child.Code])
		}
		delete(want, child.Code)
	}
	empty, err := Build(nil)
	if err != nil || empty.Groups == nil || len(empty.Groups) != 0 {
		t.Fatalf("empty catalog: %+v, %v", empty, err)
	}
}

func TestYouzanCatalogPublishesIndependentQueryContracts(t *testing.T) {
	document, err := Build(map[string]bool{
		"POST /api/open/youzan/orders/query":       true,
		"POST /api/open/youzan/orders/items/query": true,
	})
	if err != nil {
		t.Fatal(err)
	}
	if len(document.Groups) != 1 || document.Groups[0].Code != "youzan.read" || len(document.Groups[0].Children) != 2 {
		t.Fatalf("expected Youzan parent with two query permissions: %+v", document.Groups)
	}
	contracts := map[string]struct {
		path    string
		fields  string
		filters string
		numbers string
	}{
		"youzan.orders.read": {
			path: "/api/open/youzan/orders/query",
			fields: `ID TID STATUS STATUS_STR TYPE NODE_KDT_ID ROOT_KDT_ID SHOP_NAME CREATED UPDATE_TIME PAY_TIME SUCCESS_TIME
				CONSIGN_TIME CONFIRM_TIME TOTAL_FEE POST_FEE PAYMENT REFUND_STATE CREATED_DWD MODIFIED_DWD PAY_TYPE
				TEAM_TYPE CLOSE_TYPE EXPRESS_TYPE ORDER_TAGS_IS_MEMBER IS_SETTLE IS_PAYED IS_SECURED_TRANSACTIONS
				IS_FEEDBACK IS_REFUND IS_FROM_CART SETTLE_TIME IS_POINTS_ORDER BUYER_NAME ORDER_EXTRA_IS_MEMBER
				SERVICE_GUIDE_STAFF SERVICE_GUIDE_NAME SERVICE_GUIDE_SHOP_NO ORDER_SALES_STAFF ORDER_SALES_NAME
				ORDER_SALES_SHOP_NO SERIAL_NO EXPIRED_TIME IS_RETAIL_ORDER PAY_TYPE_STR PAY_TYPE_DESC IS_OFFLINE_ORDER
				PLATFORM WX_ENTRANCE ORDER_MARK BOOK_KEY BIZ_SOURCE YZ_OPEN_ID BUYER_PHONE FANS_TYPE FANS_ID
				FANS_NICKNAME OUTER_USER_ID TRANSACTION OUTER_TRANSACTIONS BUYER_MESSAGE STAR TRADE_MEMO RECEIVER_NAME
				RECEIVER_TEL DELIVERY_PROVINCE DELIVERY_CITY DELIVERY_DISTRICT DELIVERY_ADDRESS ADDRESS_EXTRA
				DELIVERY_POSTAL_CODE SELF_FETCH_INFO TOTAL_RESULTS TRACE_ID ETL_PLATFORM_JSON_ID INTERFACE_FLAG
				PLATFORM_NAME ODS_YOUZAN_ORDERS_ID`,
			numbers: "ID TYPE PAY_TYPE TEAM_TYPE CLOSE_TYPE EXPRESS_TYPE REFUND_STATE FANS_TYPE TOTAL_FEE POST_FEE PAYMENT STAR TOTAL_RESULTS ETL_PLATFORM_JSON_ID ODS_YOUZAN_ORDERS_ID",
			filters: "TID STATUS NODE_KDT_ID ROOT_KDT_ID",
		},
		"youzan.order_items.read": {
			path: "/api/open/youzan/orders/items/query",
			fields: `ID TID OID TITLE NUM ITEM_ID SKU_ID ITEM_NO SKU_NO ITEM_BARCODE SKU_BARCODE PRICE DISCOUNT_PRICE
				TOTAL_FEE PAYMENT CREATED UPDATE_TIME CREATED_DWD MODIFIED_DWD ITEM_TYPE OUTER_SKU_ID BUYER_MESSAGES
				ROOT_ITEM_ID ROOT_SKU_ID UNIFIED_ITEM_ID UNIFIED_SKU_ID SKU_PROPERTIES_NAME OUTER_ITEM_ID POINTS_PRICE
				EXPRESS_PAY_MODE PIC_PATH GOODS_URL ALIAS IS_PRESENT IS_COMBO SKU_UNIQUE_CODE PRE_SALE_TYPE IS_PRE_SALE
				IS_CROSS_BORDER CUSTOMS_CODE CROSS_BORDER_TRADE_MODE ORIGIN_PLACE_CODE SUB_ORDER_NO FENXIAO_PRICE
				FENXIAO_PAYMENT WEIGHT IS_DELIVER_GOODS SHOP_ORG_ID ETL_PLATFORM_JSON_ID INTERFACE_FLAG PLATFORM_NAME
				ODS_YOUZAN_ORDERS_ITEM_ID SKU_8 ORIGINAL_SKU_ID IS_COMBINE`,
			numbers: "ID ITEM_TYPE NUM PRICE TOTAL_FEE PAYMENT POINTS_PRICE DISCOUNT_PRICE FENXIAO_PRICE FENXIAO_PAYMENT ETL_PLATFORM_JSON_ID ODS_YOUZAN_ORDERS_ITEM_ID",
			filters: "TID OID ITEM_ID SKU_ID SKU_NO",
		},
	}
	for _, category := range document.Groups[0].Children {
		t.Run(category.Code, func(t *testing.T) {
			contract, ok := contracts[category.Code]
			if !ok || len(category.Operations) != 1 {
				t.Fatalf("unexpected permission operations: %+v", category)
			}
			operation := category.Operations[0]
			if operation.Method != "POST" || operation.Path != contract.path || operation.ParentPermission != "youzan.read" {
				t.Fatalf("unexpected route contract: %+v", operation)
			}
			items := findField(operation.ResponseFields, "data", "items")
			if items == nil {
				t.Fatal("missing Youzan items contract")
			}
			if len(items.Children) != len(strings.Fields(contract.fields)) {
				t.Fatalf("expected %d Youzan fields, got %d", len(strings.Fields(contract.fields)), len(items.Children))
			}
			for i, name := range strings.Fields(contract.fields) {
				if items.Children[i].Name != name {
					t.Errorf("field %d = %s, want %s", i, items.Children[i].Name, name)
				}
				field := findField(items.Children, name)
				wantType := "string"
				if slices.Contains(strings.Fields(contract.numbers), name) {
					wantType = "number"
				}
				if field == nil || field.Type != wantType || field.Nullable || !field.Required {
					t.Errorf("%s has an unexpected type or optionality: %+v", name, field)
				}
			}
			filters := findField(operation.RequestFields, "filters")
			if filters == nil || len(filters.Children) != len(strings.Fields(contract.filters)) {
				t.Fatalf("unexpected filters: %+v", filters)
			}
			for _, name := range strings.Fields(contract.filters) {
				if findField(filters.Children, name) == nil {
					t.Errorf("missing exact filter %s", name)
				}
			}
			for _, name := range []string{"startTime", "endTime"} {
				field := findField(operation.RequestFields, name)
				if field == nil || field.Required {
					t.Errorf("%s must allow precise TID requests without a time range", name)
				}
			}
			var request struct {
				TimeField string `json:"timeField"`
			}
			if err := json.Unmarshal(operation.RequestExample, &request); err != nil || request.TimeField != "modifiedDwd" {
				t.Errorf("example should demonstrate warehouse incremental time: %+v, %v", request, err)
			}
			var response struct {
				Code int    `json:"code"`
				Msg  string `json:"msg"`
				Data struct {
					Items []map[string]any `json:"items"`
				} `json:"data"`
			}
			if err := json.Unmarshal(operation.ResponseExample, &response); err != nil || response.Code != 0 || response.Msg != "请求成功" || len(response.Data.Items) != 1 {
				t.Fatalf("unexpected response example: %+v, %v", response, err)
			}
			example := response.Data.Items[0]
			if len(example) != len(items.Children) {
				t.Errorf("example contains %d fields, want %d", len(example), len(items.Children))
			}
			for _, field := range items.Children {
				value, exists := example[field.Name]
				if !exists {
					t.Errorf("example is missing %s", field.Name)
					continue
				}
				if !exampleMatchesType(value, field.Type) {
					t.Errorf("%s example must have type %s", field.Name, field.Type)
				}
			}
		})
	}
}

func findField(fields []Field, path ...string) *Field {
	for i := range fields {
		if fields[i].Name == path[0] {
			if len(path) == 1 {
				return &fields[i]
			}
			return findField(fields[i].Children, path[1:]...)
		}
	}
	return nil
}

func assertExampleFields(t *testing.T, example any, fields []Field, path string) {
	t.Helper()
	switch value := example.(type) {
	case nil:
		t.Errorf("response example contains null: %s", path)
	case map[string]any:
		for name, child := range value {
			field := findField(fields, name)
			if field == nil {
				t.Errorf("example field has no inline definition: %s%s", path, name)
				continue
			}
			if (field.Type == "number" || field.Type == "string") && !exampleMatchesType(child, field.Type) {
				t.Errorf("%s%s example has type %T, want %s", path, name, child, field.Type)
			}
			assertExampleFields(t, child, field.Children, path+name+".")
		}
	case []any:
		for _, child := range value {
			assertExampleFields(t, child, fields, path+"[].")
		}
	}
}

func assertNonNullableResponseFields(t *testing.T, fields []Field, path string) {
	t.Helper()
	for _, field := range fields {
		fieldPath := path + field.Name
		if field.Nullable || strings.Contains(field.Type, "null") {
			t.Errorf("response field allows null: %s", fieldPath)
		}
		assertNonNullableResponseFields(t, field.Children, fieldPath+".")
	}
}

func exampleMatchesType(value any, want string) bool {
	switch value.(type) {
	case float64:
		return want == "number"
	case string:
		return want == "string"
	default:
		return false
	}
}

func TestNoticeDocsUseStandalonePermission(t *testing.T) {
	doc, err := Build(map[string]bool{"POST /api/open/notice-events": true})
	if err != nil || len(doc.Groups) != 1 || doc.Groups[0].Code != "notice.report" || len(doc.Groups[0].Children) != 1 {
		t.Fatal("notice docs missing")
	}
	op := doc.Groups[0].Children[0].Operations[0]
	if op.Permission != "notice.report" || op.ParentPermission != "" || !strings.Contains(string(op.RequestExample), "NOTICE_RECEIVED") {
		t.Fatal("incorrect standalone operation")
	}
}
