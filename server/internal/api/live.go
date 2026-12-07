package api

import (
	"context"
	"strings"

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
	c.S.typing.ServeStream(c.W, c.R, *u)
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

// liveAllow is the one permission check internal/live asks: may this user read the record?
// Each kind follows the read rule of its detail or list endpoint.
func (s *Server) liveAllow(ctx context.Context, userID, record string) bool {
	q := s.db.Read()
	u, err := q.UserByID(ctx, userID)
	if err != nil || !u.Active {
		return false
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
	case "meeting": // GET /api/orgcal/events
		_, err = q.OrgEvent(ctx, id)
	case "design": // GET /api/design-requests/{id}
		_, err = q.DesignRequestByID(ctx, id)
	case "request": // GET /api/requests/{id}: a draft is its requester's and approvers' only
		var r *store.Request
		r, err = q.RequestByID(ctx, id)
		if err == nil && r.Status == "draft" && r.RequesterID != u.ID && !hasPermission(ctx, q, u, auth.ApprovePurchases) {
			return false
		}
	case "project": // GET /api/buildspace-launchpad: any officer
		var ok bool
		if ok, err = q.BuildspaceProjectExists(ctx, id); err == nil && !ok {
			return false
		}
	default:
		return false
	}
	return err == nil
}
