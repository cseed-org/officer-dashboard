package store

import (
	"context"
	"database/sql"
	"strconv"
	"strings"
)

// The club's own pictures (migration 0061): the icons of its links, and what is behind the words on
// the hello screen. What may be stored is decided in api/club_pictures.go.

// LinkIconUpload is the icon of a link that has a picture of its own. In ClubSettings it is followed
// by a colon and when it was uploaded, so a new picture has a new address.
const LinkIconUpload = "upload"

// LinkIcons are the icons of the club links: "" for none, a built-in name, or "upload:<when>".
type LinkIcons struct {
	Website string `json:"websiteIcon"`
	Notion  string `json:"notionIcon"`
	Drive   string `json:"driveIcon"`
}

// Of is the icon of a link by its name ("website", "notion", "drive"), or nil for another.
func (i *LinkIcons) Of(link string) *string {
	switch link {
	case "website":
		return &i.Website
	case "notion":
		return &i.Notion
	case "drive":
		return &i.Drive
	}
	return nil
}

// IsLinkIconUpload reports whether an icon, as LinkIcons has it, is an uploaded picture.
func IsLinkIconUpload(icon string) bool { return strings.HasPrefix(icon, LinkIconUpload+":") }

func (q *Queries) linkIcons(ctx context.Context) (LinkIcons, error) {
	var icons LinkIcons
	err := iter(q.q.QueryContext(ctx, `SELECT link, icon, updated_at FROM club_link_icons`)).each(func(rows *sql.Rows) error {
		var link, icon string
		var at int64
		if err := rows.Scan(&link, &icon, &at); err != nil {
			return err
		}
		if icon == LinkIconUpload {
			icon += ":" + strconv.FormatInt(at, 10)
		}
		if of := icons.Of(link); of != nil {
			*of = icon
		}
		return nil
	})
	return icons, err
}

// SetLinkIcon gives a link a built-in icon, or none for "". An uploaded picture it had is gone.
func (q *Queries) SetLinkIcon(ctx context.Context, link, icon string, now int64) error {
	if icon == "" {
		return q.Exec(ctx, `DELETE FROM club_link_icons WHERE link = ?`, link)
	}
	return q.Exec(ctx, `INSERT OR REPLACE INTO club_link_icons(link, icon, updated_at) VALUES(?,?,?)`, link, icon, now)
}

// PutLinkIconImage gives a link an uploaded picture.
func (q *Queries) PutLinkIconImage(ctx context.Context, link, mime string, body []byte, now int64) error {
	// Two uploads in the same millisecond still get two addresses.
	return q.Exec(ctx, `INSERT INTO club_link_icons(link, icon, mime_type, bytes, updated_at) VALUES(?1,'upload',?2,?3,?4)
		ON CONFLICT(link) DO UPDATE SET icon='upload', mime_type=excluded.mime_type, bytes=excluded.bytes, updated_at=max(excluded.updated_at, updated_at+1)`,
		link, mime, body, now)
}

// LinkIconImage is a link's uploaded picture; ErrNotFound when it has none.
func (q *Queries) LinkIconImage(ctx context.Context, link string) (mime string, body []byte, err error) {
	err = q.q.QueryRowContext(ctx, `SELECT mime_type, bytes FROM club_link_icons WHERE link = ? AND icon = 'upload'`, link).Scan(&mime, &body)
	return mime, body, notFound(err)
}

// WelcomePicture is a picture behind the words on the hello screen, without its bytes.
type WelcomePicture struct {
	ID            string
	Alt           string
	Width, Height int
}

// WelcomePictures lists them in order.
func (q *Queries) WelcomePictures(ctx context.Context) ([]WelcomePicture, error) {
	var out []WelcomePicture
	err := iter(q.q.QueryContext(ctx, `SELECT id, alt, width, height FROM welcome_pictures ORDER BY position, created_at, id`)).each(func(rows *sql.Rows) error {
		var p WelcomePicture
		err := rows.Scan(&p.ID, &p.Alt, &p.Width, &p.Height)
		out = append(out, p)
		return err
	})
	return out, err
}

// AddWelcomePicture puts a picture after the others.
func (q *Queries) AddWelcomePicture(ctx context.Context, p WelcomePicture, mime string, body []byte, now int64) error {
	return q.Exec(ctx, `INSERT INTO welcome_pictures(id, position, alt, mime_type, width, height, bytes, created_at)
		VALUES(?, (SELECT coalesce(max(position), 0) + 1 FROM welcome_pictures), ?, ?, ?, ?, ?, ?)`, p.ID, p.Alt, mime, p.Width, p.Height, body, now)
}

// ArrangeWelcomePicture sets a picture's place and words.
func (q *Queries) ArrangeWelcomePicture(ctx context.Context, id string, position int, alt string) error {
	return q.Exec(ctx, `UPDATE welcome_pictures SET position = ?, alt = ? WHERE id = ?`, position, alt, id)
}

// DeleteWelcomePicture removes a picture.
func (q *Queries) DeleteWelcomePicture(ctx context.Context, id string) error {
	return q.Exec(ctx, `DELETE FROM welcome_pictures WHERE id = ?`, id)
}

// WelcomePictureImage is a picture itself; ErrNotFound when it is gone.
func (q *Queries) WelcomePictureImage(ctx context.Context, id string) (mime string, body []byte, err error) {
	err = q.q.QueryRowContext(ctx, `SELECT mime_type, bytes FROM welcome_pictures WHERE id = ?`, id).Scan(&mime, &body)
	return mime, body, notFound(err)
}
