package reportoracle

import (
	"database/sql"
	"encoding/json"

	"gin-biz-web-api/pkg/dbnumber"
)

// bojunNumberDest reads NUMBER as exact decimal text, including driver forms such as ".5".
type bojunNumberDest struct {
	target **json.Number
}

func (dest bojunNumberDest) Scan(source any) error {
	var raw sql.NullString
	if err := raw.Scan(source); err != nil {
		return err
	}
	if !raw.Valid {
		*dest.target = nil
		return nil
	}
	number, err := dbnumber.Parse(raw.String)
	if err != nil {
		return err
	}
	*dest.target = &number
	return nil
}
