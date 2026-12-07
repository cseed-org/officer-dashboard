package plus_test

import (
	"context"
	"errors"
	"strings"
	"testing"
	"time"

	"officerdashboard/internal/lumasync/lumamock"
	"officerdashboard/internal/lumasync/plus"
)

func TestSignature(t *testing.T) {
	now := time.Unix(1_800_000_000, 0)
	body := []byte(`{"type":"guest.registered","data":{}}`)
	header := plus.Sign("whsec_abc", now, body)
	if _, err := plus.Verify("whsec_abc", header, body, now.Add(time.Minute)); err != nil {
		t.Fatal(err)
	}
	refused := map[string]func() (time.Time, error){
		"other secret": func() (time.Time, error) { return plus.Verify("whsec_xyz", header, body, now) },
		"changed body": func() (time.Time, error) { return plus.Verify("whsec_abc", header, []byte(`{}`), now) },
		"old":          func() (time.Time, error) { return plus.Verify("whsec_abc", header, body, now.Add(10*time.Minute)) },
		"no secret":    func() (time.Time, error) { return plus.Verify("", header, body, now) },
		"no header":    func() (time.Time, error) { return plus.Verify("whsec_abc", "", body, now) },
		"no v1":        func() (time.Time, error) { return plus.Verify("whsec_abc", strings.Split(header, ",")[0], body, now) },
	}
	for name, try := range refused {
		if _, err := try(); !errors.Is(err, plus.ErrSignature) {
			t.Errorf("%s: %v", name, err)
		}
	}
	// A rotated secret may sign with several v1 values: any one verifies.
	two := header + ",v1=" + strings.Repeat("0", 64)
	if _, err := plus.Verify("whsec_abc", two, body, now); err != nil {
		t.Fatal(err)
	}
}

// Every call the client makes matches Luma's OpenAPI spec (the mock refuses anything else).
func TestClientAgainstTheSpec(t *testing.T) {
	m := lumamock.New(t, "secret-key")
	c := m.Client()
	ctx := context.Background()
	if _, err := c.KeySelf(ctx); err != nil {
		t.Fatal(err)
	}
	name, start, tz, md := "Demo", "2026-12-10T02:00:00Z", "America/Los_Angeles", "**hi**"
	capacity := int64(40)
	id, err := c.CreateEvent(ctx, plus.EventInput{Name: &name, StartAt: &start, Timezone: &tz, DescriptionMD: &md, MaxCapacity: &capacity, Location: &plus.Address{Type: "manual", Address: "Hall"}})
	if err != nil {
		t.Fatal(err)
	}
	if err := c.UpdateEvent(ctx, id, plus.EventInput{Name: &name}); err != nil {
		t.Fatal(err)
	}
	ev, err := c.GetEvent(ctx, id)
	if err != nil || ev.Name != "Demo" || *ev.MaxCapacity != 40 {
		t.Fatalf("%+v %v", ev, err)
	}
	cover, err := c.UploadCover(ctx, "image/png", []byte("png"))
	if err != nil || !strings.HasPrefix(cover, "https://images.lumacdn.com/") {
		t.Fatalf("cover %q %v", cover, err)
	}
	if err := c.UpdateEvent(ctx, id, plus.EventInput{CoverURL: &cover}); err != nil {
		t.Fatal(err)
	}
	if _, err := c.UploadCover(ctx, "image/webp", []byte("x")); err == nil {
		t.Fatal("sent a cover Luma cannot take")
	}
	m.AddGuest(id, lumamock.Guest{ID: "gst-1", Email: "a@example.org", Status: "pending_approval"})
	if err := c.SetGuestStatus(ctx, id, "gst-1", "approved"); err != nil {
		t.Fatal(err)
	}
	m.Lenient = true
	if err := c.SetGuestStatus(ctx, id, "gst-1", "maybe"); err == nil {
		t.Fatal("sent a status outside the spec's enum")
	}
	hook, err := c.CreateWebhook(ctx, "https://dash.example.org/api/hooks/luma")
	if err != nil || hook.Secret == "" {
		t.Fatalf("%+v %v", hook, err)
	}
	// A wrong key: refused, and the key never appears in the error.
	bad := *c
	bad.Key = "wrong-key-123"
	_, err = bad.KeySelf(ctx)
	if !plus.Unauthorized(err) || strings.Contains(err.Error(), "wrong-key-123") {
		t.Fatalf("bad key: %v", err)
	}
}
