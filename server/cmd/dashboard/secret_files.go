package main

import (
	"errors"
	"io"
	"os"
	"strings"

	"officerdashboard/internal/managed"
)

// hostValuePrefix asks the resolver fileSettings returns for a managed key's host value:
// what the host files and environment set, ignoring anything saved from the dashboard.
// hostValuesKey answers "1" from that resolver, so loadSettings can tell it from a plain
// environment (tests, `setup`), where the host value is simply the value.
const (
	hostValuePrefix = "\x00host:"
	hostValuesKey   = "\x00host-values"
)

// Resolve service credentials in memory for both direct systemd and container entry points.
// A key saved from the dashboard (a file in MANAGED_SECRETS_DIR) wins over the host's
// <KEY>_FILE or environment value; removing it falls back to the host value. A managed
// file that cannot be used is reported in warnings and ignored, so a damaged file never
// stops the server an owner would use to replace it.
func fileSettings(getenv func(string) string) (func(string) string, error) {
	resolved, _, err := resolveSettings(getenv)
	return resolved, err
}

func resolveSettings(getenv func(string) string) (resolved func(string) string, warnings []string, err error) {
	host, err := hostSettings(getenv)
	if err != nil {
		return nil, nil, err
	}
	dir := managed.Dir{Path: strings.TrimSpace(getenv(managed.EnvDir))}
	saved := map[string]string{}
	for _, key := range managed.Keys() {
		value, _, ok, err := dir.Read(key)
		if err != nil {
			warnings = append(warnings, err.Error()+"; using the host value")
		}
		if ok {
			saved[key] = value
		}
	}
	return func(key string) string {
		if key == hostValuesKey {
			return "1"
		}
		if name, ok := strings.CutPrefix(key, hostValuePrefix); ok {
			if name == managed.DriveRootFolderID && strings.TrimSpace(host(name)) == "" {
				return host("GOOGLE_DRIVE_FOLDER_ID") // the older name of the same setting
			}
			return host(name)
		}
		if value, ok := saved[key]; ok {
			return value
		}
		return host(key)
	}, warnings, nil
}

// hostSettings resolves the host's own values: the environment and its <KEY>_FILE files.
func hostSettings(getenv func(string) string) (func(string) string, error) {
	// A private key pasted into the environment leaks through process listings, compose
	// files and crash dumps; the key file is mounted as a secret instead.
	if getenv("GOOGLE_SERVICE_ACCOUNT_JSON") != "" {
		return nil, errors.New("GOOGLE_SERVICE_ACCOUNT_JSON must be set as GOOGLE_SERVICE_ACCOUNT_JSON_FILE, a path to the key file")
	}
	// The token sealing key opens every stored Google token: a file only, never a variable
	// that `docker inspect` or compose output would show.
	if getenv("TOKEN_SEALING_KEY") != "" {
		return nil, errors.New("TOKEN_SEALING_KEY must be set as TOKEN_SEALING_KEY_FILE, a path to the key file")
	}
	// The Access sync token can edit who gets past Cloudflare: it is read from a file only.
	if getenv("CLOUDFLARE_ACCESS_SYNC_TOKEN") != "" {
		return nil, errors.New("CLOUDFLARE_ACCESS_SYNC_TOKEN must be set as CLOUDFLARE_ACCESS_SYNC_TOKEN_FILE, a path to the token file")
	}
	values := map[string]string{}
	for _, key := range []string{"DEV_AUTH_KEY", "DISCORD_CLIENT_SECRET", "DISCORD_WEBHOOK_URL", "DISCORD_BOT_TOKEN", "SMTP_USERNAME", "SMTP_PASSWORD", "GOOGLE_OAUTH_CLIENT_SECRET", "TOKEN_SEALING_KEY", "CLOUDFLARE_API_TOKEN", "CLOUDFLARE_ACCESS_SYNC_TOKEN", "GOOGLE_SERVICE_ACCOUNT_JSON"} {
		path := getenv(key + "_FILE")
		if path == "" {
			continue
		}
		if getenv(key) != "" {
			return nil, errors.New("conflicting secret sources")
		}
		f, err := os.Open(path)
		if err != nil {
			return nil, err
		}
		body, err := io.ReadAll(io.LimitReader(f, 262145))
		f.Close()
		value := strings.TrimSpace(string(body))
		if err != nil || len(body) > 262144 || value == "" {
			return nil, errors.New("invalid secret file")
		}
		values[key] = value
	}
	return func(key string) string {
		if value, ok := values[key]; ok {
			return value
		}
		return getenv(key)
	}, nil
}
