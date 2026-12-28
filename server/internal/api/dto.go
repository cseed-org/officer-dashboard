package api

import (
	"encoding/json"
	"time"

	"officerdashboard/internal/accounting"
	"officerdashboard/internal/luma"
	"officerdashboard/internal/lumasync"
	"officerdashboard/internal/store"
)

// JSON shapes of src/core/contracts.ts. Field order follows the contract; nullable fields
// are pointers so null (not absent) goes on the wire.

type UserSummary struct {
	ID        string  `json:"id"`
	Name      string  `json:"name"`
	AvatarURL *string `json:"avatarUrl"`
}

type CurrentUser struct {
	UserSummary
	IsOwner   bool    `json:"isOwner"`
	DiscordID string  `json:"discordId"`
	Role      string  `json:"role"`
	Title     *string `json:"title"`
}

type EventCounts struct {
	Registered           int      `json:"registered"`
	CheckedIn            int      `json:"checkedIn"`
	Reflections          int      `json:"reflections"`
	MatchedReflections   int      `json:"matchedReflections"`
	UnmatchedReflections int      `json:"unmatchedReflections"`
	CheckInRate          *float64 `json:"checkInRate"`
	ReflectionRate       *float64 `json:"reflectionRate"`
}

type EventListItem struct {
	TentativeFrom *string       `json:"tentativeFrom"`
	TentativeTo   *string       `json:"tentativeTo"`
	ID            string        `json:"id"`
	LumaID        *string       `json:"lumaId"`
	Name          string        `json:"name"`
	StartsAt      string        `json:"startsAt"`
	EndsAt        *string       `json:"endsAt"`
	Location      *string       `json:"location"`
	Host          *UserSummary  `json:"host"`
	HostSubteam   *SubteamBrief `json:"hostSubteam"`
	Status        string        `json:"status"`
	Capacity      *int64        `json:"capacity"`
	LumaURL       *string       `json:"lumaUrl"`
	CoverURL      *string       `json:"coverUrl"`
	Metrics       EventCounts   `json:"metrics"`
	DesignNeed    string        `json:"designNeed"`

	// HostTeams and HostOfficers are every host, in the order picked; the lead (Host) comes first.
	HostTeams    []SubteamBrief `json:"hostTeams"`
	HostOfficers []UserSummary  `json:"hostOfficers"`
}

// RatedEvent is an event and its check-in rate.
type RatedEvent struct {
	Name string  `json:"name"`
	Rate float64 `json:"rate"`
}

// bestAndLow are the events with the highest and the lowest check-in rate; nil when none has a rate.
func bestAndLow(events []EventListItem) (best, low *RatedEvent) {
	for _, e := range events {
		r := e.Metrics.CheckInRate
		if r == nil {
			continue
		}
		if best == nil || *r > best.Rate {
			best = &RatedEvent{e.Name, *r}
		}
		if low == nil || *r < low.Rate {
			low = &RatedEvent{e.Name, *r}
		}
	}
	return best, low
}

type SubteamBrief struct {
	ID   string `json:"id"`
	Name string `json:"name"`
}

type NotionLink struct {
	URL *string `json:"url"`
	// Placeholder is true while the NotionSync stub is in use (no page exists).
	Placeholder bool `json:"placeholder"`
}

type EventDetail struct {
	EventListItem
	URL *string `json:"url"`
	// Description is the officers' notes. LumaDescription is the public text on Luma.
	Description     *string    `json:"description"`
	LumaDescription *string    `json:"lumaDescription"`
	Notion          NotionLink `json:"notion"`
	UpdatedAt       string     `json:"updatedAt"`
	// HostProfiles are the host officers with their role and teams, for the event page.
	HostProfiles []HostProfile `json:"hostProfiles"`
	// Luma is the event's Luma block: the plan, its link, and the status last read.
	Luma *lumasync.View `json:"luma"`
}

type HostProfile struct {
	UserSummary
	Title *string  `json:"title"`
	Teams []string `json:"teams"`
	Lead  bool     `json:"lead"`
}

type AccountBrief = accounting.AccountBrief
type FundBrief = accounting.FundBrief

type RequestListItem struct {
	ID             string       `json:"id"`
	Number         string       `json:"number"`
	Title          string       `json:"title"`
	Vendor         string       `json:"vendor"`
	Type           string       `json:"type"`
	Status         string       `json:"status"`
	TotalCents     int64        `json:"totalCents"`
	Requester      UserSummary  `json:"requester"`
	ExpenseAccount AccountBrief `json:"expenseAccount"`
	Fund           FundBrief    `json:"fund"`
	EventID        *string      `json:"eventId"`
	SubmittedAt    *string      `json:"submittedAt"`
	UpdatedAt      string       `json:"updatedAt"`
	// NeededBy is the optional date-only (YYYY-MM-DD) purchase deadline.
	NeededBy *string `json:"neededBy"`
}

type ApprovalDTO struct {
	ID        string      `json:"id"`
	Director  UserSummary `json:"director"`
	Decision  string      `json:"decision"`
	Comment   *string     `json:"comment"`
	CreatedAt string      `json:"createdAt"`
}

type AttachmentDTO struct {
	ID         string      `json:"id"`
	Kind       string      `json:"kind"`
	Filename   string      `json:"filename"`
	MimeType   string      `json:"mimeType"`
	SizeBytes  int64       `json:"sizeBytes"`
	Storage    string      `json:"storage"`
	URL        *string     `json:"url"`
	UploadedBy UserSummary `json:"uploadedBy"`
	CreatedAt  string      `json:"createdAt"`
}

type SettlementHold struct {
	AttemptedCents int64  `json:"attemptedCents"`
	ApprovedCents  int64  `json:"approvedCents"`
	Reason         string `json:"reason"`
	HeldAt         string `json:"heldAt"`
}

type EventRef struct {
	ID   string `json:"id"`
	Name string `json:"name"`
}

// RequestCore is a request detail without the per-viewer fields; agent jobs embed it.
type RequestCore struct {
	RequestListItem
	ItemURL          *string         `json:"itemUrl"`
	Quantity         int64           `json:"quantity"`
	UnitCostCents    int64           `json:"unitCostCents"`
	TaxShipCents     int64           `json:"taxShipCents"`
	ActualTotalCents *int64          `json:"actualTotalCents"`
	FunctionalClass  string          `json:"functionalClass"`
	Justification    string          `json:"justification"`
	Event            *EventRef       `json:"event"`
	DecidedAt        *string         `json:"decidedAt"`
	CreatedAt        string          `json:"createdAt"`
	Approvals        []ApprovalDTO   `json:"approvals"`
	Attachments      []AttachmentDTO `json:"attachments"`
	JournalEntryIDs  []string        `json:"journalEntryIds"`
	SettlementHold   *SettlementHold `json:"settlementHold"`
}

// RequestDetail adds what the current viewer may do.
type RequestDetail struct {
	RequestCore
	AllowedTransitions []string `json:"allowedTransitions"`
	CanEdit            bool     `json:"canEdit"`
	// MaxSettlementCents caps the actual total this viewer may record when settling; null
	// when they cannot settle or are uncapped (owners).
	MaxSettlementCents *int64 `json:"maxSettlementCents"`
	// OtherApproverNeeded: this viewer may approve purchases, but a service token they created filed
	// the request, so the next step is another approver's.
	OtherApproverNeeded bool `json:"otherApproverNeeded"`
}

type FulfillmentJob struct {
	ID        string      `json:"id"`
	Status    string      `json:"status"`
	Attempts  int         `json:"attempts"`
	Request   RequestCore `json:"request"`
	CreatedAt string      `json:"createdAt"`
	ClaimedAt *string     `json:"claimedAt"`
}

type AdminUser struct {
	CurrentUser
	Email *string `json:"email"`
	// The person's school and personal email, and whether the personal one is used for
	// sign-in. AccessEmail is the result: the address their one-time code goes to. Read-only.
	// This DTO is served only on /api/admin/users.
	SchoolEmail      *string `json:"schoolEmail"`
	PersonalEmail    *string `json:"personalEmail"`
	UsePersonalEmail bool    `json:"usePersonalEmail"`
	AccessEmail      *string `json:"accessEmail"`
	Active           bool    `json:"active"`
	// Former: made a former officer. Only in the list, and never for an agent.
	Former      bool    `json:"former,omitempty"`
	LastLoginAt *string `json:"lastLoginAt"`
	CreatedAt   string  `json:"createdAt"`
}

type ServiceTokenDTO struct {
	ID         string      `json:"id"`
	Name       string      `json:"name"`
	Prefix     string      `json:"prefix"`
	Scopes     []string    `json:"scopes"`
	CreatedBy  UserSummary `json:"createdBy"`
	CreatedAt  string      `json:"createdAt"`
	LastUsedAt *string     `json:"lastUsedAt"`
	ExpiresAt  *string     `json:"expiresAt"`
	RevokedAt  *string     `json:"revokedAt"`
}

type page[T any] struct {
	Items      []T     `json:"items"`
	NextCursor *string `json:"nextCursor"`
}

// isoMs renders epoch milliseconds like JS toISOString.
func isoMs(ms int64) string { return luma.ISO(time.UnixMilli(ms)) }

func isoPtr(ms *int64) *string {
	if ms == nil {
		return nil
	}
	s := isoMs(*ms)
	return &s
}

func strPtr(s string) *string { return &s }

func userSummary(u *store.User) UserSummary {
	return UserSummary{ID: u.ID, Name: u.Name, AvatarURL: u.AvatarURL}
}

func currentUser(u *store.User) CurrentUser {
	return CurrentUser{UserSummary: userSummary(u), DiscordID: u.DiscordID, Role: u.Role, IsOwner: u.IsOwner, Title: u.Title}
}

func adminUser(u *store.User) AdminUser {
	return AdminUser{CurrentUser: currentUser(u), Email: u.Email, SchoolEmail: u.SchoolEmail, PersonalEmail: u.PersonalEmail, UsePersonalEmail: u.AccessUsePersonal, AccessEmail: u.AccessEmail, Active: u.Active, LastLoginAt: isoPtr(u.LastLoginAt), CreatedAt: isoMs(int64(u.CreatedAt))}
}

func ratio(num, den int) *float64 {
	if den <= 0 {
		return nil
	}
	v := float64(num) / float64(den)
	return &v
}

func eventCounts(c *store.Counts) EventCounts {
	var z store.Counts
	if c == nil {
		c = &z
	}
	return EventCounts{
		Registered: c.Registered, CheckedIn: c.CheckedIn, Reflections: c.Reflect, MatchedReflections: c.Matched,
		UnmatchedReflections: c.Reflect - c.Matched,
		CheckInRate:          ratio(c.CheckedIn, c.Registered),
		ReflectionRate:       ratio(c.Matched, c.CheckedIn),
	}
}

// snapshot turns a value into the JSON stored in audit before/after images.
func snapshot(v any) *string {
	if v == nil {
		return nil
	}
	raw, err := json.Marshal(v)
	if err != nil {
		return nil
	}
	s := string(raw)
	return &s
}
