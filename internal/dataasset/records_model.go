package dataasset

import (
	"crypto/aes"
	"crypto/cipher"
	"crypto/rand"
	"crypto/sha256"
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"regexp"
	"slices"
	"strings"
	"time"
)

type recError struct {
	status  int
	message string
}

func (e *recError) Error() string { return e.message }
func recBad(msg string) error     { return &recError{400, msg} }

var (
	recDenied    = &recError{403, "当前记录浏览或关联访问未获授权"}
	recGone      = &recError{404, "无可查看记录"}
	recStale     = &recError{409, "记录引用或表关系已变更，请重新打开"}
	recAmbiguous = &recError{409, "关联键命中多条记录，请管理员复核完整行键"}
	recConflict  = &recError{409, "配置版本已更新，请重新加载"}
)

type recSystem struct {
	ID      string `json:"id"`
	Code    string `json:"systemCode"`
	Name    string `json:"name"`
	Enabled bool   `json:"enabled"`
	Version int    `json:"version"`
}
type recMember struct {
	ID      string   `json:"id"`
	TableID string   `json:"tableId"`
	Name    string   `json:"displayName"`
	Enabled bool     `json:"browseEnabled"`
	Keys    []string `json:"rowKey"`
	Display []string `json:"displayColumns"`
	Version int      `json:"version"`
}
type recPair struct {
	From string `json:"fromColumnId"`
	To   string `json:"toColumnId"`
}
type recRelation struct {
	ID           string    `json:"id"`
	From         string    `json:"fromMemberId"`
	To           string    `json:"toMemberId"`
	Name         string    `json:"name"`
	Reverse      string    `json:"reverseName"`
	Origin       string    `json:"origin"`
	ConstraintID string    `json:"constraintId,omitempty"`
	Status       string    `json:"status"`
	Version      int       `json:"version"`
	Pairs        []recPair `json:"pairs"`
}

func (r recRelation) sides(reverse bool) (string, string, []string, []string) {
	from, to := r.From, r.To
	var left, right []string
	for _, p := range r.Pairs {
		left = append(left, p.From)
		right = append(right, p.To)
	}
	if reverse {
		return to, from, right, left
	}
	return from, to, left, right
}

type recColumn struct {
	ID         string  `json:"id"`
	Name       string  `json:"columnName"`
	Meaning    string  `json:"effectiveText"`
	Source     *string `json:"sourceComment"`
	Version    int     `json:"version"`
	Key        bool    `json:"isKey"`
	Type       string  `json:"dataType"`
	internalID string
}
type recFilter struct {
	Column string `json:"columnId"`
	Value  string `json:"value"`
}
type recPolicy struct {
	Columns   []string    `json:"columns"`
	Relations []string    `json:"relations"`
	Filters   []recFilter `json:"filters"`
}
type recTable struct {
	recMember
	system, owner, table, objectID, scope, datasource, path, fingerprint string
	cols                                                                 map[string]recColumn
	policies                                                             []recPolicy
}
type recLink struct {
	Relation  string `json:"relationId"`
	Column    string `json:"columnId"`
	Name      string `json:"name"`
	Direction string `json:"direction"`
}
type recRow struct {
	Ref    string             `json:"rowRef,omitempty"`
	Values map[string]*string `json:"values"`
	Links  []recLink          `json:"links"`
	grants []recPolicy
}
type recPage struct {
	Kind    string      `json:"kind"`
	Member  string      `json:"memberId"`
	TableID string      `json:"tableId"`
	Owner   string      `json:"owner"`
	Table   string      `json:"tableName"`
	Columns []recColumn `json:"columns"`
	Items   []recRow    `json:"items"`
	Next    string      `json:"nextCursor"`
}
type recToken struct {
	Purpose, Actor, System, Member, Object, Criteria string
	Version                                          int
	Keys                                             []string
	Expires                                          int64
}

func recCipher() (cipher.AEAD, error) {
	key := os.Getenv("DATA_ASSET_ROW_KEY")
	if len(key) < 32 {
		return nil, errors.New("资产记录令牌密钥未配置")
	}
	sum := sha256.Sum256([]byte("asset-row-v1\x00" + key))
	block, err := aes.NewCipher(sum[:])
	if err != nil {
		return nil, err
	}
	return cipher.NewGCM(block)
}
func recSeal(t recToken) (string, error) {
	a, err := recCipher()
	if err != nil {
		return "", err
	}
	nonce := make([]byte, a.NonceSize())
	if _, err = rand.Read(nonce); err != nil {
		return "", err
	}
	t.Expires = time.Now().Add(20 * time.Minute).Unix()
	plain, err := json.Marshal(t)
	if err != nil {
		return "", err
	}
	return base64.RawURLEncoding.EncodeToString(a.Seal(nonce, nonce, plain, nil)), nil
}
func recOpen(token string, want recToken) (recToken, error) {
	var t recToken
	a, err := recCipher()
	if err != nil {
		return t, err
	}
	raw, err := base64.RawURLEncoding.DecodeString(token)
	if err != nil || len(raw) < a.NonceSize() {
		return t, recStale
	}
	plain, err := a.Open(nil, raw[:a.NonceSize()], raw[a.NonceSize():], nil)
	if err != nil || json.Unmarshal(plain, &t) != nil || t.Expires <= time.Now().Unix() || t.Actor != want.Actor || t.System != want.System || t.Member != want.Member || t.Object != want.Object || t.Purpose != want.Purpose || t.Version != want.Version || t.Criteria != want.Criteria {
		return t, recStale
	}
	return t, nil
}
func recStamp(v any) string { b, _ := json.Marshal(v); return fmt.Sprintf("%x", sha256.Sum256(b)) }
func (t recTable) token(actor, purpose, criteria string, keys []string) recToken {
	return recToken{Actor: actor, System: t.system, Member: t.ID, Object: t.objectID, Version: t.Version, Purpose: purpose, Criteria: criteria, Keys: keys}
}
func recContains(all, required []string) bool {
	for _, id := range required {
		if !slices.Contains(all, id) {
			return false
		}
	}
	return true
}
func recIdent(s string) string { return `"` + strings.ReplaceAll(s, `"`, `""`) + `"` }

var recLinkPattern = regexp.MustCompile(`^[A-Za-z][A-Za-z0-9_$#]*(\.[A-Za-z][A-Za-z0-9_$#]*)*$`)

func recSuffix(path string) (string, error) {
	if path == "DIRECT" {
		return "", nil
	}
	if !recLinkPattern.MatchString(path) {
		return "", recStale
	}
	return "@" + path, nil
}
func recDataKind(s string) string {
	switch s {
	case "NUMBER", "FLOAT":
		return "number"
	case "CHAR", "VARCHAR2", "NCHAR", "NVARCHAR2":
		return "string"
	case "DATE":
		return "date"
	case "CLOB", "NCLOB":
		return "lob"
	}
	if strings.HasPrefix(s, "TIMESTAMP") {
		if strings.Contains(s, "TIME ZONE") {
			return "timestampTZ"
		}
		return "timestamp"
	}
	return ""
}
func recKeyable(c recColumn) bool { k := recDataKind(c.Type); return k != "" && k != "lob" }
func recValidateMapping(r recRelation, left, right recTable) error {
	_, _, a, b := r.sides(false)
	if len(a) == 0 || len(b) != len(right.Keys) || !recContains(b, right.Keys) {
		return recBad("目标字段对须覆盖完整行键")
	}
	seen := map[string]bool{}
	for i, id := range a {
		l, lok := left.cols[id]
		rr, rok := right.cols[b[i]]
		if seen[id] || !lok || !rok || !recKeyable(l) || recDataKind(l.Type) != recDataKind(rr.Type) {
			return recBad("关联列不存在、类型不同或重复")
		}
		seen[id] = true
	}
	return nil
}
