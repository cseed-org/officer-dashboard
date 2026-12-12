package api

import (
	"context"
	"net/url"
	"officerdashboard/internal/auth"
	"officerdashboard/internal/store"
	"officerdashboard/internal/validate"
	"slices"
	"strings"
	"time"
)

func validTimezone(zone string) bool {
	if zone == "Local" || (zone != "UTC" && !strings.Contains(zone, "/")) {
		return false
	}
	_, err := time.LoadLocation(zone)
	return err == nil
}
func (c *Ctx) clubSettingsGet() error {
	if _, err := c.officer(); err != nil {
		return err
	}
	s, err := c.S.db.Read().ClubSettings(c.Context())
	if err != nil {
		return err
	}
	writeJSON(c.W, 200, s)
	return nil
}
func (c *Ctx) clubSettingsPut() error {
	if _, err := c.can(auth.OrganizationSettings); err != nil {
		return err
	}
	var s store.ClubSettings
	var website, notion, drive, orgName validate.Field[string]
	icons := map[string]validate.Field[string]{}
	if err := c.jsonBody(func(r *validate.Reader) {
		website = r.Str("websiteUrl", validate.S{Max: 2048, Trim: true})
		notion = r.Str("notionUrl", validate.S{Max: 2048, Trim: true})
		drive = r.Str("driveUrl", validate.S{Max: 2048, Trim: true})
		for key, field := range map[string]validate.Field[string]{"websiteUrl": website, "notionUrl": notion, "driveUrl": drive} {
			if field.V != "" {
				u, err := url.Parse(field.V)
				if err != nil || u.Hostname() == "" || (u.Scheme != "https" && u.Scheme != "http") || u.User != nil {
					r.Issues.Add(key, "Use an http or https URL")
				}
			}
		}
		for _, link := range clubLinks {
			icon := r.Str(link+"Icon", validate.S{Max: 40})
			if icon.Set && icon.V != "" && !store.IsLinkIconUpload(icon.V) && !slices.Contains(linkIconNames, icon.V) {
				r.Issues.Add(link+"Icon", "Choose an icon from the list")
			}
			icons[link] = icon
		}
		// Optional: a save that leaves it out keeps the name the organization has.
		orgName = r.Str("orgName", validate.S{Trim: true, Min: 1, Max: 80})
		s.ClubTimezone = r.Str("clubTimezone", validate.S{Req: true, Max: 100}).V
		s.Location = r.Str("location", validate.S{Req: true, Trim: true, Min: 1, Max: 200}).V
		if !validTimezone(s.ClubTimezone) {
			r.Issues.Add("clubTimezone", "Choose an IANA time zone")
		}
	}); err != nil {
		return err
	}
	ctx := c.Context()
	if err := c.S.db.Write(ctx, func(q *store.Queries) error {
		if _, err := c.canIn(q, auth.OrganizationSettings); err != nil {
			return err
		}
		prior, err := q.ClubSettings(ctx)
		if err != nil {
			return err
		}
		s.WebsiteURL, s.NotionURL, s.DriveURL, s.OrgName, s.LinkIcons = prior.WebsiteURL, prior.NotionURL, prior.DriveURL, prior.OrgName, prior.LinkIcons
		if orgName.Set {
			s.OrgName = orgName.V
		}
		if website.Set {
			s.WebsiteURL = website.V
		}
		if notion.Set {
			s.NotionURL = notion.V
		}
		if drive.Set {
			s.DriveURL = drive.V
		}
		for _, link := range clubLinks {
			// An uploaded picture is set by its own request; sent back here it means "as it is".
			icon, now := icons[link], s.Of(link)
			if !icon.Set || icon.V == *now || store.IsLinkIconUpload(icon.V) {
				continue
			}
			if err := q.SetLinkIcon(ctx, link, icon.V, c.S.nowMs()); err != nil {
				return err
			}
			*now = icon.V
		}
		s = s.WithDefaultLinks()
		if err = q.SaveClubSettings(ctx, s); err != nil {
			return err
		}
		return c.audit(ctx, q, "club_settings.updated", "club_settings", "1", prior, s)
	}); err != nil {
		return err
	}
	writeJSON(c.W, 200, s)
	return nil
}

// clubZone is the club's time zone (Settings), for anything shared across officers.
func (s *Server) clubZone(ctx context.Context) *time.Location {
	if cs, err := s.db.Read().ClubSettings(ctx); err == nil {
		if zone, err := time.LoadLocation(cs.ClubTimezone); err == nil {
			return zone
		}
	}
	zone, _ := time.LoadLocation(store.DefaultTimezone)
	return zone
}

// Delivery and shared drafts use the same persisted zone as the dashboard.
func (s *Server) effectiveZone(ctx context.Context, userID string) *time.Location {
	zone, err := s.db.Read().EffectiveTimezone(ctx, userID)
	if err == nil {
		return zone
	}
	zone, _ = time.LoadLocation(store.DefaultTimezone)
	return zone
}
