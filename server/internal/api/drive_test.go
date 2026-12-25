package api

import (
	"context"
	"crypto/rsa"
	"crypto/sha256"
	"crypto/x509"
	"encoding/base64"
	"encoding/json"
	"encoding/pem"
	"io"
	"net/http"
	"net/http/httptest"
	"net/url"
	"os"
	"strings"
	"sync"
	"testing"
	"time"

	"officerdashboard/internal/calendar"
	"officerdashboard/internal/files"
	"officerdashboard/internal/files/drivefake"
	"officerdashboard/internal/notify"
	"officerdashboard/internal/store"
)

// doerTransport sends an http.Client's requests to the Drive fake (token, revoke, API).
type doerTransport struct{ d files.Doer }

func (t doerTransport) RoundTrip(r *http.Request) (*http.Response, error) { return t.d.Do(r) }

type alertLog struct {
	mu   sync.Mutex
	msgs []string
}

func (a *alertLog) all() []string {
	a.mu.Lock()
	defer a.mu.Unlock()
	return append([]string(nil), a.msgs...)
}

const driveRootID = "cseedDriveRoot01"

// driveEnv is a server with the OAuth client configured, no fallback store, and Google
// (token endpoint and Drive API) answered by an in-memory shared drive.
func driveEnv(t *testing.T) (*testEnv, *drivefake.Fake, *alertLog) {
	t.Helper()
	fake := drivefake.New()
	fake.RootID, fake.DriveID = driveRootID, "shared-1"
	alerts := &alertLog{}
	hook := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		// Count only deliveries. A stray HEAD / from a local process probing loopback ports has
		// no content; reading it under the lock used to panic and leave the lock held.
		if r.Method != "POST" || r.URL.Query().Get("wait") != "true" {
			w.WriteHeader(400)
			return
		}
		var m map[string]any
		raw, _ := io.ReadAll(r.Body)
		_ = json.Unmarshal(raw, &m)
		content, _ := m["content"].(string)
		alerts.mu.Lock()
		alerts.msgs = append(alerts.msgs, content)
		alerts.mu.Unlock()
		w.WriteHeader(204)
	}))
	t.Cleanup(hook.Close)
	g := calendar.NewGoogle("synthetic-client", "synthetic-client-secret")
	g.HTTP = &http.Client{Transport: doerTransport{fake}}
	e := newEnv(t, func(c *Config) {
		c.Google, c.DriveHTTP, c.Files = g, fake, files.Unavailable{}
		c.Alerts = notify.NewAlerter(hook.URL, nil)
	})
	return e, fake, alerts
}

// connectDrive runs the owner's connect flow and chooses the root folder.
func connectDrive(t *testing.T, e *testEnv) actor {
	t.Helper()
	owner := e.as("user-leadership")
	r := e.get("/api/settings/drive/connect", owner)
	if r.Status != 302 {
		t.Fatalf("connect: %d %s", r.Status, r.Raw)
	}
	u, _ := url.Parse(r.Header.Get("Location"))
	owner.cookies = (&http.Response{Header: r.Header}).Cookies()
	r = e.get("/auth/drive-google/callback?state="+url.QueryEscape(u.Query().Get("state"))+"&code=synthetic-code", owner)
	if r.Status != 302 || !strings.HasSuffix(r.Header.Get("Location"), "drive=connected") {
		t.Fatalf("callback: %d %v", r.Status, r.Header)
	}
	owner.cookies = nil
	e.mustOK(e.do("PUT", "/api/settings/drive/root", map[string]any{"folderId": "https://drive.google.com/drive/folders/" + driveRootID + "?usp=sharing"}, owner))
	return owner
}

func TestDriveConnectIsOwnerOnlyAndChecksStatePKCEAndScope(t *testing.T) {
	t.Parallel()
	e, fake, _ := driveEnv(t)
	for _, who := range []string{"user-priya", "user-director"} { // neither has Manage connections
		a := e.as(who)
		expectStatus(t, who+" connect", e.get("/api/settings/drive/connect", a), 403)
		expectStatus(t, who+" status", e.get("/api/settings/drive/status", a), 403)
		expectStatus(t, who+" root", e.do("PUT", "/api/settings/drive/root", map[string]any{"folderId": driveRootID}, a), 403)
		expectStatus(t, who+" disconnect", e.do("DELETE", "/api/settings/drive", nil, a), 403)
	}
	owner := e.as("user-leadership")
	r := e.get("/api/settings/drive/connect", owner)
	if r.Status != 302 {
		t.Fatalf("owner connect: %d %s", r.Status, r.Raw)
	}
	u, _ := url.Parse(r.Header.Get("Location"))
	q := u.Query()
	if q.Get("scope") != "openid email https://www.googleapis.com/auth/drive" || q.Get("redirect_uri") != "http://localhost:8090/auth/drive-google/callback" ||
		q.Get("code_challenge_method") != "S256" || q.Has("include_granted_scopes") || q.Get("access_type") != "offline" {
		t.Fatalf("consent URL %s", u)
	}
	cookies := (&http.Response{Header: r.Header}).Cookies()

	// A forged state is refused and nothing is stored.
	owner.cookies = cookies
	r = e.get("/auth/drive-google/callback?state=forged&code=synthetic-code", owner)
	if !strings.HasSuffix(r.Header.Get("Location"), "drive=failed") || e.scalar(`SELECT count(*) FROM drive_google_account WHERE sealed_refresh<>''`) != int64(0) {
		t.Fatalf("forged state: %v", r.Header)
	}
	// Another owner's browser cannot finish this owner's flow.
	other := e.as("user-director")
	if err := e.db.Write(context.Background(), func(q *store.Queries) error {
		return q.Exec(context.Background(), `UPDATE users SET role='leadership', is_owner=1 WHERE id='user-director'`)
	}); err != nil {
		t.Fatal(err)
	}
	other.cookies = cookies
	r = e.get("/auth/drive-google/callback?state="+url.QueryEscape(q.Get("state"))+"&code=synthetic-code", other)
	if !strings.HasSuffix(r.Header.Get("Location"), "drive=failed") {
		t.Fatalf("other owner finished the flow: %v", r.Header)
	}

	// The real flow: the code exchange carries the PKCE verifier matching the challenge.
	r = e.get("/api/settings/drive/connect", owner)
	u, _ = url.Parse(r.Header.Get("Location"))
	owner.cookies = (&http.Response{Header: r.Header}).Cookies()
	r = e.get("/auth/drive-google/callback?state="+url.QueryEscape(u.Query().Get("state"))+"&code=synthetic-code", owner)
	if !strings.HasSuffix(r.Header.Get("Location"), "drive=connected") {
		t.Fatalf("callback: %v", r.Header)
	}
	var verifier string
	for _, c := range fake.Calls() {
		form, _ := url.ParseQuery(string(c.Body))
		if c.URL.Host == "oauth2.googleapis.com" && form.Get("grant_type") == "authorization_code" {
			verifier = form.Get("code_verifier")
		}
	}
	sum := sha256.Sum256([]byte(verifier))
	if verifier == "" || base64.RawURLEncoding.EncodeToString(sum[:]) != u.Query().Get("code_challenge") {
		t.Errorf("PKCE verifier %q does not match the challenge", verifier)
	}
	if e.scalar(`SELECT email FROM drive_google_account`) != "drive-member@example.org" {
		t.Error("account not stored")
	}
}

func TestDriveConnectWithoutTheDriveScopeIsRejected(t *testing.T) {
	t.Parallel()
	e, fake, _ := driveEnv(t)
	fake.GrantScope = "openid https://www.googleapis.com/auth/userinfo.email"
	owner := e.as("user-leadership")
	r := e.get("/api/settings/drive/connect", owner)
	u, _ := url.Parse(r.Header.Get("Location"))
	owner.cookies = (&http.Response{Header: r.Header}).Cookies()
	r = e.get("/auth/drive-google/callback?state="+url.QueryEscape(u.Query().Get("state"))+"&code=synthetic-code", owner)
	if !strings.HasSuffix(r.Header.Get("Location"), "drive=scope_required") {
		t.Fatalf("missing scope: %v", r.Header)
	}
	if e.scalar(`SELECT count(*) FROM drive_google_account WHERE sealed_refresh<>''`) != int64(0) {
		t.Error("a grant without Drive access was stored")
	}
	if len(fake.Revoked) != 1 {
		t.Errorf("the unusable grant was not revoked: %v", fake.Revoked)
	}
}

// When Google doesn't confirm that it forgot the grant, the disconnect still works here, and
// the answer and the audit log say so without the token or Google's answer.
func TestDriveSaysWhenGoogleKeepsTheGrant(t *testing.T) {
	t.Parallel()
	e, fake, _ := driveEnv(t)
	owner := connectDrive(t, e)
	fake.Fail = func(r *http.Request) *http.Response {
		if r.URL.Path == "/revoke" {
			return drivefake.Error(503, "googleSaysNo")
		}
		return nil
	}
	const failed = `SELECT count(*) FROM audit_log WHERE action='drive.google_revoke_failed'`
	gone := e.mustOK(e.do("DELETE", "/api/settings/drive", nil, owner))
	if gone.at("connected") != false || !strings.HasSuffix(gone.str("error"), "myaccount.google.com/connections.") {
		t.Errorf("after a disconnect Google did not confirm: %s", gone.Raw)
	}
	if n := e.scalar(failed); n != int64(1) {
		t.Errorf("%v audit rows for the failed revoke, want 1", n)
	}
	audits := e.scalar(`SELECT group_concat(coalesce(before_json,'')||coalesce(after_json,''),' ') FROM audit_log WHERE action LIKE 'drive.%'`).(string)
	for _, secret := range []string{"fake-refresh-token", "googleSaysNo"} {
		if strings.Contains(string(gone.Raw)+audits, secret) {
			t.Errorf("%s is in the answer or the audit log", secret)
		}
	}
	// A grant without the Drive scope is refused, and may remain at Google too.
	fake.GrantScope = "openid https://www.googleapis.com/auth/userinfo.email"
	r := e.get("/api/settings/drive/connect", owner)
	u, _ := url.Parse(r.Header.Get("Location"))
	owner.cookies = (&http.Response{Header: r.Header}).Cookies()
	r = e.get("/auth/drive-google/callback?state="+url.QueryEscape(u.Query().Get("state"))+"&code=synthetic-code", owner)
	if !strings.HasSuffix(r.Header.Get("Location"), "drive=scope_required_kept") || e.scalar(failed) != int64(2) {
		t.Errorf("a refused grant Google kept: %v", r.Header)
	}
}

func TestDriveStatusRootAndDisconnectNeverExposeTokens(t *testing.T) {
	t.Parallel()
	e, fake, _ := driveEnv(t)
	owner := e.as("user-leadership")
	st := e.mustOK(e.get("/api/settings/drive/status", owner))
	if st.at("connected") != false || st.at("configured") != true || st.str("storage") != "" {
		t.Fatalf("before connect %s", st.Raw)
	}
	expectStatus(t, "root before connect", e.do("PUT", "/api/settings/drive/root", map[string]any{"folderId": driveRootID}, owner), 409)
	owner = connectDrive(t, e)
	fake.Add(drivefake.File{Name: "existing.pdf", Body: make([]byte, 1000)})
	st = e.mustOK(e.get("/api/settings/drive/status?refresh=1", owner))
	if st.at("connected") != true || st.str("email") != "drive-member@example.org" || st.str("rootFolderId") != driveRootID || st.at("rootReachable") != true ||
		st.at("sharedDrive") != true || st.at("canWrite") != true || st.str("storage") != "drive" || st.num("usage", "usedBytes") != 1000 || st.num("usage", "quotaBytes") != 100e9 {
		t.Fatalf("status %s", st.Raw)
	}
	expectStatus(t, "bad folder", e.do("PUT", "/api/settings/drive/root", map[string]any{"folderId": "../etc"}, owner), 400)
	expectStatus(t, "unknown folder", e.do("PUT", "/api/settings/drive/root", map[string]any{"folderId": "unknownFolder123"}, owner), 400)
	fake.ReadOnly = true
	expectStatus(t, "viewer-only folder", e.do("PUT", "/api/settings/drive/root", map[string]any{"folderId": driveRootID}, owner), 400)
	fake.ReadOnly = false

	sealedRefresh := e.scalar(`SELECT sealed_refresh FROM drive_google_account`).(string)
	sealedAccess := e.scalar(`SELECT sealed_access FROM drive_google_account`).(string)
	gone := e.mustOK(e.do("DELETE", "/api/settings/drive", nil, owner))
	if gone.at("connected") != false || gone.str("rootFolderId") != driveRootID {
		t.Fatalf("after disconnect %s", gone.Raw)
	}
	if len(fake.Revoked) != 1 || fake.Revoked[0] != "fake-refresh-token" {
		t.Errorf("refresh token not revoked at Google: %v", fake.Revoked)
	}
	audits := e.scalar(`SELECT group_concat(action||' '||coalesce(before_json,'')||coalesce(after_json,''),' | ') FROM audit_log WHERE action LIKE 'drive.%'`).(string)
	for _, want := range []string{"drive.google_connected", "drive.root_set", "drive.google_disconnected"} {
		if !strings.Contains(audits, want) {
			t.Errorf("audit lacks %s: %s", want, audits)
		}
	}
	for _, secret := range []string{"fake-refresh-token", "fake-access-token", sealedRefresh, sealedAccess} {
		if strings.Contains(string(st.Raw)+string(gone.Raw)+audits, secret) {
			t.Errorf("a token appears in a response or audit row")
		}
	}
}

// putReceipt makes a submitted request as Priya and attaches a PDF receipt.
func putReceipt(t *testing.T, e *testEnv) (requestID string, att reply) {
	t.Helper()
	requestID = e.mustOK(e.post("/api/requests", with(purchase, "submit", true), e.officer())).str("request", "id")
	att = e.do("POST", "/api/requests/"+requestID+"/attachments", formBody{
		fields: map[string]string{"kind": "receipt"}, files: []formFile{{"file", "r.pdf", "application/pdf", "%PDF-1.4\nsynthetic receipt"}},
	}, e.officer())
	return requestID, att
}

func TestDriveReceiptsAreStreamedOnlyAfterTheReceiptCheck(t *testing.T) {
	t.Parallel()
	e, fake, _ := driveEnv(t)
	connectDrive(t, e)
	id, att := putReceipt(t, e)
	e.mustOK(att)
	link := att.str("attachment", "url")
	if !strings.HasPrefix(link, "/api/attachments/") {
		t.Fatalf("attachment url %q", link)
	}
	fin := fake.Path("Finance")
	if fin == nil {
		t.Fatal("no Finance folder")
	}
	years := fake.Children(fin.ID)
	if len(years) != 1 || years[0].Name != "FY2027" || fake.Path("Finance", "FY2027", id, "r.pdf") == nil {
		t.Fatalf("receipt not at Finance/FY2027/%s: %+v", id, years)
	}
	if n := e.scalar(`SELECT count(*) FROM attachments WHERE web_view_link IS NOT NULL`); n != int64(0) {
		t.Errorf("%v new rows carry a Drive link", n)
	}
	downloads := func() int {
		return fake.Count("GET", "/drive/v3/files/") - fake.Count("GET", "/drive/v3/files/"+driveRootID)
	}
	before := downloads()
	expectStatus(t, "anonymous", e.get(link, anon), 401)
	expectStatus(t, "another officer", e.get(link, e.as("user-marcus")), 403)
	if downloads() != before {
		t.Error("Drive was called for a refused download")
	}
	for _, who := range []string{"user-priya", "user-director"} {
		r := e.get(link, e.as(who))
		if r.Status != 200 || string(r.Raw) != "%PDF-1.4\nsynthetic receipt" || r.Header.Get("Cache-Control") != "private, no-store" ||
			r.Header.Get("X-Content-Type-Options") != "nosniff" || !strings.HasPrefix(r.Header.Get("Content-Disposition"), "attachment;") || r.Header.Get("Location") != "" {
			t.Errorf("%s download: %d %v %q", who, r.Status, r.Header, r.Raw)
		}
	}
	for _, who := range []string{"user-priya", "user-director", "user-marcus"} {
		if d := e.mustOK(e.get("/api/requests/"+id, e.as(who))); strings.Contains(string(d.Raw), "drive.google.com") {
			t.Errorf("%s: request JSON carries a Drive link: %s", who, d.Raw)
		}
	}
}

func TestEventDesignUploadsGoUnderTheEventFolder(t *testing.T) {
	t.Parallel()
	e, fake, _ := driveEnv(t)
	connectDrive(t, e)
	priya := e.officer()
	png := formFile{"file", "ref.png", "image/png", "\x89PNG\r\n\x1a\nsynthetic"}
	linked := e.mustOK(e.post("/api/design-requests", designBody(), priya)).str("request", "id")
	up := e.mustOK(e.post("/api/design-requests/"+linked+"/files", formBody{fields: map[string]string{"kind": "reference"}, files: []formFile{png}}, priya))
	ev, _ := e.db.Read().EventByID(context.Background(), "event-hack-night")
	want := files.EventFolderName(eventStartMs(ev), e.srv.clubZone(context.Background()), ev.Name, ev.ID)
	if fake.Path("Events", want, "Design", linked, "ref.png") == nil {
		t.Errorf("event design file not under Events/%s/Design/%s", want, linked)
	}
	plain := e.mustOK(e.post("/api/design-requests", with(designBody(), "eventId", nil), priya)).str("request", "id")
	e.mustOK(e.post("/api/design-requests/"+plain+"/files", formBody{fields: map[string]string{"kind": "reference"}, files: []formFile{png}}, priya))
	if fake.Path("Design requests", plain, "ref.png") == nil {
		t.Error("an unlinked design file is not under Design requests/")
	}
	url := up.str("request", "files", 0, "url")
	r := e.get(url, priya)
	if !strings.HasPrefix(url, "/api/design-files/") || r.Status != 200 || string(r.Raw) != png.content {
		t.Errorf("design download %q: %d", url, r.Status)
	}
	d := e.mustOK(e.get("/api/design-requests/"+linked, priya))
	if strings.Contains(string(d.Raw), "drive.google.com") {
		t.Errorf("design JSON carries a Drive link: %s", d.Raw)
	}
}

func TestAFullDriveRefusesTheUploadWith507AndAlertsOnce(t *testing.T) {
	t.Parallel()
	e, fake, alerts := driveEnv(t)
	connectDrive(t, e)
	fake.Fail = drivefake.Times(99, func(r *http.Request) bool { return strings.HasPrefix(r.URL.Path, "/upload/") },
		func() *http.Response { return drivefake.Error(403, "storageQuotaExceeded") })
	for i := 0; i < 2; i++ {
		_, att := putReceipt(t, e)
		if att.Status != 507 || att.str("error", "code") != "storage_quota" {
			t.Fatalf("full drive: %d %s", att.Status, att.Raw)
		}
	}
	if n := e.scalar(`SELECT count(*) FROM attachments`); n != int64(0) {
		t.Errorf("%v attachment rows after refused uploads", n)
	}
	if got := alerts.all(); len(got) != 1 || !strings.Contains(got[0], "out of storage") {
		t.Errorf("alerts %q; want one", got)
	}
}

func TestARevokedGrantDisconnectsAlertsAndAnswers503(t *testing.T) {
	t.Parallel()
	e, fake, alerts := driveEnv(t)
	owner := connectDrive(t, e)
	// The access token has expired and Google refuses the refresh token.
	e.db.Write(context.Background(), func(q *store.Queries) error {
		return q.Exec(context.Background(), `UPDATE drive_google_account SET expires_at=0`)
	})
	fake.RefreshError = "invalid_grant"
	for i := 0; i < 2; i++ {
		_, att := putReceipt(t, e)
		if att.Status != 503 || att.str("error", "code") != "not_configured" || !strings.Contains(att.str("error", "message"), "reconnect") {
			t.Fatalf("revoked: %d %s", att.Status, att.Raw)
		}
	}
	st := e.mustOK(e.get("/api/settings/drive/status", owner))
	if st.at("connected") != false || st.at("needsReconnect") != true || st.str("email") != "drive-member@example.org" {
		t.Errorf("status after revocation %s", st.Raw)
	}
	if got := alerts.all(); len(got) != 1 || !strings.Contains(got[0], "revoked") {
		t.Errorf("alerts %q; want one", got)
	}
	// Reconnecting restores uploads.
	fake.RefreshError = ""
	connectDrive(t, e)
	_, att := putReceipt(t, e)
	e.mustOK(att)
}

func TestWithoutAConnectionUploadsAnswer503AndDownloadsOfAnotherBackendAreRefused(t *testing.T) {
	t.Parallel()
	e, _, _ := driveEnv(t)
	_, att := putReceipt(t, e)
	if att.Status != 503 || att.str("error", "code") != "not_configured" {
		t.Fatalf("not connected: %d %s", att.Status, att.Raw)
	}
	// A receipt recorded in local storage is not handed to Drive's API.
	connectDrive(t, e)
	id, ok := putReceipt(t, e)
	e.mustOK(ok)
	e.db.Write(context.Background(), func(q *store.Queries) error {
		return q.Exec(context.Background(), `UPDATE attachments SET storage='local' WHERE request_id=?`, id)
	})
	expectStatus(t, "other backend", e.get(ok.str("attachment", "url"), e.officer()), 503)
}

func TestADownloadWithoutItsStorageNamesTheFix(t *testing.T) {
	t.Parallel()
	for _, u := range uploads {
		t.Run(u.create, func(t *testing.T) {
			e, _, _ := driveEnv(t)
			owner := connectDrive(t, e)
			priya := e.officer()
			id := e.mustOK(e.post(u.create, u.body, priya)).str("request", "id")
			url := e.mustOK(e.post(u.create+"/"+id+u.files, formBody{files: []formFile{{"file", "ref.png", "image/png", "\x89PNG\r\n\x1a\nsynthetic"}}}, priya)).str(u.url...)
			exec := func(sql string) {
				if err := e.db.Write(context.Background(), func(q *store.Queries) error { return q.Exec(context.Background(), sql) }); err != nil {
					t.Fatal(err)
				}
			}
			refused := func(message string) {
				t.Helper()
				if r := e.get(url, priya); r.Status != 503 || r.str("error", "code") != "not_configured" || r.str("error", "message") != message {
					t.Errorf("%d %s; want 503 not_configured %q", r.Status, r.Raw, message)
				}
			}
			exec(`UPDATE drive_google_account SET revoked_at=1`)
			revoked := "Google Drive access was revoked. Someone with Manage connections must reconnect it in Settings."
			refused(revoked)
			e.srv.cfg.Files.(*storeSwitch).setFallback(files.Local{Root: t.TempDir()})
			refused(revoked)
			e.srv.cfg.Files.(*storeSwitch).setFallback(files.Unavailable{})
			e.mustOK(e.do("DELETE", "/api/settings/drive", nil, owner))
			refused("Google Drive is not connected. Someone with Manage connections must connect it in Settings.")
			exec(`UPDATE attachments SET storage='local'`)
			exec(`UPDATE design_request_files SET storage='local'`)
			refused("The place this file was stored in is no longer set up. Ask an owner to set it up again.")
		})
	}
}

func TestTheDailyQuotaCheckAlertsAtSeventyPercent(t *testing.T) {
	t.Parallel()
	e, fake, alerts := driveEnv(t)
	e.srv.cfg.DriveQuotaBytes = 10_000
	connectDrive(t, e)
	fake.Add(drivefake.File{Name: "a", Body: make([]byte, 6_900)})
	if pct := e.srv.checkDriveQuota(context.Background()); pct != 69 || len(alerts.all()) != 0 {
		t.Fatalf("69%%: pct %d alerts %q", pct, alerts.all())
	}
	fake.Add(drivefake.File{Name: "b", Body: make([]byte, 200)})
	if pct := e.srv.checkDriveQuota(context.Background()); pct != 71 || len(alerts.all()) != 1 || !strings.Contains(alerts.all()[0], "71%") {
		t.Fatalf("71%%: pct %d alerts %q", pct, alerts.all())
	}
}

func TestDriveStatusServesCachedUsageUntilRefreshedOrADayOld(t *testing.T) {
	t.Parallel()
	e, fake, _ := driveEnv(t)
	owner := connectDrive(t, e) // the root PUT's status measured once
	fake.Add(drivefake.File{Name: "a.pdf", Body: make([]byte, 500)})
	scans := func() int {
		n := 0
		for _, c := range fake.Calls() {
			if c.Method == "GET" && c.URL.Path == "/drive/v3/files" && strings.HasPrefix(c.URL.Query().Get("q"), "mimeType != ") {
				n++
			}
		}
		return n
	}
	before := scans()
	st := e.mustOK(e.get("/api/settings/drive/status", owner))
	if st.num("usage", "usedBytes") != 0 || scans() != before || st.str("usage", "measuredAt") == "" {
		t.Fatalf("status rescanned the drive: %s (scans %d → %d)", st.Raw, before, scans())
	}
	st = e.mustOK(e.get("/api/settings/drive/status?refresh=1", owner))
	if st.num("usage", "usedBytes") != 500 || scans() != before+1 {
		t.Fatalf("explicit refresh: %s", st.Raw)
	}
	fake.Add(drivefake.File{Name: "b.pdf", Body: make([]byte, 100)})
	if e.srv.checkDriveQuota(context.Background()); e.mustOK(e.get("/api/settings/drive/status", owner)).num("usage", "usedBytes") != 600 {
		t.Error("the daily check did not refresh the cached usage")
	}
	fake.Add(drivefake.File{Name: "c.pdf", Body: make([]byte, 100)})
	e.clock = e.clock.Add(25 * time.Hour)
	if got := e.mustOK(e.get("/api/settings/drive/status", owner)).num("usage", "usedBytes"); got != 700 {
		t.Errorf("a day-old figure was served: %d", got)
	}
}

func TestDeletedDesignRequestsTrashTheirDriveFilesOrAuditThem(t *testing.T) {
	t.Parallel()
	e, fake, _ := driveEnv(t)
	owner := connectDrive(t, e)
	priya := e.officer()
	png := formFile{"file", "ref.png", "image/png", "\x89PNG\r\n\x1a\nsynthetic"}
	upload := func() (string, string) {
		id := e.mustOK(e.post("/api/design-requests", with(designBody(), "eventId", nil), priya)).str("request", "id")
		e.mustOK(e.post("/api/design-requests/"+id+"/files", formBody{fields: map[string]string{"kind": "reference"}, files: []formFile{png}}, priya))
		return id, fake.Path("Design requests", id, "ref.png").ID
	}
	id, key := upload()
	e.mustOK(e.do("DELETE", "/api/design-requests/"+id, nil, priya))
	if f := fake.Get(key); f == nil || !f.Trashed {
		t.Errorf("connected: file %+v not trashed", f)
	}
	// Disconnected, with no service account: the file stays in Drive, recorded as orphaned.
	id, key = upload()
	e.mustOK(e.do("DELETE", "/api/settings/drive", nil, owner))
	e.mustOK(e.do("DELETE", "/api/design-requests/"+id, nil, priya))
	if f := fake.Get(key); f == nil || f.Trashed {
		t.Errorf("disconnected: file %+v", f)
	}
	after := e.scalar(`SELECT coalesce(max(after_json),'') FROM audit_log WHERE action='design_request.files_orphaned' AND entity_id=?`, id).(string)
	if !strings.Contains(after, key) || !strings.Contains(after, "no drive storage is configured") {
		t.Errorf("orphan audit %q", after)
	}
}

func TestADisconnectedAccountsFilesAreTrashedThroughTheServiceAccountFallback(t *testing.T) {
	t.Parallel()
	e, fake, _ := driveEnv(t)
	_, acct := newServiceAccount(t)
	sa, err := files.NewDrive(acct, driveRootID, fake)
	if err != nil {
		t.Fatal(err)
	}
	e.srv.cfg.Files.(*storeSwitch).fallback = sa
	owner := connectDrive(t, e)
	priya := e.officer()
	id := e.mustOK(e.post("/api/design-requests", with(designBody(), "eventId", nil), priya)).str("request", "id")
	e.mustOK(e.post("/api/design-requests/"+id+"/files", formBody{fields: map[string]string{"kind": "reference"}, files: []formFile{{"file", "ref.png", "image/png", "\x89PNG\r\n\x1a\nsynthetic"}}}, priya))
	key := fake.Path("Design requests", id, "ref.png").ID
	e.mustOK(e.do("DELETE", "/api/settings/drive", nil, owner))
	e.mustOK(e.do("DELETE", "/api/design-requests/"+id, nil, priya))
	if f := fake.Get(key); f == nil || !f.Trashed {
		t.Errorf("file %+v not trashed through the service account", f)
	}
	if n := e.scalar(`SELECT count(*) FROM audit_log WHERE action='design_request.files_orphaned'`); n != int64(0) {
		t.Errorf("%v orphan audits", n)
	}
}

func TestAServiceAccountsFilesAreTrashedAfterAnotherAccountIsConnected(t *testing.T) {
	t.Parallel()
	e, _, _ := driveEnv(t)
	_, acct := newServiceAccount(t)
	old := drivefake.New()
	sa, err := files.NewDrive(acct, old.RootID, old)
	if err != nil {
		t.Fatal(err)
	}
	e.srv.cfg.Files.(*storeSwitch).setFallback(sa)
	priya := e.officer()
	upload := func() (string, string) {
		id := e.mustOK(e.post("/api/design-requests", with(designBody(), "eventId", nil), priya)).str("request", "id")
		e.mustOK(e.post("/api/design-requests/"+id+"/files", formBody{files: []formFile{{"file", "ref.png", "image/png", "\x89PNG\r\n\x1a\nsynthetic"}}}, priya))
		return id, old.Path("Design requests", id, "ref.png").ID
	}
	id, key := upload()
	failing, failingKey := upload()
	connectDrive(t, e) // another Drive, without the files
	e.mustOK(e.do("DELETE", "/api/design-requests/"+id, nil, priya))
	if f := old.Get(key); f == nil || !f.Trashed {
		t.Errorf("file %+v not trashed through the service account", f)
	}
	if n := e.scalar(`SELECT count(*) FROM audit_log WHERE action='design_request.files_orphaned'`); n != int64(0) {
		t.Errorf("%v orphan audits", n)
	}
	old.Fail = func(r *http.Request) *http.Response {
		if r.Method != "PATCH" {
			return nil
		}
		return drivefake.Error(403, "insufficientFilePermissions")
	}
	e.mustOK(e.do("DELETE", "/api/design-requests/"+failing, nil, priya))
	after := e.scalar(`SELECT coalesce(max(after_json),'') FROM audit_log WHERE action='design_request.files_orphaned' AND entity_id=?`, failing).(string)
	if !strings.Contains(after, failingKey) || !strings.Contains(after, "delete failed") {
		t.Errorf("orphan audit %q", after)
	}
}

// newServiceAccount makes a throwaway service-account key JSON.
func newServiceAccount(t *testing.T) (*rsa.PrivateKey, string) {
	t.Helper()
	key := testRSAKeys()[0]
	der, _ := x509.MarshalPKCS8PrivateKey(key)
	acct, _ := json.Marshal(map[string]string{"client_email": "synthetic@example.iam.gserviceaccount.com",
		"private_key": string(pem.EncodeToMemory(&pem.Block{Type: "PRIVATE KEY", Bytes: der}))})
	return key, string(acct)
}

func TestFilesOfAnEarlierStorageDownloadWhileItIsSetUp(t *testing.T) {
	t.Parallel()
	for _, u := range uploads {
		t.Run(u.create, func(t *testing.T) {
			e, fake, _ := driveEnv(t)
			w := e.srv.cfg.Files.(*storeSwitch)
			w.setFallback(files.Local{Root: t.TempDir()})
			priya := e.officer()
			id := e.mustOK(e.post(u.create, u.body, priya)).str("request", "id")
			const png = "\x89PNG\r\n\x1a\nsynthetic"
			url := e.mustOK(e.post(u.create+"/"+id+u.files, formBody{files: []formFile{{"file", "ref.png", "image/png", png}}}, priya)).str(u.url...)
			connectDrive(t, e) // new files go to Drive from here on
			calls := len(fake.Calls())
			if r := e.get(url, priya); r.Status != 200 || string(r.Raw) != png {
				t.Errorf("local file after connecting Drive: %d %s", r.Status, r.Raw)
			}
			w.setFallback(files.Unavailable{})
			expectStatus(t, "local storage no longer set up", e.get(url, priya), 503)
			if n := len(fake.Calls()) - calls; n != 0 {
				t.Errorf("Drive was asked %d times for a local file", n)
			}
		})
	}
}

func TestFilesOfTheServiceAccountDownloadAfterAnAccountIsConnected(t *testing.T) {
	t.Parallel()
	_, acct := newServiceAccount(t)
	serviceAccount := func(fake *drivefake.Fake) files.Store {
		d, err := files.NewDrive(acct, fake.RootID, fake)
		if err != nil {
			t.Fatal(err)
		}
		return d
	}
	for _, u := range uploads {
		t.Run(u.create, func(t *testing.T) {
			e, fake, _ := driveEnv(t)
			w := e.srv.cfg.Files.(*storeSwitch)
			w.setFallback(serviceAccount(drivefake.New()))
			priya := e.officer()
			id := e.mustOK(e.post(u.create, u.body, priya)).str("request", "id")
			const png = "\x89PNG\r\n\x1a\nsynthetic"
			url := e.mustOK(e.post(u.create+"/"+id+u.files, formBody{files: []formFile{{"file", "ref.png", "image/png", png}}}, priya)).str(u.url...)
			connectDrive(t, e) // another Drive, without the file
			if r := e.get(url, priya); r.Status != 200 || string(r.Raw) != png {
				t.Errorf("after connecting an account: %d %s", r.Status, r.Raw)
			}
			fake.Fail = func(r *http.Request) *http.Response {
				if r.URL.Query().Get("alt") != "media" {
					return nil
				}
				return drivefake.Error(403, "insufficientFilePermissions")
			}
			expectStatus(t, "an error is not a missing file", e.get(url, priya), 500)
			fake.Fail = nil
			w.setFallback(serviceAccount(drivefake.New()))
			expectStatus(t, "in neither Drive", e.get(url, priya), 404)
		})
	}
}

func TestARefusedUploadIsRemovedFromTheStorageThatTookIt(t *testing.T) {
	t.Parallel()
	_, acct := newServiceAccount(t)
	for _, u := range uploads {
		for _, storage := range []string{"local disk", "service account"} {
			t.Run(u.create+" "+storage, func(t *testing.T) {
				fallback, stored := uploadFallback(t, acct, storage)
				refuseUpload(t, u.create, u.files, u.body, fallback, stored)
			})
		}
	}
}

// uploadFallback is local disk or a service-account Drive, and how many files it holds.
func uploadFallback(t *testing.T, acct, storage string) (files.Store, func() int) {
	root := t.TempDir()
	if storage == "local disk" {
		return files.Local{Root: root}, func() int { l, _ := os.ReadDir(root); return len(l) / 2 } // the file and its type
	}
	old := drivefake.New()
	sa, err := files.NewDrive(acct, old.RootID, old)
	if err != nil {
		t.Fatal(err)
	}
	return sa, func() int { return old.Count("POST", "/upload/") - old.Count("PATCH", "/drive/v3/files/") }
}

// refuseUpload stores an upload in the fallback, then connects an account and refuses the upload.
func refuseUpload(t *testing.T, create, path string, req map[string]any, fallback files.Store, stored func() int) {
	e, fake, _ := driveEnv(t)
	e.srv.cfg.Files.(*storeSwitch).setFallback(fallback)
	priya := e.officer()
	id := e.mustOK(e.post(create, req, priya)).str("request", "id")
	connectDrive(t, e)
	ctx := context.Background()
	revoke := func(at any) {
		if err := e.db.Write(ctx, func(q *store.Queries) error { return q.Exec(ctx, `UPDATE drive_google_account SET revoked_at=?`, at) }); err != nil {
			t.Fatal(err)
		}
	}
	revoke(1) // uploads go to the fallback
	calls := len(fake.Calls())
	up := make(chan reply)
	// The writer is held until the file is stored; then the account is back and the uploader is off.
	err := e.db.Write(ctx, func(q *store.Queries) error {
		go func() {
			up <- e.post(create+"/"+id+path, formBody{files: []formFile{{"file", "ref.png", "image/png", "\x89PNG\r\n\x1a\nsynthetic"}}}, priya)
		}()
		for i := 0; stored() < 1 && i < 500; i++ {
			time.Sleep(10 * time.Millisecond)
		}
		if stored() < 1 {
			t.Error("the upload never reached the fallback")
		}
		if err := q.Exec(ctx, `UPDATE drive_google_account SET revoked_at=NULL`); err != nil {
			return err
		}
		return q.Exec(ctx, `UPDATE users SET active=0 WHERE id='user-priya'`)
	})
	if err != nil {
		t.Fatal(err)
	}
	expectStatus(t, "upload by an inactive officer", <-up, 403)
	if n := stored(); n != 0 {
		t.Errorf("%d files left", n)
	}
	for _, c := range fake.Calls()[calls:] {
		if c.Method == "DELETE" || c.Method == "PATCH" {
			t.Errorf("the account's Drive got the key: %s %s", c.Method, c.URL.Path)
		}
	}
}
