package api

import (
	"context"
	"fmt"
	"reflect"
	"slices"
	"strconv"

	"officerdashboard/internal/store"
	"officerdashboard/internal/validate"
)

// botListMax is the most channels or people one list may hold (BOT_SETTINGS_LIST_MAX in contracts.ts).
const botListMax = 20

// BotSettingsDTO is what the Discord bot reads.
type BotSettingsDTO struct {
	Revision int64             `json:"revision"`
	Settings store.BotSettings `json:"settings"`
}

// DiscordBotSettingsDTO is what an owner sees in Settings.
type DiscordBotSettingsDTO struct {
	BotSettingsDTO
	UpdatedAt *string `json:"updatedAt"`
	UpdatedBy *string `json:"updatedBy"`
	// Current is the bot's last report; nil before the first.
	Current *BotReportDTO `json:"current"`
}

// botSettings tells the Discord bot what an owner changed for it. It writes nothing, not even the
// token's last use.
func (c *Ctx) botSettings() error {
	if _, err := c.authenticateToken("bot:settings"); err != nil {
		return err
	}
	saved, err := c.S.db.Read().BotSettings(c.Context())
	if err != nil {
		return err
	}
	writeJSON(c.W, 200, BotSettingsDTO{saved.Revision, saved.Settings})
	return nil
}

// botSettingsOwner admits a signed-in owner using the dashboard directly, not an agent acting for one.
func (c *Ctx) botSettingsOwner(q *store.Queries) (*store.User, error) {
	if c.Agent != "" || c.Token != nil {
		return nil, forbidden("The Discord bot's settings can't be managed through an agent")
	}
	return c.ownerIn(q)
}

func discordBotSettings(ctx context.Context, q *store.Queries) (DiscordBotSettingsDTO, error) {
	s, err := q.BotSettings(ctx)
	if err != nil {
		return DiscordBotSettingsDTO{}, err
	}
	out := DiscordBotSettingsDTO{BotSettingsDTO: BotSettingsDTO{s.Revision, s.Settings}, UpdatedAt: isoPtr(s.UpdatedAt), UpdatedBy: s.UpdatedBy}
	report, at, err := q.BotReport(ctx)
	if report != nil {
		out.Current = &BotReportDTO{*report, isoMs(at)}
	}
	return out, err
}

func (c *Ctx) discordBotSettingsGet() error {
	var out DiscordBotSettingsDTO
	if err := c.S.db.ReadTx(c.Context(), func(q *store.Queries) error {
		if _, err := c.botSettingsOwner(q); err != nil {
			return err
		}
		var err error
		out, err = discordBotSettings(c.Context(), q)
		return err
	}); err != nil {
		return err
	}
	writeJSON(c.W, 200, out)
	return nil
}

// discordBotSettingsPut replaces all the settings. The bot checks them in Discord; here only their form counts.
func (c *Ctx) discordBotSettingsPut() error {
	if _, err := c.botSettingsOwner(c.S.db.Read()); err != nil {
		return err
	}
	var seen int64
	var next store.BotSettings
	if err := c.jsonBody(func(r *validate.Reader) {
		seen = r.Int("revision", validate.I{Req: true, Min: validate.Lo(0)}).V
		if !r.Has("settings") {
			r.Issues.Add("settings", "Invalid input: expected object, received undefined")
			return
		}
		sub := validate.FromJSON(r.Raw("settings"))
		if sub.Issues.Any() {
			r.Issues.Add("settings", "Invalid input: expected object")
			return
		}
		sub.Issues = r.Issues
		next = readBotFields(sub)
		differentRoles(sub, next)
	}); err != nil {
		return err
	}
	ctx := c.Context()
	var out DiscordBotSettingsDTO
	if err := c.S.db.Write(ctx, func(q *store.Queries) error {
		user, err := c.botSettingsOwner(q)
		if err != nil {
			return err
		}
		before, err := q.BotSettings(ctx)
		if err != nil {
			return err
		}
		if before.Revision != seen {
			return conflict("These settings were changed while you were editing them. Load the new ones and make your change again.")
		}
		if !reflect.DeepEqual(before.Settings, next) {
			if err := q.SaveBotSettings(ctx, before.Revision+1, next, user.ID, c.S.nowMs()); err != nil {
				return err
			}
			if err := c.audit(ctx, q, "discord_bot_settings.updated", "discord_bot_settings", "1",
				BotSettingsDTO{before.Revision, before.Settings}, BotSettingsDTO{before.Revision + 1, next}); err != nil {
				return err
			}
		}
		out, err = discordBotSettings(ctx, q)
		return err
	}); err != nil {
		return err
	}
	writeJSON(c.W, 200, out)
	return nil
}

// readBotFields reads the fields that are set. Missing and null both mean: the value from the bot's setup.
func readBotFields(r *validate.Reader) store.BotSettings {
	id := func(key string) *string {
		f := r.Str(key, validate.S{Null: true})
		if !f.Set || f.Null {
			return nil
		}
		if !isSnowflake(f.V) {
			r.Issues.Add(key, "Discord IDs are 17–20 digits")
		}
		return &f.V
	}
	list := func(key string) *[]string {
		if !r.Has(key) || string(r.Raw(key)) == "null" {
			return nil
		}
		ids := r.Strings(key, false, 0, botListMax, nil, 0)
		for i, v := range ids {
			if !isSnowflake(v) {
				r.Issues.Add(key, "Discord IDs are 17–20 digits")
				break
			}
			if slices.Contains(ids[:i], v) {
				r.Issues.Add(key, fmt.Sprintf("%s is in the list twice", v))
				break
			}
		}
		if ids == nil {
			ids = []string{}
		}
		return &ids
	}
	s := store.BotSettings{
		MemberRoleID: id("memberRoleId"), BuilderRoleID: id("builderRoleId"), MentorRoleID: id("mentorRoleId"), OfficerRoleID: id("officerRoleId"),
		OfficerChannelID: id("officerChannelId"), OfficerChannelViewerIDs: list("officerChannelViewerIds"), MentionChannelIDs: list("mentionChannelIds"),
	}
	if r.Has("practiceMode") && string(r.Raw("practiceMode")) != "null" {
		on := r.BoolField("practiceMode").V
		s.PracticeMode = &on
	}
	return s
}

func differentRoles(r *validate.Reader, s store.BotSettings) {
	roles := map[string]bool{}
	for _, role := range []struct {
		key string
		id  *string
	}{{"memberRoleId", s.MemberRoleID}, {"builderRoleId", s.BuilderRoleID}, {"mentorRoleId", s.MentorRoleID}, {"officerRoleId", s.OfficerRoleID}} {
		if role.id == nil {
			continue
		}
		if roles[*role.id] {
			r.Issues.Add(role.key, "Each role needs a different ID")
		}
		roles[*role.id] = true
	}
}

// isSnowflake: a Discord ID is 17 to 20 digits, above 0, and fits in 64 bits.
func isSnowflake(v string) bool {
	n, err := strconv.ParseUint(v, 10, 64)
	return err == nil && n > 0 && validate.IsDiscordID(v)
}
