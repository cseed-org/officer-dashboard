package hostfiles

import (
	"os"
	"path"
	"strings"
)

// The deployment directory's layout: where each secret lives, who owns it, and which
// env key points the container at it. Quoted lines are the source of each value.
var (
	// server/Dockerfile: `useradd --system --uid 10001 ... dashboard`; both the app and
	// the backup sidecar run as this user. fresh-install.md §5: "App and backup files
	// need owner UID 10001 and mode 0400".
	AppIDs = IDs{10001, 10001}
	// compose.cloudflare.yml, cloudflared: `user: "65532:65532"`. fresh-install.md §5:
	// "the tunnel token file needs UID 65532 and mode 0400".
	TunnelIDs = IDs{65532, 65532}
)

// Dirs are the secret directories, parents first.
var Dirs = []DirSpec{
	// fresh-install.md §5: "The root-owned `secrets` parent must permit directory
	// traversal by UID 65532." and "chmod 0711 secrets".
	{Path: "secrets", Mode: 0o711, Owner: Root},
	// fresh-install.md §5: "install -d -m 0700 -o 10001 -g 10001 secrets/app secrets/backup"
	{Path: "secrets/app", Mode: 0o700, Owner: AppIDs},
	{Path: "secrets/backup", Mode: 0o700, Owner: AppIDs},
}

// ManagedDir is the one secret directory the dashboard can write: keys an owner pastes in
// Settings > Connections are saved here (internal/managed), mounted read-write at
// ManagedMount by compose.cloudflare.yml. secrets/app stays read-only, so the dashboard
// can never replace the Discord sign-in secret or a Cloudflare token. `setup host` creates
// it; it is not in Dirs, so the other phases neither need it nor make it.
var ManagedDir = DirSpec{Path: "secrets/app-managed", Mode: 0o700, Owner: AppIDs}

// AdminDir holds secrets that no container reads (such as the services token's secret,
// which belongs in the bots and agents that call the dashboard). Only root can open it.
var AdminDir = DirSpec{Path: "secrets/admin", Mode: 0o700, Owner: Root}

// DirSpec is one directory with its mode and owner.
type DirSpec struct {
	Path  string
	Mode  os.FileMode
	Owner IDs
}

// SecretSpec is one named secret: its host file and the env key that names the file's
// path inside the container.
type SecretSpec struct {
	Name     string
	Path     string // relative to the deploy directory
	Owner    IDs
	EnvFile  string // the env file holding EnvKey
	EnvKey   string
	EnvValue string // the path the container sees (Compose bind mount target)
	Optional bool   // the install works without it
}

// Secrets lists every secret setup knows. The table in fresh-install.md §5 and the
// *_FILE lines of the env templates name the files; compose.cloudflare.yml mounts
// ./secrets/app at /run/secrets/app, ./secrets/backup at /run/secrets/backup, and
// TUNNEL_TOKEN_FILE (a host path, relative to the deploy directory) at
// /run/secrets/tunnel-token.
var Secrets = []SecretSpec{
	{Name: "tunnel-token", Path: "secrets/tunnel-token", Owner: TunnelIDs, EnvFile: ".env", EnvKey: "TUNNEL_TOKEN_FILE", EnvValue: "./secrets/tunnel-token"},
	{Name: "discord-client-secret", Path: "secrets/app/discord-client-secret", Owner: AppIDs, EnvFile: "dashboard.env", EnvKey: "DISCORD_CLIENT_SECRET_FILE", EnvValue: "/run/secrets/app/discord-client-secret"},
	{Name: "discord-webhook-url", Path: "secrets/app/discord-webhook-url", Owner: AppIDs, EnvFile: "dashboard.env", EnvKey: "DISCORD_WEBHOOK_URL_FILE", EnvValue: "/run/secrets/app/discord-webhook-url", Optional: true},
	// The key stored Google tokens are sealed with (calendar.NewKeyedSealer): 32 random bytes,
	// hex. `setup host` generates it once and never rotates it; it lives in the read-only
	// secrets/app, never in the directory the dashboard can write. A database restored
	// without it keeps its Google grants only until they are reconnected.
	{Name: "token-sealing-key", Path: "secrets/app/token-sealing-key", Owner: AppIDs, EnvFile: "dashboard.env", EnvKey: "TOKEN_SEALING_KEY_FILE", EnvValue: "/run/secrets/app/token-sealing-key"},
	{Name: "discord-bot-token", Path: "secrets/app/discord-bot-token", Owner: AppIDs, EnvFile: "dashboard.env", EnvKey: "DISCORD_BOT_TOKEN_FILE", EnvValue: "/run/secrets/app/discord-bot-token", Optional: true},
	// backup.env.example: "#DISCORD_WEBHOOK_URL_FILE=/run/secrets/backup/discord-webhook-url",
	// the backup sidecar's failure alerts; `setup discord connect` writes the same webhook
	// here as for the app.
	{Name: "backup-discord-webhook-url", Path: "secrets/backup/discord-webhook-url", Owner: AppIDs, EnvFile: "backup.env", EnvKey: "DISCORD_WEBHOOK_URL_FILE", EnvValue: "/run/secrets/backup/discord-webhook-url", Optional: true},
	{Name: "backup-bearer", Path: "secrets/backup/bearer", Owner: AppIDs, EnvFile: "backup.env", EnvKey: "BACKUP_BEARER_SECRET_FILE", EnvValue: "/run/secrets/backup/bearer"},
	{Name: "backup-access-client-id", Path: "secrets/backup/access-client-id", Owner: AppIDs, EnvFile: "backup.env", EnvKey: "BACKUP_ACCESS_CLIENT_ID_FILE", EnvValue: "/run/secrets/backup/access-client-id"},
	{Name: "backup-access-client-secret", Path: "secrets/backup/access-client-secret", Owner: AppIDs, EnvFile: "backup.env", EnvKey: "BACKUP_ACCESS_CLIENT_SECRET_FILE", EnvValue: "/run/secrets/backup/access-client-secret"},
}

// AccessSyncToken is the narrow Cloudflare API token the dashboard's sign-in sync writes
// its Access group with (docs/deploy/cloudflare.md step 11): the admin creates it,
// `setup apply --access-sync-token-file` installs it here, and the dashboard reads it
// through CLOUDFLARE_ACCESS_SYNC_TOKEN_FILE.
//
// It is deliberately not in Secrets: `setup host` writes each secret's env key as soon as
// its file exists, but the dashboard refuses to start when this key is set without
// CLOUDFLARE_ACCESS_SYNC_GROUP_ID and CLOUDFLARE_ACCOUNT_ID. Only the apply writes the
// three, together, once the group exists. `setup host` and `setup verify` still check the
// file's owner and mode when it is there.
var AccessSyncToken = SecretSpec{Name: "cloudflare-access-sync-token", Path: "secrets/app/cloudflare-access-sync-token", Owner: AppIDs,
	EnvFile: "dashboard.env", EnvKey: "CLOUDFLARE_ACCESS_SYNC_TOKEN_FILE", EnvValue: "/run/secrets/app/cloudflare-access-sync-token", Optional: true}

// LookupSecret finds a secret by name.
func LookupSecret(name string) (SecretSpec, bool) {
	for _, s := range Secrets {
		if s.Name == name {
			return s, true
		}
	}
	return SecretSpec{}, false
}

// The deployment directory's other host files, beside the secrets.
const (
	// ImagePin holds DASHBOARD_IMAGE, the approved image by digest (scripts/setup host
	// --yes writes it; scripts/update replaces it after a healthy update).
	ImagePin = "prod-image.env"
	// StateFile is setup's record of non-secret Cloudflare IDs (git-ignored).
	StateFile = "setup-state.json"
	// SecretsDir holds every secret file (Dirs, AdminDir and Secrets live below it).
	SecretsDir = "secrets"
)

// EnvFiles are the env files, in the order setup writes them. Each has an *.example
// template beside it.
var EnvFiles = []string{".env", "dashboard.env", "backup.env"}

// Mount is one of compose.cloudflare.yml's bind mounts of a secret directory: the
// service reading EnvFile sees Host (relative to the deploy directory) at Container.
type Mount struct{ EnvFile, Host, Container string }

// Mounts: compose.cloudflare.yml mounts ./secrets/app at /run/secrets/app in the
// dashboard (env_file: dashboard.env) and ./secrets/backup at /run/secrets/backup in the
// backup sidecar (env_file: backup.env).
var Mounts = []Mount{
	{EnvFile: "dashboard.env", Host: "secrets/app", Container: "/run/secrets/app"},
	{EnvFile: "backup.env", Host: "secrets/backup", Container: "/run/secrets/backup"},
}

// ManagedMount is where the dashboard sees ManagedDir. No env file names a file in it:
// the dashboard finds its files by their fixed names (managed.FileNames).
const ManagedMount = "/run/secrets/app-managed"

// HostPath is the host file, relative to the deploy directory, that a *_FILE value in
// envFile names: .env's values (TUNNEL_TOKEN_FILE) are host paths relative to the deploy
// directory, and the other env files' values are container paths under Mounts. ok is
// false for a path outside the deploy directory's secrets/.
func HostPath(envFile, value string) (rel string, ok bool) {
	value = strings.TrimSpace(value)
	if value == "" {
		return "", false
	}
	if envFile == ".env" {
		if path.IsAbs(value) {
			return "", false
		}
		rel = path.Clean(value)
		return rel, strings.HasPrefix(rel, SecretsDir+"/")
	}
	for _, m := range Mounts {
		if m.EnvFile != envFile || !path.IsAbs(value) {
			continue
		}
		if rest, found := strings.CutPrefix(path.Clean(value), m.Container+"/"); found {
			return path.Join(m.Host, rest), true
		}
	}
	return "", false
}
