package api

import "testing"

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
