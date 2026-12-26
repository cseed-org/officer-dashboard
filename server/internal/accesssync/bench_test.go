package accesssync

import (
	"fmt"
	"testing"
)

// BenchmarkUnchangedPass is a pass that finds the Cloudflare group as it should be. The
// officers are an assumption. The read of the group goes to
// a local fake, so a real pass takes longer by the time Cloudflare needs.
func BenchmarkUnchangedPass(b *testing.B) {
	for _, size := range []struct {
		name     string
		officers int
	}{{"low", 20}, {"high", 40}, {"growth", 80}} {
		b.Run(size.name, func(b *testing.B) {
			e := newEnv(b)
			for i := range size.officers {
				id := fmt.Sprintf("bench-%03d", i)
				e.exec(`INSERT INTO users(id,discord_id,name,role,is_owner,active,access_email) VALUES(?1,?1,?1,'officer',0,1,?1||'@example.org')`, id)
			}
			e.started(five)
			b.ReportAllocs()
			for b.Loop() {
				if err := e.pass(); err != nil {
					b.Fatal(err)
				}
			}
		})
	}
}
