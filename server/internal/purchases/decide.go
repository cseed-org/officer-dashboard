package purchases

// Request is what the rules read of a purchase request.
type Request struct {
	Type, Status, RequesterID string
	TotalCents                int64 // the approved estimate
}

// Officer is who wants to make a move.
type Officer struct {
	ID       string
	Approver bool // holds Approve purchases
	Owner    bool
	// FiledByToken: a service token they created also created or submitted the request.
	FiledByToken bool
}

// Refusal is why an officer may not make a move.
type Refusal int

const (
	Allowed Refusal = iota
	NotRequester
	NotApprover
	OwnApproval // approving their own request, or sending it back to approved
	NoSuchMove  // the lifecycle has no such move from this status
	OwnPayout   // settling or closing their own request
	TokenFiled  // either of these, for a request filed by a service token they created
)

// Decision is the answer to one move.
type Decision struct {
	Refusal Refusal
	// MaxCents is the most they may record as the actual total. It is nil for an owner, who has
	// no ceiling, and for a move that settles nothing.
	MaxCents *int64
}

// Decide says whether an officer may move a request to a status. The dashboard offers the moves
// it allows and the API accepts no others. When several rules refuse, the first one here is the
// one the officer is told.
func Decide(r Request, o Officer, to string, tol Tolerance) Decision {
	own := o.ID == r.RequesterID
	switch {
	case to == "submitted" && !own:
		return Decision{Refusal: NotRequester}
	case to != "submitted" && !o.Approver:
		return Decision{Refusal: NotApprover}
	case to == "approved" && own:
		return Decision{Refusal: OwnApproval}
	case to == "approved" && o.FiledByToken:
		return Decision{Refusal: TokenFiled}
	case !CanTransition(r.Type, r.Status, to):
		return Decision{Refusal: NoSuchMove}
	case paysOut(to) && own:
		return Decision{Refusal: OwnPayout}
	case paysOut(to) && o.FiledByToken:
		return Decision{Refusal: TokenFiled}
	case Settles(to) && !o.Owner:
		ceiling := MaxAgentSettlementCents(r.TotalCents, tol)
		return Decision{MaxCents: &ceiling}
	}
	return Decision{}
}

// Settles reports whether moving to `to` records what was actually paid.
func Settles(to string) bool { return to == "fulfilled" || to == "reimbursed" }

// paysOut reports whether moving to `to` books or pays out money: settling, or closing (which
// pays a reimbursement). The requester never makes these moves on their own request, whatever
// their permissions, and neither does the creator of a service token that filed it.
func paysOut(to string) bool { return Settles(to) || to == "closed" }
