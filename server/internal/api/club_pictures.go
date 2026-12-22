package api

import (
	"context"
	"errors"
	"fmt"
	"io"
	"net/http"
	"slices"
	"strings"
	"time"

	"officerdashboard/internal/auth"
	"officerdashboard/internal/files"
	"officerdashboard/internal/pictures"
	"officerdashboard/internal/store"
	"officerdashboard/internal/validate"
)

// The club's own pictures, set by people with Organization settings: the icons of the club links, and
// the pictures behind the words on the hello screen. Every upload is made again by the server
// (internal/pictures) before it is stored, so the file that was sent is never served.

// clubLinks are the links of the Links card, by the name their fields start with.
var clubLinks = []string{"website", "notion", "drive"}

// linkIconNames are the built-in icons: LINK_ICONS in src/core/constants.ts (the contract check saves
// each one), drawn from web/public/link-icons.
var linkIconNames = []string{
	"google-drive", "google-docs", "google-sheets", "google-slides", "google-forms", "notion", "onedrive", "dropbox",
	"figma", "canva", "github", "discord", "slack", "instagram", "linkedin", "youtube", "zoom",
	"link", "website", "folder", "document", "form", "calendar", "event", "people", "video",
}

const (
	// linkIconSize is three times the largest an icon is shown.
	linkIconSize           = 128
	linkIconMaxBytes       = 5 << 20
	welcomePictureMaxBytes = 10 << 20
	welcomePictureSize     = 1920
	maxWelcomePictures     = 12
)

var errLinkUnknown = notFoundErr("Record not found")

// pictureWait is how long an upload waits for the one before it, well within the server's own limit
// for reading and answering a request.
const pictureWait = 20 * time.Second

// pictureTurn waits for this upload's turn. Nothing of it is read before then.
func (c *Ctx) pictureTurn() (done func(), err error) {
	ctx, cancel := context.WithTimeout(c.Context(), pictureWait)
	defer cancel()
	if done, err = pictures.Turn(ctx); err != nil {
		c.W.Header().Set("Retry-After", "5")
		return nil, fail(http.StatusTooManyRequests, "rate_limited", "Other pictures are being saved. Try again in a moment")
	}
	return done, nil
}

// pictureUpload reads the "file" of a multipart request, and checks that it is what it says it is.
func (c *Ctx) pictureUpload(maxBytes int64, svg bool) (mime string, body []byte, err error) {
	kinds := "Choose a PNG, JPG or WebP file"
	if svg {
		kinds = "Choose a PNG, JPG, WebP or SVG file"
	}
	c.R.Body = http.MaxBytesReader(c.W, c.R.Body, maxBytes+64<<10)
	if err := c.R.ParseMultipartForm(maxBytes + 64<<10); err != nil {
		var large *http.MaxBytesError
		if errors.As(err, &large) {
			return "", nil, badRequest(fmt.Sprintf("Choose a file up to %d MB", maxBytes>>20))
		}
		return "", nil, badRequest(kinds)
	}
	sent := c.R.MultipartForm.File["file"]
	if len(sent) != 1 {
		return "", nil, badRequest(kinds)
	}
	mime = strings.ToLower(strings.TrimSpace(strings.SplitN(sent[0].Header.Get("Content-Type"), ";", 2)[0]))
	isSVG := mime == "image/svg+xml"
	if _, raster := coverMIME[mime]; !raster && !(svg && isSVG) {
		return "", nil, badRequest(kinds)
	}
	if sent[0].Size > maxBytes {
		return "", nil, badRequest(fmt.Sprintf("Choose a file up to %d MB", maxBytes>>20))
	}
	f, err := sent[0].Open()
	if err != nil {
		return "", nil, badRequest(kinds)
	}
	defer f.Close()
	if body, err = io.ReadAll(f); err != nil {
		return "", nil, badRequest(kinds)
	}
	if !isSVG {
		if err := files.CheckContent(mime, body); err != nil {
			return "", nil, err
		}
	}
	return mime, body, nil
}

// uploadedFile reads the "file" of a parsed multipart request, a receipt or a design file, and
// checks that it is what it says it is.
func (c *Ctx) uploadedFile() (name, mime string, body []byte, err error) {
	sent := c.R.MultipartForm.File["file"]
	if len(sent) == 0 {
		return "", "", nil, badRequest("File required")
	}
	mime = strings.ToLower(strings.TrimSpace(strings.SplitN(sent[0].Header.Get("Content-Type"), ";", 2)[0]))
	if err := files.ValidateUpload(mime, sent[0].Size); err != nil {
		return "", "", nil, err
	}
	f, err := sent[0].Open()
	if err != nil {
		return "", "", nil, badRequest("File required")
	}
	defer f.Close()
	if body, err = io.ReadAll(f); err != nil {
		return "", "", nil, badRequest("File required")
	}
	return sent[0].Filename, mime, body, files.CheckContent(mime, body)
}

// pictureRefused answers 400 when the file was the problem.
func pictureRefused(err error) error {
	var refused pictures.Error
	if errors.As(err, &refused) {
		return badRequest(refused.Error())
	}
	return err
}

// writePicture serves a stored picture. Its address changes when it does, so a browser may keep it.
// The policy keeps a picture opened on its own from running or loading anything.
func (c *Ctx) writePicture(mime string, body []byte) {
	h := c.W.Header()
	h.Set("Content-Type", mime)
	h.Set("Content-Length", fmt.Sprint(len(body)))
	h.Set("Content-Disposition", "inline")
	h.Set("X-Content-Type-Options", "nosniff")
	h.Set("Content-Security-Policy", "default-src 'none'; sandbox")
	h.Set("Cache-Control", "private, max-age=31536000, immutable")
	c.W.WriteHeader(200)
	_, _ = c.W.Write(body)
}

func (c *Ctx) linkIconGet() error {
	if _, err := c.officer(); err != nil {
		return err
	}
	mime, body, err := c.S.db.Read().LinkIconImage(c.Context(), c.R.PathValue("link"))
	if err != nil {
		return err
	}
	c.writePicture(mime, body)
	return nil
}

func (c *Ctx) linkIconPut() error {
	if _, err := c.can(auth.OrganizationSettings); err != nil {
		return err
	}
	link := c.R.PathValue("link")
	if !slices.Contains(clubLinks, link) {
		return errLinkUnknown
	}
	done, err := c.pictureTurn()
	if err != nil {
		return err
	}
	defer done()
	mime, body, err := c.pictureUpload(linkIconMaxBytes, true)
	if err != nil {
		return err
	}
	if mime == "image/svg+xml" {
		body, err = pictures.CleanSVG(body)
	} else {
		var icon pictures.Picture
		icon, err = pictures.Icon(mime, body, linkIconSize)
		mime, body = icon.MIME, icon.Bytes
	}
	if err != nil {
		return pictureRefused(err)
	}
	ctx := c.Context()
	var after store.ClubSettings
	if err := c.S.db.Write(ctx, func(q *store.Queries) error {
		if _, err := c.canIn(q, auth.OrganizationSettings); err != nil {
			return err
		}
		before, err := q.ClubSettings(ctx)
		if err != nil {
			return err
		}
		if err := q.PutLinkIconImage(ctx, link, mime, body, c.S.nowMs()); err != nil {
			return err
		}
		if after, err = q.ClubSettings(ctx); err != nil {
			return err
		}
		return c.audit(ctx, q, "club_settings.link_icon_uploaded", "club_settings", "1",
			map[string]any{"link": link, "icon": *before.Of(link)}, map[string]any{"link": link, "icon": *after.Of(link), "mimeType": mime, "sizeBytes": len(body)})
	}); err != nil {
		return err
	}
	writeJSON(c.W, 200, after)
	return nil
}

// WelcomePictureDTO is a picture on the hello screen.
type WelcomePictureDTO struct {
	ID     string `json:"id"`
	Alt    string `json:"alt"`
	URL    string `json:"url"`
	Width  int    `json:"width"`
	Height int    `json:"height"`
}

func welcomePicturesBody(list []store.WelcomePicture) map[string]any {
	out := make([]WelcomePictureDTO, 0, len(list))
	for _, p := range list {
		out = append(out, WelcomePictureDTO{ID: p.ID, Alt: p.Alt, URL: "/api/club/welcome-pictures/" + p.ID, Width: p.Width, Height: p.Height})
	}
	return map[string]any{"pictures": out}
}

// Open during onboarding, like the picture itself: an invitee sees the hello screen first.
func (c *Ctx) welcomePicturesGet() error {
	if _, err := c.officer(); err != nil {
		return err
	}
	list, err := c.S.db.Read().WelcomePictures(c.Context())
	if err != nil {
		return err
	}
	writeJSON(c.W, 200, welcomePicturesBody(list))
	return nil
}

func (c *Ctx) welcomePictureGet() error {
	if _, err := c.officer(); err != nil {
		return err
	}
	mime, body, err := c.S.db.Read().WelcomePictureImage(c.Context(), c.R.PathValue("id"))
	if err != nil {
		return err
	}
	c.writePicture(mime, body)
	return nil
}

var altRule = validate.S{Req: true, Trim: true, Min: 1, Max: 200}

func (c *Ctx) welcomePictureAdd() error {
	if _, err := c.can(auth.OrganizationSettings); err != nil {
		return err
	}
	done, err := c.pictureTurn()
	if err != nil {
		return err
	}
	defer done()
	mime, body, err := c.pictureUpload(welcomePictureMaxBytes, false)
	if err != nil {
		return err
	}
	alt := strings.TrimSpace(c.R.FormValue("alt"))
	if n := len([]rune(alt)); n == 0 || n > altRule.Max {
		return badRequest("Say what the picture shows, in up to 200 characters")
	}
	full := conflict(fmt.Sprintf("There are already %d pictures. Remove one first", maxWelcomePictures))
	ctx := c.Context()
	// Checked before the work of resizing it, and again when it is saved.
	if list, err := c.S.db.Read().WelcomePictures(ctx); err != nil {
		return err
	} else if len(list) >= maxWelcomePictures {
		return full
	}
	photo, err := pictures.Photo(mime, body, welcomePictureSize)
	if err != nil {
		return pictureRefused(err)
	}
	p := store.WelcomePicture{ID: auth.UUID(), Alt: alt, Width: photo.Width, Height: photo.Height}
	var list []store.WelcomePicture
	if err := c.S.db.Write(ctx, func(q *store.Queries) error {
		if _, err := c.canIn(q, auth.OrganizationSettings); err != nil {
			return err
		}
		before, err := q.WelcomePictures(ctx)
		if err != nil {
			return err
		}
		if len(before) >= maxWelcomePictures {
			return full
		}
		if err := q.AddWelcomePicture(ctx, p, photo.MIME, photo.Bytes, c.S.nowMs()); err != nil {
			return err
		}
		list = append(before, p)
		return c.audit(ctx, q, "welcome_picture.added", "welcome_picture", p.ID, nil,
			map[string]any{"alt": alt, "width": p.Width, "height": p.Height, "sizeBytes": len(photo.Bytes)})
	}); err != nil {
		return err
	}
	writeJSON(c.W, 200, welcomePicturesBody(list))
	return nil
}

// welcomePicturesPut merges edits to different pictures while checking the order the editor saw.
func (c *Ctx) welcomePicturesPut() error {
	if _, err := c.can(auth.OrganizationSettings); err != nil {
		return err
	}
	var base, want []store.WelcomePicture
	var removed []string
	if err := c.jsonBody(func(r *validate.Reader) {
		r.Objects("base", true, maxWelcomePictures, func(_ int, sub *validate.Reader) {
			base = append(base, store.WelcomePicture{ID: sub.Str("id", validate.S{Req: true, Min: 1, Max: 64}).V, Alt: sub.Str("alt", altRule).V})
		})
		r.Objects("pictures", true, maxWelcomePictures, func(_ int, sub *validate.Reader) {
			want = append(want, store.WelcomePicture{ID: sub.Str("id", validate.S{Req: true, Min: 1, Max: 64}).V, Alt: sub.Str("alt", altRule).V})
		})
		removed = r.Strings("removed", false, 0, maxWelcomePictures, nil, 64)
	}); err != nil {
		return err
	}
	ctx := c.Context()
	var list []store.WelcomePicture
	if err := c.S.db.Write(ctx, func(q *store.Queries) error {
		if _, err := c.canIn(q, auth.OrganizationSettings); err != nil {
			return err
		}
		before, err := q.WelcomePictures(ctx)
		if err != nil {
			return err
		}
		stale := conflict("Someone else changed the pictures. Discard your changes to see theirs")
		if len(base) != len(before) {
			return stale
		}
		named := slices.Clone(removed)
		for _, p := range want {
			named = append(named, p.ID)
		}
		have := make([]string, 0, len(before))
		for i, p := range before {
			if base[i].ID != p.ID {
				return stale
			}
			if base[i].Alt != p.Alt {
				j := slices.IndexFunc(want, func(w store.WelcomePicture) bool { return w.ID == p.ID })
				if j < 0 || (want[j].Alt != base[i].Alt && want[j].Alt != p.Alt) {
					return stale
				}
				want[j].Alt = p.Alt
			}
			have = append(have, p.ID)
		}
		slices.Sort(named)
		slices.Sort(have)
		if !slices.Equal(named, have) {
			return stale
		}
		for _, id := range removed {
			if err := q.DeleteWelcomePicture(ctx, id); err != nil {
				return err
			}
		}
		for i, p := range want {
			if err := q.ArrangeWelcomePicture(ctx, p.ID, i+1, p.Alt); err != nil {
				return err
			}
		}
		if list, err = q.WelcomePictures(ctx); err != nil {
			return err
		}
		if slices.Equal(before, list) {
			return nil
		}
		return c.audit(ctx, q, "welcome_pictures.updated", "welcome_picture", "", welcomePicturesAudit(before), welcomePicturesAudit(list))
	}); err != nil {
		return err
	}
	writeJSON(c.W, 200, welcomePicturesBody(list))
	return nil
}

func welcomePicturesAudit(list []store.WelcomePicture) map[string]any {
	alts := []string{}
	for _, p := range list {
		alts = append(alts, p.Alt)
	}
	return map[string]any{"pictures": alts}
}
