package accounting

import (
	"crypto/sha256"
	"encoding/json"
	"fmt"
	"math/rand"
	"testing"
)

func TestReportOutputUnchangedByGrouping(t *testing.T) {
	h := sha256.New()
	n := 0
	for seed := int64(0); seed < 200; seed++ {
		r := rand.New(rand.NewSource(seed))
		d := baseData()
		d.Accounts = append(d.Accounts, acct("liab", "2000", "Payable", "liability", nil, nil, nil), acct("exp2", "5200", "=Food", "expense", nil, nil, nil), acct("rev2", "4100", "Dues", "revenue", ptr("VIII"), ptr("2a"), nil))
		ids := []string{"cash", "net", "rev", "exp", "netr", "liab", "exp2", "rev2", "ghost"}
		funds := []string{"g", "r"}
		src := []string{"manual", "contribution", "release", "opening_balance", "reversal", "purchase_request"}
		cls := []string{"", "program", "mgmt_general", "fundraising"}
		for i := 0; i < 300; i++ {
			l := ReportLine{AccountID: ids[r.Intn(9)], FundID: funds[r.Intn(2)], EntryDate: fmt.Sprintf("2026-%02d-%02d", 5+r.Intn(7), 1+r.Intn(28)), Source: src[r.Intn(6)], FunctionalClass: cls[r.Intn(4)], DebitCents: r.Int63n(9999), CreditCents: r.Int63n(9999)}
			if l.Source == "reversal" {
				l.ReversesSource = src[r.Intn(4)]
			}
			d.Lines = append(d.Lines, l)
		}
		d.Budgets = append(d.Budgets, Budget{AccountID: "exp2", FundID: ptr("g"), FiscalYear: 2027, AmountCents: 900}, Budget{AccountID: "exp2", FiscalYear: 2026, AmountCents: 1})
		for i := 0; i < 10; i++ {
			d.Commitments = append(d.Commitments, Commitment{[]string{"exp", "exp2"}[r.Intn(2)], funds[r.Intn(2)], r.Int63n(500), "2026-08-01"})
		}
		for _, fund := range []string{"", "g", "r"} {
			for _, asOf := range []string{"2026-07-15", "2026-10-31"} {
				for _, name := range []string{"trial-balance", "statement-of-activities", "statement-of-financial-position", "statement-of-functional-expenses", "budget-vs-actual", "fund-balances", "form-990"} {
					rep, err := Make(name, d, Query{FiscalYear: 2027, AsOf: asOf, FundID: fund, GeneratedAt: "x"})
					if err != nil {
						t.Fatal(err)
					}
					b, _ := json.Marshal(rep)
					h.Write(b)
					h.Write([]byte(CSV(rep)))
					n++
				}
			}
		}
	}
	if got := fmt.Sprintf("%x", h.Sum(nil)); n != 8400 || got != "f1d066de540e6e432aeff093cd984d3874b72731384e628f47cbb788c15cda1b" {
		t.Fatalf("%d reports, digest %s", n, got)
	}
}
