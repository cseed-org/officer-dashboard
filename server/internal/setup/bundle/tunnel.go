package bundle

import (
	"encoding/base64"
	"encoding/json"
	"regexp"
	"strings"
)

var uuidRE = regexp.MustCompile(`^[0-9a-fA-F]{8}-[0-9a-fA-F]{4}-[0-9a-fA-F]{4}-[0-9a-fA-F]{4}-[0-9a-fA-F]{12}$`)

// TunnelID reports whether data is a Cloudflare tunnel token and returns the tunnel ID
// in it. A token is base64 JSON {"a": account tag, "t": tunnel ID, "s": secret}: the shape
// cloudflared accepts. The secret is never kept.
func TunnelID(data []byte) (string, bool) {
	tok := strings.TrimSpace(string(data))
	if len(tok) < 40 || len(tok) > 4096 {
		return "", false
	}
	for _, enc := range []*base64.Encoding{base64.StdEncoding, base64.RawStdEncoding, base64.URLEncoding, base64.RawURLEncoding} {
		raw, err := enc.DecodeString(tok)
		if err != nil {
			continue
		}
		var v struct {
			T string `json:"t"`
		}
		err = json.Unmarshal(raw, &v)
		clear(raw)
		if err == nil && uuidRE.MatchString(v.T) {
			return strings.ToLower(v.T), true
		}
	}
	return "", false
}
