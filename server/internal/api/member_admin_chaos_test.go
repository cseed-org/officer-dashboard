package api

import (
	"context"
	"encoding/json"
	"fmt"
	"io"
	"math/rand"
	"net/http"
	"strings"
	"sync"
	"testing"
	"time"
)

// Random runs of officers, syncs and failing D1 calls: dropped, answered but lost, run late (up to
// a quarter of an hour), half done, or refused. At every moment each original row is in D1 or in a
// saved copy, unless a Delete said it worked; and no answer is wrong about D1. Every other seed
// only has late writes between Remove and Undo, which is where the rare losses were. Each seed runs
// with the two membership tables alone, and with the tables around them (linkTables).
func TestMemberRandomFailuresLoseNothing(t *testing.T) {
	t.Parallel()
	seeds := 60
	if testing.Short() {
		seeds = 10
	}
	for seed := 0; seed < seeds; seed++ {
		t.Run(fmt.Sprint(seed), func(t *testing.T) { memberChaos(t, rand.New(rand.NewSource(int64(seed))), seed%2 == 1, false) })
		t.Run(fmt.Sprintf("%d linked", seed), func(t *testing.T) { memberChaos(t, rand.New(rand.NewSource(int64(seed))), seed%2 == 1, true) })
	}
}

func memberChaos(t *testing.T, rng *rand.Rand, onlyLate, linked bool) {
	ops := []string{"remove", "remove", "remove", "restore", "restore", "restore", "delete", "sync", "sync", "wait", "flush", "again"}
	if onlyLate {
		ops = []string{"remove", "remove", "restore", "restore", "sync", "flush"}
	}
	e := newEnv(t)
	d1 := withD1(t, e)
	if linked {
		d1.linkTables()
		d1.atomic = rng.Intn(2) == 0
	}
	p := proxyD1(t, e, d1)
	owner := e.owner()
	pending, trace := []string{}, []string{}
	deleted, again := false, false
	var mu sync.Mutex // guards rng, pending and trace: the test holds it except while it sends a request
	flush := func() {
		for _, b := range pending {
			d1.later(b)
		}
		pending = nil
	}
	p.on(func(w http.ResponseWriter, body string, pass func()) bool {
		mu.Lock()
		defer mu.Unlock()
		write, limit := strings.Contains(body, "DELETE FROM") || strings.Contains(body, "INSERT INTO"), 12
		if onlyLate {
			limit = 0
		}
		if write {
			limit = 50
		}
		if rng.Intn(100) >= limit {
			return false
		}
		how := []string{"dropped", "refused"}[rng.Intn(2)]
		if write {
			how = []string{"dropped", "lost", "late", "half", "refused"}[rng.Intn(5)]
		}
		if onlyLate {
			how = "late"
		}
		trace = append(trace, how)
		switch how {
		case "lost":
			d1.later(body)
		case "late":
			pending = append(pending, body)
		case "half":
			var b struct{ Batch []json.RawMessage }
			_ = json.Unmarshal([]byte(body), &b)
			if len(b.Batch) > 1 {
				some, _ := json.Marshal(map[string]any{"batch": b.Batch[:1+rng.Intn(len(b.Batch)-1)]})
				d1.later(string(some))
			}
		}
		if how != "half" && how != "refused" {
			panic(http.ErrAbortHandler)
		}
		w.WriteHeader(429)
		_, _ = io.WriteString(w, `{"success":false,"errors":[{"message":"busy"}]}`)
		return true
	})
	check := func() {
		t.Helper()
		if deleted {
			return
		}
		copies := savedCopies(e)
		for _, id := range []string{"s1", "s2"} {
			if d1.count(`SELECT count(*) FROM Membership_submissions WHERE submission_id='`+id+`'`) == 0 && !strings.Contains(copies, `"`+id+`"`) {
				t.Fatalf("lost %s: %s", id, strings.Join(trace, " "))
			}
		}
		if linked {
			for _, row := range [][2]string{{"Alt_contacts WHERE contact", "priya.alt@mail.example"}, {"Alt_contacts WHERE contact", "priya.old@mail.example"}, {"Address_changes WHERE change_id", "c1"}} {
				if d1.count(`SELECT count(*) FROM `+row[0]+`=?`, row[1]) == 0 && !strings.Contains(copies, `"`+row[1]+`"`) {
					t.Fatalf("lost %s: %s", row[1], strings.Join(trace, " "))
				}
			}
		}
		if !again && d1.person("m-priya") == 0 && !strings.Contains(copies, "priya@uw.example") {
			t.Fatalf("lost the person: %s", strings.Join(trace, " "))
		}
	}
	mu.Lock()
	for step := 0; step < 10 && !deleted; step++ {
		op := ops[rng.Intn(len(ops))]
		trace = append(trace, op)
		switch op {
		case "remove", "restore", "delete":
			body := map[string]any{"confirmName": "Priya Member", "registeredAgain": rng.Intn(2) == 0}
			mu.Unlock()
			r := e.post("/api/members/m-priya/"+op, body, owner)
			mu.Lock()
			trace = append(trace, fmt.Sprint(r.Status))
			if r.Status == 200 && (op == "restore") != (d1.person("m-priya") == 1) {
				t.Fatalf("%s said it worked and D1 disagrees: %s", op, strings.Join(trace, " "))
			}
			deleted = op == "delete" && r.Status == 200
			if linked && deleted && d1.linked("m-priya") != 0 {
				t.Fatalf("Delete left linked rows: %s", strings.Join(trace, " "))
			}
		case "sync":
			mu.Unlock()
			_ = e.srv.cfg.Cloudflare.Run(context.Background(), nil)
			mu.Lock()
		case "wait":
			flush()
			e.clock = e.clock.Add(16 * time.Minute)
		case "flush":
			flush()
		case "again":
			if d1.person("m-priya") == 0 {
				d1.exec(priyaAgain)
				again = true
			}
		}
		check()
	}
	flush()
	check()
	mu.Unlock()
}
