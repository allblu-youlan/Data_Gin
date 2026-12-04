package reportoracle

import (
	"database/sql"
	"encoding/json"
	"testing"
)

func TestOracleJSONValueUsesDatabaseType(t *testing.T) {
	for _, tc := range []struct {
		dbType, text string
		valid        bool
		want         any
	}{
		{"NUMBER", "9007199254740993.1200", true, json.Number("9007199254740993.1200")},
		{"FLOAT", ".025", true, json.Number("0.025")},
		{"BINARY_INTEGER", "18", true, json.Number("18")},
		{"VARCHAR2", "000018", true, "000018"},
		{"NUMBER", "", false, (*json.Number)(nil)},
		{"VARCHAR2", "", false, (*string)(nil)},
	} {
		v, err := OracleJSONValue(tc.dbType, sql.NullString{String: tc.text, Valid: tc.valid})
		if err != nil || v != tc.want {
			t.Fatalf("%s %q returned (%#v, %v), want %#v", tc.dbType, tc.text, v, err, tc.want)
		}
	}
}
