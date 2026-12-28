package api

import (
	"net/http"
	"slices"
	"strconv"
	"strings"

	"officerdashboard/internal/store"
	"officerdashboard/internal/validate"
)

// botReportsPerMinute is per token. The bot reports after a start and after each change.
const botReportsPerMinute = 10

// botSettingNames are the settings by their names in JSON.
var botSettingNames = []string{"memberRoleId", "builderRoleId", "mentorRoleId", "officerRoleId", "officerChannelId", "officerChannelViewerIds", "mentionChannelIds", "practiceMode"}

// BotReportDTO is what Settings shows of the bot's last report.
type BotReportDTO struct {
	store.BotReport
	ReportedAt string `json:"reportedAt"`
}

// botSettingsCurrent takes the bot's word for what it uses. It never changes what an owner saved.
// Fields it doesn't know are ignored and never stored, so a newer bot works with an older dashboard.
func (c *Ctx) botSettingsCurrent() error {
	t, err := c.authenticateToken("bot:settings")
	if err != nil {
		return err
	}
	if ok, wait := c.S.botReportLimit.allow(t.ID); !ok {
		c.W.Header().Set("Retry-After", strconv.Itoa(retryAfter(wait)))
		return fail(http.StatusTooManyRequests, "rate_limited", "Too many requests; try again in a minute")
	}
	raw, err := readBody(c, 16<<10)
	if err != nil {
		return err
	}
	var report store.BotReport
	if err := c.jsonBodyFrom(raw, func(r *validate.Reader) { report = readBotReport(r) }); err != nil {
		return err
	}
	ctx, now := c.Context(), c.S.nowMs()
	if err := c.S.db.Write(ctx, func(q *store.Queries) error {
		if _, err := c.serviceTokenIn(q, "bot:settings"); err != nil {
			return err
		}
		if err := q.TouchToken(ctx, t.ID, now); err != nil {
			return err
		}
		return q.SaveBotReport(ctx, report, now)
	}); err != nil {
		return err
	}
	writeJSON(c.W, 200, map[string]any{"ok": true})
	return nil
}

func readBotReport(r *validate.Reader) store.BotReport {
	var out store.BotReport
	if f := r.Int("appliedRevision", validate.I{Req: true, Null: true, Min: validate.Lo(0)}); f.Has() {
		out.AppliedRevision = &f.V
	}
	switch {
	case !r.Has("refused"):
		r.Issues.Add("refused", "Invalid input: expected object or null, received undefined")
	case string(r.Raw("refused")) != "null":
		botReportPart(r, "refused", func(sub *validate.Reader) {
			refused := store.BotRefusal{Revision: sub.Int("revision", validate.I{Req: true, Min: validate.Lo(0)}).V}
			if name := sub.Str("setting", validate.S{Null: true}).V; slices.Contains(botSettingNames, name) {
				refused.Setting = &name
			}
			out.Refused = &refused
		})
	}
	botReportPart(r, "settings", func(sub *validate.Reader) { out.Settings = readBotValues(sub) })
	botReportPart(r, "setupSettings", func(sub *validate.Reader) { out.SetupSettings = readBotValues(sub) })
	return out
}

// botReportPart reads an object inside the report and names it in what is wrong there.
func botReportPart(r *validate.Reader, key string, read func(sub *validate.Reader)) {
	if !r.Has(key) {
		r.Issues.Add(key, "Invalid input: expected object, received undefined")
		return
	}
	sub := validate.FromJSON(r.Raw(key))
	if sub.Issues.Any() {
		r.Issues.Add(key, "Invalid input: expected object")
		return
	}
	read(sub)
	for field, messages := range sub.Issues.Field {
		for _, message := range messages {
			r.Issues.Add(key+"."+field, message)
		}
	}
}

// readBotValues reads all the settings. Only an ID may be null: the bot's setup doesn't have it.
func readBotValues(r *validate.Reader) store.BotValues {
	for _, name := range botSettingNames {
		if !r.Has(name) {
			r.Issues.Add(name, "Invalid input: received undefined")
		} else if !strings.HasSuffix(name, "Id") && string(r.Raw(name)) == "null" {
			r.Issues.Add(name, "Invalid input: received null")
		}
	}
	s := readBotFields(r)
	if r.Issues.Any() {
		return store.BotValues{}
	}
	return store.BotValues{
		MemberRoleID: s.MemberRoleID, BuilderRoleID: s.BuilderRoleID, MentorRoleID: s.MentorRoleID, OfficerRoleID: s.OfficerRoleID,
		OfficerChannelID: s.OfficerChannelID, OfficerChannelViewerIDs: *s.OfficerChannelViewerIDs, MentionChannelIDs: *s.MentionChannelIDs, PracticeMode: *s.PracticeMode,
	}
}
