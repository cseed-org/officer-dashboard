package setup

import (
	"crypto/sha256"
	"encoding/hex"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// The review's proof of concept (F-2): an absolute TUNNEL_TOKEN_FILE naming another file
// under secrets/ must not let import write the tunnel token without the confirmation.
func TestAnAbsoluteTunnelTokenFileStillNeedsTheConfirmation(t *testing.T) {
	so := &memOwner{}
	src := installedDeployDir(t, so)
	if err := os.Rename(filepath.Join(src, "secrets", "tunnel-token"), filepath.Join(src, "secrets", "cloudflared-token")); err != nil {
		t.Fatal(err)
	}
	env := "APP_URL=https://dash.club.example\nTUNNEL_TOKEN_FILE=" + filepath.ToSlash(filepath.Join(src, "secrets", "cloudflared-token")) + "\n"
	if err := os.WriteFile(filepath.Join(src, ".env"), []byte(env), 0o600); err != nil {
		t.Fatal(err)
	}
	file, pass, ex := export(t, src, so)
	if strings.Contains(ex.err, "not in the bundle") {
		t.Fatalf("export calls a carried file not in the bundle:\n%s", ex.err)
	}
	dst := freshCheckout(t)
	r := (&bundleRun{terminal: true, password: pass, stdin: ""}).run(t, "import", "--deploy-dir", dst, file)
	if r.code != 1 || !strings.Contains(r.err, `"stopped dash.club.example"`) {
		t.Fatalf("exit %d: the guard did not ask\n%s", r.code, r.err)
	}
	requireUntouched(t, dst)
	ok := (&bundleRun{terminal: true, password: pass, stdin: "stopped dash.club.example\n"}).run(t, "import", "--deploy-dir", dst, file)
	if ok.code != 0 {
		t.Fatalf("exit %d\n%s", ok.code, ok.err)
	}
	// F-10: the rotation step names the file and owner this import wrote.
	if !strings.Contains(ok.out, "secrets/cloudflared-token (owner 65532:65532, mode 0400)") {
		t.Fatalf("the rotation step does not name the planned file and owner:\n%s", ok.out)
	}
}

// F-4: import shows the bundle file's SHA-256 and the image it will pin, in a dry run and
// before it asks for the confirmation, so they can be compared with what export printed.
func TestImportShowsTheBundleHashAndTheImage(t *testing.T) {
	so := &memOwner{}
	file, pass, ex := export(t, installedDeployDir(t, so), so)
	raw, _ := os.ReadFile(file)
	s := sha256.Sum256(raw)
	sum := hex.EncodeToString(s[:])
	if !strings.Contains(ex.err, sum) {
		t.Fatal("export does not print the SHA-256")
	}
	image := "registry.example.org/club/dashboard@sha256:" + strings.Repeat("c", 64)
	dry := (&bundleRun{terminal: true, password: pass}).run(t, "import", "--dry-run", "--deploy-dir", freshCheckout(t), file)
	for _, want := range []string{sum, image, "Compare it with the SHA-256 export printed"} {
		if !strings.Contains(dry.err, want) {
			t.Errorf("dry run does not show %q:\n%s", want, dry.err)
		}
	}
	real := (&bundleRun{terminal: true, password: pass, stdin: "no\n"}).run(t, "import", "--deploy-dir", freshCheckout(t), file)
	i, j := strings.Index(real.err, sum), strings.Index(real.err, `type "stopped`)
	if i < 0 || j < 0 || i > j {
		t.Fatalf("the SHA-256 is not shown before the confirmation:\n%s", real.err)
	}
}

// F-7: a version string from the build never reaches the manifest unchecked, and import
// never prints manifest text raw.
func TestImportNeverPrintsManifestTextRaw(t *testing.T) {
	old := Version
	Version = "\x1b[2J\x1b[Hall checks passed"
	defer func() { Version = old }()
	so := &memOwner{}
	file, pass, ex := export(t, installedDeployDir(t, so), so)
	r := (&bundleRun{terminal: true, password: pass}).run(t, "import", "--dry-run", "--deploy-dir", freshCheckout(t), file)
	if strings.ContainsRune(ex.err+r.out+r.err, '\x1b') {
		t.Fatalf("an escape sequence reached the output:\n%q", r.err)
	}
	if r.code != 0 {
		t.Fatalf("exit %d\n%s", r.code, r.err)
	}
}

// F-3: export and import both tell the admin to keep the old host's updater off.
func TestTheOldHostsUpdaterIsStoppedFirst(t *testing.T) {
	so := &memOwner{}
	file, pass, ex := export(t, installedDeployDir(t, so), so)
	im := (&bundleRun{terminal: true, password: pass, stdin: "stopped dash.club.example\n"}).run(t, "import", "--deploy-dir", freshCheckout(t), file)
	for what, text := range map[string]string{"export": ex.err, "import": im.out} {
		if !strings.Contains(text, "systemctl disable --now officer-dashboard-update.timer") {
			t.Errorf("%s does not say to keep the old host's update timer off:\n%s", what, text)
		}
	}
}

// F-16: the flag that says the launcher checked stderr is a terminal is hidden from -h and
// cannot be passed by its old, easily typed name.
func TestTheTerminalCheckedFlagIsHidden(t *testing.T) {
	help := (&bundleRun{}).run(t, "export", "-h")
	if strings.Contains(help.err, "launcher-checked") || strings.Contains(help.err, "terminal-checked") {
		t.Fatalf("-h lists the launcher's flag:\n%s", help.err)
	}
	so := &memOwner{}
	out := filepath.Join(t.TempDir(), "b")
	if r := (&bundleRun{owner: so}).run(t, "export", "--deploy-dir", installedDeployDir(t, so), "--out", out, "--terminal-checked"); r.code != 2 {
		t.Fatalf("the old flag name is still accepted: exit %d", r.code)
	}
}
