package main

import (
	"io"
	"log/slog"
	"os"
	"path/filepath"
	"testing"
)

// BenchmarkStartup is what `dashboard serve` does before it listens, on a database that has every
// migration. "empty" has no rows. BACKUP_BENCH_DIR adds the databases that BenchmarkBackup in
// cmd/dashboard-backup keeps there.
func BenchmarkStartup(b *testing.B) {
	empty := filepath.Join(b.TempDir(), "dashboard.db")
	paths := map[string]string{"empty": empty}
	if dir := os.Getenv("BACKUP_BENCH_DIR"); dir != "" {
		for _, size := range []string{"low", "high", "growth"} {
			paths[size] = filepath.Join(dir, size, "dashboard.db")
		}
	}
	db, err := openDB(empty)
	if err != nil {
		b.Fatal(err)
	}
	db.Close()
	log := slog.New(slog.NewTextHandler(io.Discard, nil))
	for _, size := range []string{"empty", "low", "high", "growth"} {
		path, ok := paths[size]
		if !ok {
			continue
		}
		b.Run(size+"/open", func(b *testing.B) {
			b.ReportAllocs()
			for i := 0; i < b.N; i++ {
				db, err := openDB(path)
				if err != nil {
					b.Fatal(err)
				}
				b.StopTimer()
				db.Close()
				b.StartTimer()
			}
		})
		b.Run(size+"/open+server", func(b *testing.B) {
			b.ReportAllocs()
			for i := 0; i < b.N; i++ {
				db, err := openDB(path)
				if err != nil {
					b.Fatal(err)
				}
				if _, err = buildServer(settings{DBPath: path, AppURL: "http://localhost:8090"}, db, log); err != nil {
					b.Fatal(err)
				}
				b.StopTimer()
				db.Close()
				b.StartTimer()
			}
		})
	}
}
