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
	c.S.typing.ServeStream(c.W, c.R, *u, c.S.liveSession(c.SessionID, u.ID))
	return nil
}

// liveSession checks a stream's session by the rules of withAuth: not signed out or expired,
// within its longest lifetime, and the account active. The user it loads answers for every
// record of that pass.
func (s *Server) liveSession(id, userID string) live.SignedIn {
	return func(ctx context.Context) (func(context.Context, string) (bool, error), error) {
		sess, err := s.db.Read().SessionByHash(ctx, id, s.nowMs())
		if errors.Is(err, store.ErrNotFound) {
			return nil, nil
		}
		if err != nil {
			return nil, err
		}
		if sess.User.ID != userID || !s.now().Before(time.UnixMilli(sess.CreatedAt).Add(sessionMaxAge)) {
			return nil, nil
		}
		return func(ctx context.Context, record string) (bool, error) { return s.liveReadable(ctx, &sess.User, record) }, nil
	}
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

// liveFields are the fields of each record kind that a page gives live typing: the usePresence
// calls in web/src (scripts/live-fields.test.mjs compares them). Removing one breaks tabs that
// still run an older bundle.
var liveFields = map[string][]string{
	"event":   {"description"},
	"contact": {"notes", "outreach"},
	"member":  {"auditNote"},
	"program": {"description"},
	"meeting": {"description"},
	"design":  {"brief", "references", "comment"},
	"request": {"justification", "comment"},
	"project": {"description", "activity"},
}

// liveAllow is asked when a tab joins a record: may this user read it?
func (s *Server) liveAllow(ctx context.Context, userID, record string) (bool, error) {
	u, err := s.db.Read().UserByID(ctx, userID)
	if errors.Is(err, store.ErrNotFound) {
		return false, nil
	}
	if err != nil || !u.Active {
		return false, err
	}
	return s.liveReadable(ctx, u, record)
}

// liveReadable is the one permission check behind live typing. Each kind follows the read rule
// of its detail or list endpoint. An error means the answer could not be read, not that it is no.
func (s *Server) liveReadable(ctx context.Context, u *store.User, record string) (bool, error) {
	q := s.db.Read()
	var err error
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
	case "meeting": // GET /api/orgcal/events, which leaves deleted meetings out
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
	default:
		return false, nil
	}
	if errors.Is(err, store.ErrNotFound) {
		return false, nil
	}
	return err == nil, err
}

// liveStored is the text a record's field holds now, which internal/live compares with what a
// tab says it saved. Create-only fields (comments, notes to a log) have none: nil.
func (s *Server) liveStored(ctx context.Context, record, field string) (*string, error) {
	q := s.db.Read()
	kind, id, _ := strings.Cut(record, ":")
	var text string
	var err error
	switch kind + "." + field {
	case "event.description":
		var e *store.Event
		if e, err = q.EventByID(ctx, id); err == nil && e.Description != nil {
			text = *e.Description
		}
	case "contact.notes":
		var c *store.Contact
		if c, err = q.ContactByID(ctx, id); err == nil {
			text = c.Notes
		}
	case "program.description":
		var p *store.Program
		if p, err = q.Program(ctx, id); err == nil {
			text = p.Description
		}
	case "meeting.description":
		var e *store.OrgEvent
		if e, err = q.OrgEvent(ctx, id); err == nil {
			text = e.Description
		}
	case "design.brief", "design.references":
		var d *store.DesignRequest
		if d, err = q.DesignRequestByID(ctx, id); err == nil {
			if text = d.Brief; field == "references" {
				text = d.Refs
			}
		}
	case "request.justification":
		var r *store.Request
		if r, err = q.RequestByID(ctx, id); err == nil {
			text = r.Justification
		}
	case "project.description":
		text, err = q.BuildspaceProjectDescription(ctx, id)
	default:
		return nil, nil
	}
	if errors.Is(err, store.ErrNotFound) {
		return nil, nil
	}
	if err != nil {
		s.log.Warn("live typing: could not read a saved field", "record", record, "field", field, "error", err)
		return nil, err
	}
	return &text, nil
}
