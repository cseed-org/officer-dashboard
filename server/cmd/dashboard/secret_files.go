package main

import (
	"errors"
	"io"
	"os"
	"strings"

	"officerdashboard/internal/managed"
)

// hostValuePrefix asks the resolver resolveSettings returns for a managed key's host value:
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
func resolveSettings(getenv func(string) string) (resolved func(string) string, warnings []string, err error) {
	host, warnings, err := hostSettings(getenv)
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
			return host(name)
		}
		if value, ok := saved[key]; ok {
			return value
		}
		return host(key)
	}, warnings, nil
}

// renamedSettings refuses to start while a setting is given only under its old name, which
// would otherwise be lost silently. scripts/update has the same check, so that an update
// ends before it stops anything.
func renamedSettings(getenv func(string) string) error {
	var renamed []string
	for _, s := range [][2]string{{"BOOTSTRAP_DIRECTOR_DISCORD_ID", "BOOTSTRAP_OWNER_DISCORD_ID"}, {"GOOGLE_DRIVE_FOLDER_ID", managed.DriveRootFolderID}} {
		if strings.TrimSpace(getenv(s[0])) != "" && strings.TrimSpace(getenv(s[1])) == "" {
			renamed = append(renamed, s[0]+" is now named "+s[1]+".")
		}
	}
	if renamed == nil {
		return nil
	}
	return errors.New(strings.Join(renamed, " ") + " Rename it in the settings file (dashboard.env, or /etc/officer-dashboard/env under systemd) and keep the value.")
}

// hostSettings resolves the host's own values: the environment and its <KEY>_FILE files.
// A Luma file that cannot be used is only a warning: earlier versions ignored these two, so
// refusing it would stop an update half way.
func hostSettings(getenv func(string) string) (resolved func(string) string, warnings []string, err error) {
	// A private key pasted into the environment leaks through process listings, compose
	// files and crash dumps; the key file is mounted as a secret instead.
	if getenv("GOOGLE_SERVICE_ACCOUNT_JSON") != "" {
		return nil, nil, errors.New("GOOGLE_SERVICE_ACCOUNT_JSON must be set as GOOGLE_SERVICE_ACCOUNT_JSON_FILE, a path to the key file")
	}
	// The token sealing key opens every stored Google token: a file only, never a variable
	// that `docker inspect` or compose output would show.
	if getenv("TOKEN_SEALING_KEY") != "" {
		return nil, nil, errors.New("TOKEN_SEALING_KEY must be set as TOKEN_SEALING_KEY_FILE, a path to the key file")
	}
	// The Access sync token can edit who gets past Cloudflare: it is read from a file only.
	if getenv("CLOUDFLARE_ACCESS_SYNC_TOKEN") != "" {
		return nil, nil, errors.New("CLOUDFLARE_ACCESS_SYNC_TOKEN must be set as CLOUDFLARE_ACCESS_SYNC_TOKEN_FILE, a path to the token file")
	}
	values := map[string]string{}
	for _, key := range []string{"DEV_AUTH_KEY", "DISCORD_CLIENT_SECRET", "DISCORD_WEBHOOK_URL", "DISCORD_BOT_TOKEN", "SMTP_USERNAME", "SMTP_PASSWORD", "GOOGLE_OAUTH_CLIENT_SECRET", "TOKEN_SEALING_KEY", "CLOUDFLARE_API_TOKEN", "CLOUDFLARE_ACCESS_SYNC_TOKEN", "GOOGLE_SERVICE_ACCOUNT_JSON", "LUMA_API_KEY", "LUMA_WEBHOOK_SECRET"} {
		path := getenv(key + "_FILE")
		if path == "" {
			continue
		}
		value, err := secretFile(getenv, key, path)
		if err != nil {
			if key != managed.LumaAPIKey && key != managed.LumaWebhookSecret {
				return nil, nil, err
			}
			warnings = append(warnings, err.Error()+"; "+key+"_FILE is ignored until this is fixed")
			continue
		}
		values[key] = value
	}
	return func(key string) string {
		if value, ok := values[key]; ok {
			return value
		}
		return getenv(key)
	}, warnings, nil
}

func secretFile(getenv func(string) string, key, path string) (string, error) {
	if getenv(key) != "" {
		return "", errors.New("conflicting secret sources: set " + key + " or " + key + "_FILE, not both")
	}
	unusable := errors.New("invalid secret file: " + key + "_FILE is missing, unreadable, empty or too large")
	f, err := os.Open(path)
	if err != nil {
		return "", unusable
	}
	defer f.Close()
	body, err := io.ReadAll(io.LimitReader(f, 262145))
	value := strings.TrimSpace(string(body))
	if err != nil || len(body) > 262144 || value == "" {
		return "", unusable
	}
	return value, nil
}
