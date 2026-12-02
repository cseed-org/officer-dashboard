package cloudflare

import (
	"context"
	"crypto/rsa"
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"math/big"
	"net/http"
	"regexp"
	"time"
)

var teamDomain = regexp.MustCompile(`^[a-z0-9][a-z0-9-]*\.cloudflareaccess\.com$`)

func ValidAccessTeamDomain(domain string) bool { return teamDomain.MatchString(domain) }

// FetchAccessSigningKeys uses the same HTTPS endpoint and key validation for setup and request verification.
func FetchAccessSigningKeys(ctx context.Context, domain string, hc *http.Client) (map[string]*rsa.PublicKey, error) {
	if !ValidAccessTeamDomain(domain) {
		return nil, errors.New("invalid Access team domain")
	}
	client := http.Client{
		Timeout:       5 * time.Second,
		CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse },
	}
	if hc != nil {
		client.Transport = hc.Transport
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, "https://"+domain+"/cdn-cgi/access/certs", nil)
	if err != nil {
		return nil, errors.New("cannot read Access signing keys")
	}
	res, err := client.Do(req)
	if err != nil {
		return nil, errors.New("cannot read Access signing keys")
	}
	defer res.Body.Close()
	if res.StatusCode != http.StatusOK {
		return nil, fmt.Errorf("Access signing key endpoint returned HTTP %d", res.StatusCode)
	}
	raw, err := io.ReadAll(io.LimitReader(res.Body, (256<<10)+1))
	if err != nil || len(raw) > 256<<10 {
		return nil, errors.New("cannot read Access signing keys")
	}
	var doc struct {
		Keys []struct{ Kty, Kid, N, E, Alg, Use string }
	}
	if json.Unmarshal(raw, &doc) != nil || len(doc.Keys) > 32 {
		return nil, errors.New("invalid Access signing key set")
	}
	keys := map[string]*rsa.PublicKey{}
	for _, j := range doc.Keys {
		if j.Kid == "" || j.Kty != "RSA" || (j.Alg != "" && j.Alg != "RS256") || (j.Use != "" && j.Use != "sig") {
			continue
		}
		n, e1 := base64.RawURLEncoding.DecodeString(j.N)
		e, e2 := base64.RawURLEncoding.DecodeString(j.E)
		if e1 != nil || e2 != nil || len(n) < 256 || len(n) > 1024 || len(e) > 4 {
			continue
		}
		exponent := new(big.Int).SetBytes(e).Int64()
		if exponent < 3 || exponent > 1<<31-1 || exponent%2 == 0 {
			continue
		}
		modulus := new(big.Int).SetBytes(n)
		if modulus.BitLen() < 2048 || modulus.Bit(0) == 0 {
			continue
		}
		keys[j.Kid] = &rsa.PublicKey{N: modulus, E: int(exponent)}
	}
	if len(keys) == 0 {
		return nil, errors.New("Access signing key set has no usable RS256 keys")
	}
	return keys, nil
}
