// Package dbnumber represents database decimals as exact JSON numbers.
package dbnumber

import (
	"encoding/json"
	"errors"
	"regexp"
	"strings"
)

var decimal = regexp.MustCompile(`^([+-]?)([0-9]*)(?:\.([0-9]*))?([eE][+-]?[0-9]+)?$`)

// Parse retains significant digits and scale, including for Oracle values
// such as ".25" whose decimal representation needs a leading zero in JSON.
func Parse(text string) (json.Number, error) {
	text = strings.TrimSpace(text)
	if len(text) > 0 && (text[0] == '-' || text[0] >= '0' && text[0] <= '9') && json.Valid([]byte(text)) {
		return json.Number(text), nil
	}
	parts := decimal.FindStringSubmatch(text)
	if parts == nil || parts[2] == "" && parts[3] == "" {
		return "", errors.New("invalid database number")
	}
	whole := strings.TrimLeft(parts[2], "0")
	if whole == "" {
		whole = "0"
	}
	if parts[1] == "-" {
		whole = "-" + whole
	}
	if parts[3] != "" {
		whole += "." + parts[3]
	}
	return json.Number(whole + parts[4]), nil
}
