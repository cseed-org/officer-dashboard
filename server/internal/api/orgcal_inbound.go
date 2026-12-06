package api

import (
	"context"

	"officerdashboard/internal/orgcal"
	"officerdashboard/internal/store"
)

// orgPushInbound: invites someone else sent the org account are not the dashboard's to
// write; nothing is pushed for them yet.
func (s *Server) orgPushInbound(ctx context.Context, client orgcal.Client, token string, e store.OrgEvent) error {
	return nil
}
