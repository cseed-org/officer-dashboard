package bundle

import (
	"encoding/base64"
	"encoding/json"
	"regexp"
	"strings"
)

var (
	uuidRE    = regexp.MustCompile(`^[0-9a-fA-F]{8}-[0-9a-fA-F]{4}-[0-9a-fA-F]{4}-[0-9a-fA-F]{4}-[0-9a-fA-F]{12}$`)
	accountRE = regexp.MustCompile(`^[0-9a-fA-F]{32}$`)
)

// TunnelID reports whether data is a Cloudflare tunnel token and returns the tunnel ID
// in it. A token is base64 JSON with exactly the fields cloudflared reads: "a", the
// account tag (32 hex digits), "t", the tunnel ID (a UUID), and "s", the tunnel secret
// (base64 of at least 32 bytes). Anything less is not taken for a token. The secret is
// never kept.
func TunnelID(data []byte) (string, bool) {
	tok := strings.TrimSpace(string(data))
	if len(tok) < 40 || len(tok) > 16<<10 {
		return "", false
	}
	for _, enc := range []*base64.Encoding{base64.StdEncoding, base64.RawStdEncoding, base64.URLEncoding, base64.RawURLEncoding} {
		raw, err := enc.DecodeString(tok)
		if err != nil {
			continue
		}
		var v struct {
			A string `json:"a"`
			T string `json:"t"`
			S string `json:"s"`
		}
		err = json.Unmarshal(raw, &v)
		clear(raw)
		if err != nil || !accountRE.MatchString(v.A) || !uuidRE.MatchString(v.T) {
			continue
		}
		secret, err := base64.StdEncoding.DecodeString(v.S)
		n := len(secret)
		clear(secret)
		if err == nil && n >= 32 {
			return strings.ToLower(v.T), true
		}
	}
	return "", false
}
