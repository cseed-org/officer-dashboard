package bundle

// Third review of PR #131 (G-2, N-1, N-2, N-3): each test reproduces one finding.

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	"officerdashboard/internal/setup/hostfiles"
)

// G-2 (C2b): export runs import's own reader on the finished archive, so a manifest the
// reader refuses for a reason other than a size limit stops the export. A non-ASCII
// APP_URL host is accepted by hostname() but refused by the reader's host name rule.
func TestExportRefusesWhatTheReaderRefuses(t *testing.T) {
	files := installFiles()
	files[".env"] = fakeFile{"APP_URL=https://bücher.example\nTUNNEL_TOKEN_FILE=./secrets/tunnel-token\n", 0o600, root}
	dir, o := checkout(t), &memOwner{}
	populate(t, dir, o, files)
	_, err := Collect(dir, o, Options{})
	if err == nil || !strings.Contains(err.Error(), "import would refuse") {
		t.Fatalf("got %v", err)
	}
}

// G-2 (C9d): the layout's secrets/tunnel-token needs the confirmation even when its content
// does not decode as a token and .env names another file.
func TestTheLayoutTunnelTokenIsGuardedWhateverItHolds(t *testing.T) {
	files := installFiles()
	files[".env"] = fakeFile{"APP_URL=https://dash.club.example\nTUNNEL_TOKEN_FILE=./secrets/cloudflared-token\n", 0o600, root}
	files["secrets/cloudflared-token"] = fakeFile{secretValue("current"), 0o400, tunnel}
	// secrets/tunnel-token keeps installFiles' value, which does not decode.
	if _, ok := TunnelID([]byte(files["secrets/tunnel-token"].data)); ok {
		t.Fatal("the fixture decodes; the test would not isolate the layout path")
	}
	p := planOf(t, files)
	guarded := map[string]bool{}
	for _, tok := range p.TunnelTokens {
		guarded[tok.Path] = true
	}
	if !guarded["secrets/tunnel-token"] || !guarded["secrets/cloudflared-token"] {
		t.Fatalf("guarded: %v", guarded)
	}
}

// N-1: settings that differ only in how they are written are called that.
func TestSettingsWrittenDifferentlyAreCalledThat(t *testing.T) {
	b, err := open(exported(t))
	if err != nil {
		t.Fatal(err)
	}
	dst := checkout(t)
	os.WriteFile(filepath.Join(dst, ".env"), []byte("APP_URL=https://dash.club.example # the dashboard\nTUNNEL_TOKEN_FILE=./secrets/other\n"), 0o600)
	p, err := PlanImport(dst, b, &memOwner{})
	if err != nil {
		t.Fatal(err)
	}
	for _, a := range p.Actions {
		if a.Path == ".env" {
			if a.Kind != hostfiles.Conflict || !strings.Contains(a.Detail, "written differently here: APP_URL") ||
				!strings.Contains(a.Detail, "differ here: TUNNEL_TOKEN_FILE") || strings.Contains(a.Detail, "differ here: APP_URL") {
				t.Fatalf(".env: %+v", a)
			}
			return
		}
	}
	t.Fatal("no action for .env")
}

// N-2: a deploy directory reached through a symlink plans and applies.
func TestImportThroughASymlinkedDeployDirectory(t *testing.T) {
	b, err := open(exported(t))
	if err != nil {
		t.Fatal(err)
	}
	real := checkout(t)
	link := filepath.Join(t.TempDir(), "deploy-link")
	if err := os.Symlink(real, link); err != nil {
		t.Fatal(err)
	}
	p, err := PlanImport(link, b, &memOwner{})
	if err != nil {
		t.Fatal(err)
	}
	if err := p.Apply(); err != nil {
		t.Fatalf("Apply through a symlinked deploy directory: %v", err)
	}
	if _, err := os.Stat(filepath.Join(real, "secrets", "tunnel-token")); err != nil {
		t.Fatal(err)
	}
}

// N-3: a hard link to the excluded setup token is the same file, and is left out too.
func TestAHardLinkToTheSetupTokenIsLeftOut(t *testing.T) {
	files := installFiles()
	files[".env"] = fakeFile{files[".env"].data + "CLOUDFLARE_SETUP_TOKEN_FILE=./secrets/admin/cf-provision\n", 0o600, root}
	files["secrets/admin/cf-provision"] = fakeFile{secretValue("cf"), 0o400, root}
	dir, o := checkout(t), &memOwner{}
	populate(t, dir, o, files)
	if err := os.Link(filepath.Join(dir, "secrets", "admin", "cf-provision"), filepath.Join(dir, "secrets", "app", "another-name")); err != nil {
		t.Skip("no hard links here:", err)
	}
	b, err := Collect(dir, o, Options{})
	if err != nil {
		t.Fatal(err)
	}
	defer b.Wipe()
	if b.Content("secrets/app/another-name") != nil || b.Content("secrets/admin/cf-provision") != nil {
		t.Fatal("the setup token was bundled under a second name")
	}
	left := map[string]bool{}
	for _, x := range b.Manifest.Excluded {
		left[x.Path] = true
	}
	if !left["secrets/app/another-name"] {
		t.Fatalf("the hard link is not listed as left out: %+v", b.Manifest.Excluded)
	}
}

// Review H-1 of #131 (fourth pass): a hard link to a setup token left out by its
// cloudflare-setup-token… name is left out too, also when the link's name sorts first.
func TestAHardLinkToANameMatchedTokenIsLeftOut(t *testing.T) {
	files := installFiles()
	files["secrets/admin/cloudflare-setup-token"] = fakeFile{secretValue("cf"), 0o400, root}
	dir, o := checkout(t), &memOwner{}
	populate(t, dir, o, files)
	if err := os.Link(filepath.Join(dir, "secrets", "admin", "cloudflare-setup-token"), filepath.Join(dir, "secrets", "admin", "aaa-copy")); err != nil {
		t.Skip("no hard links here:", err)
	}
	b, err := Collect(dir, o, Options{})
	if err != nil {
		t.Fatal(err)
	}
	defer b.Wipe()
	if b.Content("secrets/admin/aaa-copy") != nil || b.Content("secrets/admin/cloudflare-setup-token") != nil {
		t.Fatal("the setup token was bundled under a second name")
	}
	left := map[string]string{}
	for _, x := range b.Manifest.Excluded {
		left[x.Path] = x.Reason
	}
	if left["secrets/admin/aaa-copy"] == "" || left["secrets/admin/cloudflare-setup-token"] == "" {
		t.Fatalf("not both listed as left out: %+v", b.Manifest.Excluded)
	}
}
