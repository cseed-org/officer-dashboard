package api

import (
	"strings"
	"testing"
)

func TestProgramWeekdayMustBeSent(t *testing.T) {
	e := newEnv(t)
	who := e.officer()
	p := map[string]any{"trackId": "buildspace", "name": "Weekly", "startTime": "10:00", "durationMin": 60, "startsOn": "2026-10-25", "endsOn": "2026-11-08"}
	expectStatus(t, "create without a weekday", e.post("/api/programs", p, who), 400)
	expectStatus(t, "create with a null weekday", e.post("/api/programs", with(p, "weekday", nil), who), 400)
	id := e.mustOK(e.post("/api/programs", with(p, "weekday", 0), who)).str("program", "id")
	expectStatus(t, "null weekday on an edit", e.do("PATCH", "/api/programs/"+id, map[string]any{"weekday": nil}, who), 400)
	e.mustOK(e.do("PATCH", "/api/programs/"+id, map[string]any{"name": "Renamed"}, who))
}

var weeklyProgram = map[string]any{"trackId": "buildspace", "name": "Weekly", "weekday": 0, "startTime": "10:00", "durationMin": 60, "startsOn": "2026-10-25", "endsOn": "2026-11-08"}

func TestProgramExceptionLimits(t *testing.T) {
	e := newEnv(t)
	who := e.officer()
	id := e.mustOK(e.post("/api/programs", weeklyProgram, who)).str("program", "id")
	path := "/api/programs/" + id + "/exceptions"
	move := map[string]any{"onDate": "2026-11-01", "kind": "move", "newStartsAt": "2026-11-02T23:00:00-08:00", "newEndsAt": "2026-11-03T01:00:00-08:00", "newLocation": "Hall"}
	expectStatus(t, "long location", e.post(path, with(move, "newLocation", strings.Repeat("x", 501)), who), 400)
	expectStatus(t, "over 24 hours", e.post(path, with(move, "newEndsAt", "2026-11-03T23:01:00-08:00"), who), 400)
	expectStatus(t, "unknown field", e.post(path, with(move, "location", "Hall"), who), 400)
	expectStatus(t, "overnight move", e.post(path, move, who), 200)
	expectStatus(t, "skip", e.post(path, with(move, "kind", "skip"), who), 200)
	if e.scalar(`SELECT count(*) FROM program_exceptions WHERE program_id=? AND kind='skip' AND new_starts_at IS NULL AND new_ends_at IS NULL AND new_location IS NULL`, id) != int64(1) {
		t.Error("skip kept the fields of a move")
	}
	// A move stored before the limits does not block the program or its own undo.
	e.exec(`UPDATE program_exceptions SET kind='move', new_starts_at='2026-11-02T10:00:00Z', new_ends_at='2026-11-05T10:00:00Z', new_location=? WHERE program_id=?`, strings.Repeat("x", 600), id)
	expectStatus(t, "edit with an old move", e.do("PATCH", "/api/programs/"+id, map[string]any{"name": "Renamed"}, who), 200)
	expectStatus(t, "undo an old move", e.do("DELETE", path+"?onDate=2026-11-01", nil, who), 200)
}

func TestProgramStartTimeNeedsTwoDigitHour(t *testing.T) {
	e := newEnv(t)
	who := e.officer()
	expectStatus(t, "one-digit hour", e.post("/api/programs", with(weeklyProgram, "startTime", "9:05"), who), 400)
	id := e.mustOK(e.post("/api/programs", weeklyProgram, who)).str("program", "id")
	expectStatus(t, "one-digit hour on an edit", e.do("PATCH", "/api/programs/"+id, map[string]any{"startTime": "9:05"}, who), 400)
	// A time stored before this check is written in full by the next save.
	e.exec(`UPDATE programs SET start_time='9:05' WHERE id=?`, id)
	if got := e.mustOK(e.do("PATCH", "/api/programs/"+id, map[string]any{"name": "Renamed"}, who)).str("program", "startTime"); got != "09:05" {
		t.Errorf("start time %q", got)
	}
}

func TestProgramTrackIsChecked(t *testing.T) {
	e := newEnv(t)
	who := e.director()
	track := map[string]any{"key": "design-lab", "name": "Design lab", "hue": "teal"}
	for field, bad := range map[string]string{"name": "  ", "key": "A b", "hue": "zzz"} {
		expectStatus(t, field, e.post("/api/program-tracks", with(track, field, bad), who), 400)
	}
	r := e.post("/api/program-tracks", with(track, "key", " design-lab ", "name", " Design lab "), who)
	if r.str("track", "key") != "design-lab" || r.str("track", "name") != "Design lab" {
		t.Errorf("not trimmed: %s", r.Raw)
	}
	r = e.post("/api/program-tracks", track, who)
	if r.Status != 409 || !strings.Contains(r.str("error", "message"), "key") {
		t.Errorf("duplicate key: %d %s", r.Status, r.Raw)
	}
	expectStatus(t, "200 accented letters", e.post("/api/program-tracks", with(track, "key", "long", "name", strings.Repeat("é", 200)), who), 200)
	// A track stored before the checks still takes programs.
	e.exec(`INSERT INTO program_tracks VALUES('old','A b',' ','zzz')`)
	expectStatus(t, "program on an old track", e.post("/api/programs", with(weeklyProgram, "trackId", "old"), who), 200)
}

func TestProgramCreateAuditHasNoBefore(t *testing.T) {
	e := newEnv(t)
	who := e.officer()
	id := e.mustOK(e.post("/api/programs", weeklyProgram, who)).str("program", "id")
	e.mustOK(e.do("PATCH", "/api/programs/"+id, map[string]any{"name": "Renamed"}, who))
	const audits = `SELECT count(*) FROM audit_log WHERE action='program.saved' AND entity_id=? AND `
	if e.scalar(audits+`before_json IS NULL`, id) != int64(1) || e.scalar(audits+`before_json LIKE '%"Weekly"%'`, id) != int64(1) {
		t.Error("want one entry without a before state and one with the old name")
	}
}
