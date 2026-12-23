# Accounting model and operating rules

**CPA review is required before keeping real books or preparing filings.** Confirm the chart mappings, fiscal year,
restricted gift terms, in-kind valuation, capitalization, revenue recognition and allocation policy. The reports are
preparatory rollups, not a Form 990 or a Washington return.

The code is in `server/internal/accounting/`. Request state, ledger entries and audit rows commit in one transaction.

## The ledger

- Amounts are integer cents.
- An entry needs an open fiscal period that matches its date, at least two one-sided lines that balance, active accounts
  and funds, and a functional class on expense lines.
- Posted entries and lines never change; SQL triggers enforce it. **The dashboard has no way to post a correction yet.**
  The engine can build a reversing entry, dated in an open period, but no screen, endpoint or command calls it.
- Under **Requests & Finance → Fiscal periods**, **Close** a month, then **Lock** it. A period goes open →
  closed → locked, or through the API straight to locked, and never reopens. It can close only after its last day.
  Closing only stops posting. It is not a year-end close: trial balances keep prior-year revenue and expense until
  closing entries are prepared.
- Fiscal years run July–June (FY2027 ends June 2027). **Create the next open periods before the current year ends**;
  creating and closing them needs **Approve purchases**.
- Manual journal entries and contributions have no screen or endpoint; only Go code can post them.

Accounts map to Form 990 Part VIII (revenue), IX (expense) and X (position). The functional expense report splits program,
management and general, and fundraising.

## Restricted funds

- Revenue takes the donor restriction of its fund, except program service revenue (Part VIII line 2), which is always
  without donor restrictions. So are expenses. A net-asset account with a restriction of its own (3000, 3100) keeps that
  one in any fund.
- Settling a purchase from a restricted fund also posts Dr 3100 / Cr 3000 in that fund, releasing the actual cost. It is
  refused when it would release more restricted money than the fund has from entries dated up to today, or when today is
  outside the fund's start and end dates.
- **An approval states that the purchase meets the grant's purpose.** The dashboard can't read donor agreements. Gifts
  restricted by time or by another condition need CPA review before they are spent.
- Fund balances show releases as information, not as a further deduction from the ending balance.

## Purchases

- Approval records a commitment, not an expense. Approved and fulfilling requests count as commitments, except in a
  fiscal year that hasn't started. Settling a $100 estimate at $95 posts $95 and releases all $100.
- A club purchase credits checking (1000) when settled; closing it only archives it.
- A reimbursement credits reimbursements payable (2100). **Closing a reimbursement confirms it has been paid** and posts
  Dr 2100 / Cr 1000.
- A purchase that cost nothing keeps its history and posts no entry.
- Receipts of a settled request link to its expense entry, also when added later. Files added to a club purchase before
  its approval are quotes and don't link. A closed, denied or cancelled request takes no uploads, so a receipt that was
  never linked stays that way.
- Deleting a draft keeps its attachments' details in the audit log, and the stored files.

## Contributions

The engine checks that a contribution uses one fund and that its journal total and revenue equal the gift, tracks
in-kind descriptions, and works out the flags for donor acknowledgment and quid-pro-quo disclosure from the [IRS
substantiation
guidance](https://www.irs.gov/charities-non-profits/charitable-organizations/charitable-organizations-substantiation-and-disclosure-requirements).
