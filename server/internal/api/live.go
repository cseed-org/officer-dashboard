package api

import (
	"context"
	"errors"
	"slices"
	"strings"
	"time"

	"officerdashboard/internal/auth"
	"officerdashboard/internal/live"
	"officerdashboard/internal/store"
)

// Live typing (internal/live, docs/live-typing.md): GET /api/live is a tab's event stream and
// POST /api/live joins a record, sends a draft or leaves. Officers' browser sessions only.

func (c *Ctx) liveUser() (*live.User, error) {
	if c.S.typing == nil {
		return nil, fail(404, "not_configured", "Live typing is off")
	}
	if c.Agent != "" || c.Token != nil {
		return nil, forbidden("Live typing needs a browser session")
	}
	u, err := c.officer()
	if err != nil {
		return nil, err
	}
	return &live.User{ID: u.ID, Name: u.Name, AvatarURL: u.AvatarURL}, nil
}

func (c *Ctx) liveStream() error {
	u, err := c.liveUser()
	if err != nil {
		return err
	}
	// The rules of withAuth: not signed out or expired, within its longest lifetime, account active.
	c.S.typing.ServeStream(c.W, c.R, *u, func(ctx context.Context) (bool, error) {
		sess, err := c.S.db.Read().SessionByHash(ctx, c.SessionID, c.S.nowMs())
		if errors.Is(err, store.ErrNotFound) {
			return false, nil
		}
		return err == nil && c.S.now().Before(time.UnixMilli(sess.CreatedAt).Add(sessionMaxAge)), err
	})
	return nil
}

func (c *Ctx) livePost() error {
	u, err := c.liveUser()
	if err != nil {
		return err
	}
	c.S.typing.ServePost(c.W, c.R, *u)
	return nil
}

// CloseLive ends every live stream so a graceful shutdown does not wait on them.
func (s *Server) CloseLive() {
	if s.typing != nil {
		s.typing.Close()
	}
}

// liveFields are the fields of each record kind that take live drafts: the usePresence calls in
// web/src (scripts/live-fields.test.mjs). Keep a retired one for tabs on an older bundle.
var liveFields = map[string][]string{
	"event":   {"description", "lumaDescription"},
	"contact": {"notes", "outreach"},
	"member":  {"auditNote"},
	"program": {"description"},
	"meeting": {"description"},
	"design":  {"brief", "references", "comment"},
	"request": {"justification", "comment"},
	"project": {"description", "activity"},
	"note":    {"summary"},
}

// liveAllow is the one permission check internal/live asks: may this user read the record?
// Each kind follows the read rule of its detail or list endpoint.
func (s *Server) liveAllow(ctx context.Context, userID, record string) (bool, error) {
	q := s.db.Read()
	u, err := q.UserByID(ctx, userID)
	if errors.Is(err, store.ErrNotFound) {
		return false, nil
	}
	if err != nil || !u.Active {
		return false, err
	}
	kind, id, _ := strings.Cut(record, ":")
	switch kind {
	case "event": // GET /api/events/{id}
		_, err = q.EventByID(ctx, id)
	case "contact": // GET /api/contacts/{id}
		_, err = q.ContactByID(ctx, id)
	case "member": // GET /api/members/{id}
		_, err = q.Member(ctx, id)
	case "program": // GET /api/programs
		_, err = q.Program(ctx, id)
	case "meeting": // GET /api/orgcal/events, which leaves deleted ones out
		var e *store.OrgEvent
		if e, err = q.OrgEvent(ctx, id); err == nil {
			return e.DeletedAt == nil, nil
		}
	case "design": // GET /api/design-requests/{id}
		_, err = q.DesignRequestByID(ctx, id)
	case "request": // GET /api/requests/{id}: a draft is its requester's and approvers' only
		var r *store.Request
		r, err = q.RequestByID(ctx, id)
		if err == nil && r.Status == "draft" && r.RequesterID != u.ID {
			held, err := q.UserPermissions(ctx, u)
			return slices.Contains(held, auth.ApprovePurchases), err
		}
	case "project": // GET /api/buildspace-launchpad: any officer
		return q.BuildspaceProjectExists(ctx, id)
	case "note": // GET /api/meeting-notes/{id}
		var m *store.MeetingNote
		if m, err = q.MeetingNote(ctx, id); err == nil {
			return m.ReadableBy(u.ID), nil
		}
	default:
		return false, nil
	}
	if errors.Is(err, store.ErrNotFound) {
		return false, nil
	}
	return err == nil, err
}
