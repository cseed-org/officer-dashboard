package api

import (
	"bytes"
	"context"
	"fmt"
	"image"
	"image/color"
	"image/jpeg"
	"image/png"
	"io"
	"net/http/httptest"
	"reflect"
	"runtime"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"officerdashboard/internal/pictures"
)

func pictureFile(t testing.TB, w, h int) string {
	t.Helper()
	img := image.NewNRGBA(image.Rect(0, 0, w, h))
	for x := range w {
		img.Set(x, h/2, color.NRGBA{R: 200, A: 255})
	}
	var b bytes.Buffer
	if err := png.Encode(&b, img); err != nil {
		t.Fatal(err)
	}
	return b.String()
}

func upload(mime, content string, fields map[string]string) formBody {
	return formBody{fields: fields, files: []formFile{{field: "file", name: "a", mime: mime, content: content}}}
}

const iconSVG = `<svg xmlns="http://www.w3.org/2000/svg" viewBox="0 0 24 24" onload="alert(1)"><script>alert(1)</script><path d="M1 1h4z" onclick="alert(1)"/></svg>`

func clubBody(kv ...any) map[string]any {
	return with(map[string]any{"clubTimezone": "UTC", "location": "Club"}, kv...)
}

func TestLinkIconsFromTheList(t *testing.T) {
	t.Parallel()
	e := newEnv(t)
	admin := e.as("user-leadership")
	first := e.mustOK(e.get("/api/club/settings", e.officer()))
	for _, k := range []string{"websiteIcon", "notionIcon", "driveIcon"} {
		if v, ok := first.at(k).(string); !ok || v != "" {
			t.Fatalf("%s starts as %v", k, first.at(k))
		}
	}
	saved := e.mustOK(e.do("PUT", "/api/club/settings", clubBody("notionIcon", "notion", "driveIcon", "google-drive"), admin))
	if saved.str("notionIcon") != "notion" || saved.str("driveIcon") != "google-drive" || saved.str("websiteIcon") != "" {
		t.Fatal(string(saved.Raw))
	}
	// A save that leaves them out keeps them; an empty one goes back to none.
	e.mustOK(e.do("PUT", "/api/club/settings", clubBody(), admin))
	e.mustOK(e.do("PUT", "/api/club/settings", clubBody("notionIcon", ""), admin))
	got := e.mustOK(e.get("/api/club/settings", e.officer()))
	if got.str("notionIcon") != "" || got.str("driveIcon") != "google-drive" {
		t.Fatal(string(got.Raw))
	}
	for _, bad := range []string{"nothing-like-it", "../../x", "Notion", "upload"} {
		expectStatus(t, bad, e.do("PUT", "/api/club/settings", clubBody("driveIcon", bad), admin), 400)
	}
	expectStatus(t, "an officer", e.do("PUT", "/api/club/settings", clubBody("driveIcon", "folder"), e.officer()), 403)
}

func TestLinkIconUpload(t *testing.T) {
	t.Parallel()
	e := newEnv(t)
	admin := e.as("user-leadership")
	const path = "/api/club/link-icons/notion"
	big := upload("image/png", pictureFile(t, 600, 300), nil)
	expectStatus(t, "anonymous", e.do("PUT", path, big, anon), 401)
	expectStatus(t, "an officer", e.do("PUT", path, big, e.officer()), 403)
	expectStatus(t, "another link", e.do("PUT", "/api/club/link-icons/other", big, admin), 404)
	expectStatus(t, "none yet", e.get(path, e.officer()), 404)

	saved := e.mustOK(e.do("PUT", path, big, admin))
	icon := saved.str("notionIcon")
	if !strings.HasPrefix(icon, "upload:") || saved.str("driveIcon") != "" {
		t.Fatal(string(saved.Raw))
	}
	r := e.mustOK(e.get(path, e.officer()))
	cfg, err := png.DecodeConfig(bytes.NewReader(r.Raw))
	if err != nil || cfg.Width != 128 || cfg.Height != 64 || r.Header.Get("Content-Type") != "image/png" {
		t.Fatal(cfg, err, r.Header)
	}
	expectStatus(t, "the picture without signing in", e.get(path, anon), 401)

	// Sent back as it was read, an uploaded icon stays.
	e.mustOK(e.do("PUT", "/api/club/settings", clubBody("notionIcon", icon), admin))
	expectStatus(t, "kept", e.get(path, e.officer()), 200)

	// A new one has a new address, and only its cleaned copy is kept.
	again := e.mustOK(e.do("PUT", path, upload("image/svg+xml", iconSVG, nil), admin))
	if again.str("notionIcon") == icon {
		t.Fatal("a new picture has the old one's address")
	}
	r = e.mustOK(e.get(path, e.officer()))
	if s := string(r.Raw); strings.Contains(s, "alert") || !strings.Contains(s, "M1 1h4z") {
		t.Fatal(s)
	}
	for k, want := range map[string]string{"Content-Type": "image/svg+xml", "X-Content-Type-Options": "nosniff", "Content-Security-Policy": "default-src 'none'; sandbox"} {
		if got := r.Header.Get(k); got != want {
			t.Errorf("%s: %q", k, got)
		}
	}
	// Refused, with nothing changed.
	for name, f := range map[string]formBody{
		"no file": {}, "a page": upload("text/html", "<script>", nil), "a page called a PNG": upload("image/png", "<script>", nil),
		"an SVG called a PNG": upload("image/png", iconSVG, nil), "a broken SVG": upload("image/svg+xml", "<svg", nil), "a GIF": upload("image/gif", "GIF89a", nil),
		"over 5 MB":     upload("image/png", pictureFile(t, 2, 2)+strings.Repeat("x", 5<<20), nil),
		"far over 5 MB": upload("image/png", strings.Repeat("x", 6<<20), nil),
	} {
		r := e.do("PUT", path, f, admin)
		expectStatus(t, name, r, 400)
		if r.str("error", "message") == "" {
			t.Errorf("%s says nothing", name)
		}
	}
	if now := e.mustOK(e.get("/api/club/settings", admin)); now.str("notionIcon") != again.str("notionIcon") {
		t.Fatal("a refused file changed the icon")
	}
	// One from the list takes its place, and the picture is gone.
	e.mustOK(e.do("PUT", "/api/club/settings", clubBody("notionIcon", "notion"), admin))
	expectStatus(t, "replaced", e.get(path, e.officer()), 404)
	if n := e.scalar(`SELECT count(*) FROM audit_log WHERE action='club_settings.link_icon_uploaded'`); n != int64(2) {
		t.Fatal("audit entries", n)
	}
}

func TestClubPictureUploadLimits(t *testing.T) {
	t.Parallel()
	e := newEnv(t)
	admin := e.as("user-leadership")
	png := pictureFile(t, 2, 2)
	for _, tc := range []struct {
		method, path string
		limit        int
	}{
		{"PUT", "/api/club/link-icons/notion", 5 << 20},
		{"POST", "/api/club/welcome-pictures", 10 << 20},
	} {
		// Padding after IEND keeps the same decodable image at each byte boundary.
		data := png + strings.Repeat("x", tc.limit+(64<<10)+1-len(png))
		send := func(size int) reply {
			return e.do(tc.method, tc.path, upload("image/png", data[:size], map[string]string{"alt": "A line"}), admin)
		}
		e.mustOK(send(tc.limit))
		for _, size := range []int{tc.limit + 1, len(data)} {
			r := send(size)
			expectStatus(t, tc.path, r, 400)
			if !strings.Contains(r.str("error", "message"), fmt.Sprintf("%d MB", tc.limit>>20)) {
				t.Errorf("%s at %d bytes: %s", tc.path, size, r.Raw)
			}
		}
	}
}

func TestWelcomePictures(t *testing.T) {
	t.Parallel()
	e := newEnv(t)
	admin := e.as("user-leadership")
	const path = "/api/club/welcome-pictures"
	if list := e.mustOK(e.get(path, e.officer())); len(list.list("pictures")) != 0 || list.at("pictures") == nil {
		t.Fatal(string(list.Raw))
	}
	add := func(alt string) reply {
		return e.do("POST", path, upload("image/png", pictureFile(t, 2400, 1200), map[string]string{"alt": alt}), admin)
	}
	file := upload("image/png", pictureFile(t, 20, 10), map[string]string{"alt": "x"})
	expectStatus(t, "anonymous", e.do("POST", path, file, anon), 401)
	expectStatus(t, "an officer adds", e.do("POST", path, file, e.officer()), 403)
	expectStatus(t, "an officer arranges", e.do("PUT", path, map[string]any{"pictures": []any{}}, e.officer()), 403)
	expectStatus(t, "no words", add("  "), 400)
	expectStatus(t, "too many words", add(strings.Repeat("é", 201)), 400)
	expectStatus(t, "an SVG", e.do("POST", path, upload("image/svg+xml", iconSVG, map[string]string{"alt": "x"}), admin), 400)

	e.mustOK(add("First"))
	e.mustOK(add(strings.Repeat("é", 200)))
	list := e.mustOK(add("  Third "))
	if len(list.list("pictures")) != 3 || list.str("pictures", 2, "alt") != "Third" || list.num("pictures", 0, "width") != 1920 || list.num("pictures", 0, "height") != 960 {
		t.Fatal(string(list.Raw))
	}
	id := func(i int) string { return list.str("pictures", i, "id") }
	r := e.mustOK(e.get(list.str("pictures", 0, "url"), e.officer()))
	if cfg, err := jpeg.DecodeConfig(bytes.NewReader(r.Raw)); err != nil || cfg.Width != 1920 || r.Header.Get("Content-Type") != "image/jpeg" {
		t.Fatal(cfg, err, r.Header)
	}
	expectStatus(t, "the picture without signing in", e.get(list.str("pictures", 0, "url"), anon), 401)

	item := func(i int, alt string) map[string]any { return map[string]any{"id": id(i), "alt": alt} }
	put := func(removed []string, items ...map[string]any) reply {
		body := map[string]any{"base": list.list("pictures"), "pictures": items}
		if removed != nil {
			body["removed"] = removed
		}
		return e.do("PUT", path, body, admin)
	}
	// A picture neither kept nor removed, one that isn't there, or one named twice: nothing is saved.
	expectStatus(t, "one left out", put(nil, item(0, "a"), item(1, "b")), 409)
	expectStatus(t, "one unknown", put([]string{"nope"}, item(0, "a"), item(1, "b"), item(2, "c")), 409)
	expectStatus(t, "one twice", put(nil, item(0, "a"), item(0, "a"), item(1, "b"), item(2, "c")), 409)
	expectStatus(t, "no words", put(nil, item(0, ""), item(1, "b"), item(2, "c")), 400)

	after := e.mustOK(put([]string{id(1)}, item(2, "Now first"), item(0, "First")))
	if len(after.list("pictures")) != 2 || after.str("pictures", 0, "id") != id(2) || after.str("pictures", 0, "alt") != "Now first" || after.str("pictures", 1, "id") != id(0) {
		t.Fatal(string(after.Raw))
	}
	expectStatus(t, "the removed one", e.get(list.str("pictures", 1, "url"), admin), 404)
	// The next one still goes last.
	if l := e.mustOK(add("Last")); l.str("pictures", 2, "alt") != "Last" {
		t.Fatal(string(l.Raw))
	}
	for i := 3; i < maxWelcomePictures; i++ {
		e.mustOK(e.do("POST", path, file, admin))
	}
	if r := e.do("POST", path, file, admin); r.Status != 409 || !strings.Contains(r.str("error", "message"), fmt.Sprint(maxWelcomePictures)) {
		t.Fatal(r.Status, string(r.Raw))
	}
}

// The hello screen is the first thing an invitee sees, before anything else is open to them.
func TestWelcomePicturesAreOpenDuringOnboarding(t *testing.T) {
	t.Parallel()
	e, alex, _ := newInvitee(t, nil)
	const path = "/api/club/welcome-pictures"
	list := e.mustOK(e.do("POST", path, upload("image/png", pictureFile(t, 20, 10), map[string]string{"alt": "x"}), e.owner()))
	expectStatus(t, "the list", e.get(path, alex), 200)
	expectStatus(t, "the picture", e.get(list.str("pictures", 0, "url"), alex), 200)
	expectStatus(t, "adding one", e.do("POST", path, upload("image/png", pictureFile(t, 20, 10), map[string]string{"alt": "x"}), alex), 403)
	expectStatus(t, "changing them", e.do("PUT", path, map[string]any{"pictures": []any{}}, alex), 403)
	expectStatus(t, "a link icon", e.get("/api/club/link-icons/notion", alex), 403)
}

// watched says when something has been read from it.
type watched struct {
	io.Reader
	read atomic.Bool
}

func (w *watched) Read(p []byte) (int, error) {
	w.read.Store(true)
	return w.Reader.Read(p)
}

// untilWaiting returns once a request waits in pictures.Turn, and fails if it answers before that.
func untilWaiting(t *testing.T, answer <-chan int) {
	t.Helper()
	buf := make([]byte, 4<<20)
	for end := time.Now().Add(30 * time.Second); time.Now().Before(end); time.Sleep(time.Millisecond) {
		select {
		case code := <-answer:
			t.Fatalf("answered %d before its turn", code)
		default:
		}
		for _, g := range strings.Split(string(buf[:runtime.Stack(buf, true)]), "\n\n") {
			state, calls, _ := strings.Cut(g, "\n")
			if strings.Contains(state, "[select") && strings.HasPrefix(calls, "officerdashboard/internal/pictures.Turn(") {
				return
			}
		}
	}
	t.Fatal("no request waits for its turn")
}

// An upload that waits for another holds nothing of its file meanwhile.
func TestAPictureIsNotReadBeforeItsTurn(t *testing.T) {
	e := newEnv(t)
	admin := e.as("user-leadership")
	for _, c := range []struct{ method, path string }{{"PUT", "/api/club/link-icons/notion"}, {"POST", "/api/club/welcome-pictures"}} {
		done, err := pictures.Turn(context.Background())
		if err != nil {
			t.Fatal(err)
		}
		body := &watched{Reader: strings.NewReader("--x\r\nContent-Disposition: form-data; name=\"alt\"\r\n\r\nWords\r\n--x\r\nContent-Disposition: form-data; name=\"file\"; filename=\"a\"\r\nContent-Type: image/png\r\n\r\n" + pictureFile(t, 40, 20) + "\r\n--x--\r\n")}
		send := func(ctx context.Context) <-chan int {
			req := httptest.NewRequest(c.method, "http://localhost:8090"+c.path, body).WithContext(ctx)
			req.Header.Set("Content-Type", "multipart/form-data; boundary=x")
			req.AddCookie(admin.cookie)
			answer := make(chan int, 1)
			go func() {
				rec := httptest.NewRecorder()
				e.h.ServeHTTP(rec, req)
				answer <- rec.Code
			}()
			untilWaiting(t, answer)
			return answer
		}
		// One that can't wait any longer is told so, and the next one waits on.
		short, giveUp := context.WithCancel(context.Background())
		answer := send(short)
		giveUp()
		if code := <-answer; code != 429 || body.read.Load() {
			t.Errorf("%s: gave up with %d, read %v", c.path, code, body.read.Load())
		}
		answer = send(context.Background())
		if body.read.Load() {
			t.Errorf("%s: read before its turn", c.path)
		}
		done()
		if code := <-answer; code != 200 {
			t.Errorf("%s: %d after its turn", c.path, code)
		}
	}
}

func TestWelcomePicturesTwoEditors(t *testing.T) {
	t.Parallel()
	e := newEnv(t)
	admin := e.as("user-leadership")
	const path = "/api/club/welcome-pictures"
	for _, alt := range []string{"First", "Second"} {
		e.mustOK(e.do("POST", path, upload("image/png", pictureFile(t, 20, 10), map[string]string{"alt": alt}), admin))
	}
	a := e.mustOK(e.get(path, admin))
	b := e.mustOK(e.get(path, admin))
	save := func(base reply, first, second string) reply {
		return e.do("PUT", path, map[string]any{
			"base": base.list("pictures"),
			"pictures": []any{
				map[string]string{"id": base.str("pictures", 0, "id"), "alt": first},
				map[string]string{"id": base.str("pictures", 1, "id"), "alt": second},
			},
		}, admin)
	}
	e.mustOK(save(a, "A's words", "Second"))
	e.mustOK(save(b, "First", "B's words"))
	got := e.mustOK(e.get(path, admin))
	if got.str("pictures", 0, "alt") != "A's words" || got.str("pictures", 1, "alt") != "B's words" {
		t.Fatalf("expected both edits, got %q and %q", got.str("pictures", 0, "alt"), got.str("pictures", 1, "alt"))
	}
	expectStatus(t, "same picture", save(b, "Other words", "Second"), 409)
	remove := e.do("PUT", path, map[string]any{
		"base":     b.list("pictures"),
		"removed":  []string{b.str("pictures", 0, "id")},
		"pictures": []any{b.at("pictures", 1)},
	}, admin)
	expectStatus(t, "remove edited picture", remove, 409)
	if msg := remove.str("error", "message"); msg != "Someone else changed the pictures. Discard your changes to see theirs" {
		t.Fatalf("unexpected removal conflict message: %q", msg)
	}
	if after := e.mustOK(e.get(path, admin)).list("pictures"); !reflect.DeepEqual(after, got.list("pictures")) {
		t.Fatalf("pictures changed after rejected removal: got %v, want %v", after, got.list("pictures"))
	}
	expectStatus(t, "old order", e.do("PUT", path, map[string]any{
		"base": []any{got.at("pictures", 1), got.at("pictures", 0)}, "pictures": got.list("pictures"),
	}, admin), 409)
}
