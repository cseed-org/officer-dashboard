package api

import (
	"testing"
)

// The site's table of Discord accounts (0007_member_discord.sql) under Remove, Undo, Delete and a merge.
// This file only looks at D1, so it also runs on releases from before the dashboard read the table.

const (
	keptAccount  = "100000000000000061" // JavaScript would round these
	extraAccount = "100000000000000063"
)

// discordLab has two members to merge; the ones named have a Discord account.
func discordLab(t *testing.T, linked ...string) *mergeLab {
	t.Helper()
	l := newMergeLab(t, siteKinds[2])
	for _, id := range linked {
		discord, name := keptAccount, "rowan"
		if id == extraID {
			discord, name = extraAccount, "rowan.alt"
		}
		l.d1.exec(`INSERT INTO Member_discord VALUES(?,?,?)`, discord, id, name)
	}
	return l
}

func TestSiteDiscordThroughRemoveUndoAndDelete(t *testing.T) {
	t.Parallel()
	l := discordLab(t, keptID, extraID)
	before := l.d1.dump()
	l.mustOK(l.post("/api/members/"+keptID+"/remove", map[string]any{}, l.owner()))
	if l.d1.count(`SELECT count(*) FROM Member_discord WHERE discord_id=?`, keptAccount) != 0 || l.d1.count(`SELECT count(*) FROM Member_discord`) != 1 {
		t.Fatalf("removed, D1 has\n%s", l.d1.dump())
	}
	l.mustOK(l.post("/api/members/"+keptID+"/restore", map[string]any{}, l.owner()))
	if got := l.d1.dump(); got != before {
		t.Fatalf("put back, D1 has\n%s\nwant\n%s", got, before)
	}
	l.mustOK(l.deleteMember(keptID, rowanVale, l.owner()))
	if l.d1.count(`SELECT count(*) FROM Member_discord WHERE discord_id=?`, keptAccount) != 0 || l.d1.count(`SELECT count(*) FROM Member_discord WHERE person_id=?`, extraID) != 1 {
		t.Fatalf("deleted, D1 has\n%s", l.d1.dump())
	}
}

func TestSiteDiscordThroughAMergeAndItsUndo(t *testing.T) {
	t.Parallel()
	for name, linked := range map[string][]string{"neither linked": {}, "the kept one linked": {keptID}, "the extra one linked": {extraID}, "both linked": {keptID, extraID}} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			l := discordLab(t, linked...)
			before := l.d1.dump()
			if err := l.merge(); err != nil {
				t.Fatal(err)
			}
			if l.d1.count(`SELECT count(*) FROM Member_discord WHERE person_id=?`, keptID) != len(linked) || l.d1.person(extraID) != 0 {
				t.Fatalf("merged, D1 has\n%s", l.d1.dump())
			}
			if err := l.undo(); err != nil {
				t.Fatal(err)
			}
			if got := l.d1.dump(); got != before {
				t.Fatalf("undone, D1 has\n%s\nwant\n%s", got, before)
			}
		})
	}
}
