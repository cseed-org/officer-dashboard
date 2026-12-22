package api

import (
	"net/http/httptest"
	"testing"
)

func BenchmarkAgentJobs(b *testing.B) {
	e := newEnv(b)
	req := budgetAgentRequest(e)
	b.ReportAllocs()
	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		rec := httptest.NewRecorder()
		e.h.ServeHTTP(rec, req)
		if rec.Code != 200 {
			b.Fatalf("%d %s", rec.Code, rec.Body.String())
		}
	}
}
