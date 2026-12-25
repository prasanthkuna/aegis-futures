package binanceex

import (
	"crypto/hmac"
	"crypto/sha256"
	"encoding/hex"
	"net/url"
	"sort"
	"strings"
)

// CanonicalQuery builds a deterministic query string with sorted keys.
// The signature parameter is never included.
func CanonicalQuery(params url.Values) string {
	if len(params) == 0 {
		return ""
	}
	keys := make([]string, 0, len(params))
	for k := range params {
		if strings.EqualFold(k, "signature") {
			continue
		}
		keys = append(keys, k)
	}
	sort.Strings(keys)
	var b strings.Builder
	for i, k := range keys {
		vals := params[k]
		for j, v := range vals {
			if i > 0 || j > 0 {
				b.WriteByte('&')
			}
			b.WriteString(url.QueryEscape(k))
			b.WriteByte('=')
			b.WriteString(url.QueryEscape(v))
		}
	}
	return b.String()
}

// SignHMAC returns the hex HMAC-SHA256 of payload using secret.
func SignHMAC(secret, payload string) string {
	mac := hmac.New(sha256.New, []byte(secret))
	mac.Write([]byte(payload))
	return hex.EncodeToString(mac.Sum(nil))
}

// SignedQuery signs the canonical query and appends &signature=<hex> strictly last.
// The returned string is never re-encoded or re-sorted.
func SignedQuery(secret string, params url.Values) string {
	q := CanonicalQuery(params)
	sig := SignHMAC(secret, q)
	if q == "" {
		return "signature=" + sig
	}
	return q + "&signature=" + sig
}
