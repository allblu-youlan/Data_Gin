package reportoracle

import (
	"database/sql"
	"errors"
	"strings"
	"testing"
	"time"

	"github.com/godror/godror"
)

func TestOperationProcedureBindsInputsAndOutputsWithoutInterpolatingValues(t *testing.T) {
	unsafeValue := "x'); DELETE FROM ORDERS; --"
	statement, arguments, outputs, err := buildOperationProcedureCall(ProcedureRef{Owner: "demo", Package: "pkg", Name: "sync"}, []ProcedureValue{{Name: "P_CODE", Direction: "IN", DataType: "VARCHAR2", Value: unsafeValue}, {Name: "P_COUNT", Direction: "IN/OUT", DataType: "NUMBER", Value: "9007199254740993"}, {Name: "R_FLAG", Direction: "OUT", DataType: "VARCHAR2"}})
	if err != nil {
		t.Fatal(err)
	}
	if statement != "BEGIN DEMO.PKG.SYNC(P_CODE => :arg_1, P_COUNT => :arg_2, R_FLAG => :arg_3); END;" || strings.Contains(statement, unsafeValue) {
		t.Fatalf("unsafe statement: %s", statement)
	}
	if arguments[0].(sql.NamedArg).Value != unsafeValue {
		t.Fatalf("input changed: %+v", arguments[0])
	}
	inout := arguments[1].(sql.NamedArg).Value.(sql.Out)
	if !inout.In || *inout.Dest.(*godror.Number) != godror.Number("9007199254740993") {
		t.Fatalf("IN OUT binding=%+v", inout)
	}
	*inout.Dest.(*godror.Number) = godror.Number("9007199254740994")
	flag := arguments[2].(sql.NamedArg).Value.(sql.Out)
	*flag.Dest.(*string) = "执行成功"
	if outputs["P_COUNT"].value() != "9007199254740994" || outputs["R_FLAG"].value() != "执行成功" {
		t.Fatalf("outputs=%+v", outputs)
	}
}

func TestOperationValuesPreserveDecimalsAndBindDates(t *testing.T) {
	value, err := OperationValue("NUMBER", "12345678901234567890.123456")
	if err != nil || value != godror.Number("12345678901234567890.123456") {
		t.Fatalf("decimal=%v error=%v", value, err)
	}
	value, err = OperationValue("DATE", "2026-10-22")
	if err != nil || value.(time.Time).Format("2006-01-02") != "2026-10-22" {
		t.Fatalf("date=%v error=%v", value, err)
	}
	for _, test := range []struct{ name, dataType, value string }{{"invalid number", "NUMBER", "1 OR 1=1"}, {"invalid date", "DATE", "tomorrow"}, {"unsupported type", "SYS_REFCURSOR", ""}} {
		t.Run(test.name, func(t *testing.T) {
			if _, err := OperationValue(test.dataType, test.value); err == nil {
				t.Fatal("invalid input accepted")
			}
		})
	}
}

func TestOperationDateValuesPreserveFormatsAndTimezones(t *testing.T) {
	for _, dataType := range []string{"DATE", "TIMESTAMP", "TIMESTAMP(6) WITH TIME ZONE"} {
		t.Run(dataType, func(t *testing.T) {
			for _, test := range []struct{ name, value, want string }{
				{"explicit timezone", "2026-10-22T08:30:45.123456789+05:30", "2026-10-22T08:30:45.123456789+05:30"},
				{"space fractional seconds", "2026-10-22 08:30:45.123456789", "2026-10-22T08:30:45.123456789+08:00"},
				{"T fractional seconds", "2026-10-22T08:30:45.123456789", "2026-10-22T08:30:45.123456789+08:00"},
				{"space minutes", "2026-10-22 08:30", "2026-10-22T08:30:00+08:00"},
				{"T minutes", "2026-10-22T08:30", "2026-10-22T08:30:00+08:00"},
				{"date", "2026-10-22", "2026-10-22T00:00:00+08:00"},
				{"slash seconds", "2026/1/2 08:30:45", "2026-01-02T08:30:45+08:00"},
				{"slash date", "2026/1/2", "2026-01-02T00:00:00+08:00"},
				{"Shanghai daylight saving", "1986-07-01 08:30:45", "1986-07-01T08:30:45+09:00"},
			} {
				t.Run(test.name, func(t *testing.T) {
					value, err := OperationValue(dataType, test.value)
					if err != nil {
						t.Fatal(err)
					}
					date, ok := value.(time.Time)
					if !ok || date.Format(time.RFC3339Nano) != test.want {
						t.Fatalf("date=%v (%T), want %s", value, value, test.want)
					}
				})
			}
		})
	}
}

func TestOperationDateValuesReturnLocationError(t *testing.T) {
	original := operationDateLocation
	t.Cleanup(func() { operationDateLocation = original })
	want := errors.New("timezone data unavailable")
	operationDateLocation = func() (*time.Location, error) { return nil, want }
	for _, dataType := range []string{"DATE", "TIMESTAMP"} {
		t.Run(dataType, func(t *testing.T) {
			if _, err := OperationValue(dataType, "2026-10-22"); !errors.Is(err, want) {
				t.Fatalf("error=%v, want %v", err, want)
			}
		})
	}
}

func TestOperationDateValuesAcceptCommonExcelFormats(t *testing.T) {
	for _, dataType := range []string{"DATE", "TIMESTAMP"} {
		t.Run(dataType, func(t *testing.T) {
			for _, date := range []struct{ name, value string }{
				{"dash padded", "2026-09-03"},
				{"dash unpadded", "2026-9-3"},
				{"slash padded", "2026/09/03"},
				{"slash unpadded", "2026/9/3"},
				{"dot padded", "2026.09.03"},
				{"dot unpadded", "2026.9.3"},
				{"Chinese padded", "2026年09月03日"},
				{"Chinese unpadded", "2026年9月3日"},
			} {
				t.Run(date.name, func(t *testing.T) {
					for _, clock := range []struct{ name, value, want string }{
						{"date only", "", "00:00:00"},
						{"minutes", " 11:39", "11:39:00"},
						{"seconds", " 11:39:27", "11:39:27"},
						{"fractional seconds", " 11:39:27.123456789", "11:39:27.123456789"},
					} {
						t.Run(clock.name, func(t *testing.T) {
							value, err := OperationValue(dataType, date.value+clock.value)
							if err != nil {
								t.Fatal(err)
							}
							got, ok := value.(time.Time)
							want := "2026-09-03T" + clock.want + "+08:00"
							if !ok || got.Format(time.RFC3339Nano) != want {
								t.Fatalf("date=%v (%T), want %s", value, value, want)
							}
						})
					}
				})
			}
			for _, test := range []struct{ name, value, want string }{
				{"job 234 slash minutes", "2026/09/30 11:39", "2026-09-30T11:39:00+08:00"},
				{"unpadded clock", "2026/9/3 8:4:5", "2026-09-03T08:04:05+08:00"},
				{"ISO T unpadded date", "2026-9-3T11:39", "2026-09-03T11:39:00+08:00"},
				{"whitespace", " \t2026/09/30\u00a0\t11:39\r\n", "2026-09-30T11:39:00+08:00"},
				{"leap day", "2024/2/29 11:39", "2024-02-29T11:39:00+08:00"},
				{"UTC", "2026-09-30T11:39:27.123Z", "2026-09-30T11:39:27.123Z"},
			} {
				t.Run(test.name, func(t *testing.T) {
					value, err := OperationValue(dataType, test.value)
					if err != nil {
						t.Fatal(err)
					}
					got, ok := value.(time.Time)
					if !ok || got.Format(time.RFC3339Nano) != test.want {
						t.Fatalf("date=%v (%T), want %s", value, value, test.want)
					}
				})
			}
		})
	}
}

func TestOperationDateValuesRejectInvalidAndAmbiguousInputs(t *testing.T) {
	for _, dataType := range []string{"DATE", "TIMESTAMP"} {
		t.Run(dataType, func(t *testing.T) {
			for _, test := range []struct{ name, value string }{
				{"invalid day", "2026/09/31 11:39"},
				{"invalid leap day", "2026年2月29日"},
				{"invalid month", "2026.13.3"},
				{"invalid hour", "2026-9-3 24:00"},
				{"invalid minute", "2026/9/3 11:60"},
				{"invalid second", "2026.9.3 11:39:60"},
				{"ambiguous day month", "09/03/2026 11:39"},
				{"mixed separators", "2026/09-03 11:39"},
				{"trailing garbage", "2026/09/03 11:39 pending"},
				{"null text", "NULL"},
				{"Excel serial delegated to importer", "46298.5"},
				{"compact numeric date delegated to importer", "20260903"},
			} {
				t.Run(test.name, func(t *testing.T) {
					value, err := OperationValue(dataType, test.value)
					if err == nil || value != nil || !strings.Contains(err.Error(), test.value) {
						t.Fatalf("invalid date %q: value=%v error=%v", test.value, value, err)
					}
				})
			}
			if value, err := OperationValue(dataType, " \t\u00a0\r\n"); err != nil || value != nil {
				t.Fatalf("blank date: value=%v error=%v", value, err)
			}
		})
	}
}

func TestOperationProcedureEmptyInputsBindNull(t *testing.T) {
	for _, kind := range []string{"VARCHAR2", "NUMBER", "DATE", "TIMESTAMP", "CLOB", "NCLOB"} {
		t.Run(kind, func(t *testing.T) {
			_, arguments, outputs, err := buildOperationProcedureCall(ProcedureRef{Owner: "DEMO", Name: "SYNC"}, []ProcedureValue{
				{Name: "P_VALUE", Direction: "IN", DataType: kind},
				{Name: "P_RESULT", Direction: "IN OUT", DataType: kind},
			})
			if err != nil {
				t.Fatal(err)
			}
			if value := arguments[0].(sql.NamedArg).Value; value != nil {
				t.Fatalf("empty %s input = %#v, want NULL", kind, value)
			}
			inout := arguments[1].(sql.NamedArg).Value.(sql.Out)
			if !inout.In || outputs["P_RESULT"].value() != "" {
				t.Fatalf("empty IN OUT binding = %+v", inout)
			}
		})
	}
}
