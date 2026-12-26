package setup

import (
	"context"
	"errors"
	"io"
	"os"
	"path/filepath"
	"testing"

	"officerdashboard/internal/setup/cfapi"
	"officerdashboard/internal/setup/cffake"
)

// BenchmarkDryRun is `dashboard setup --dry-run` against the fake accounts of the tests, HTTP
// included.
func BenchmarkDryRun(b *testing.B) {
	for name, routes := range map[string]map[string]cffake.Response{"fresh": cffake.Fresh(), "complete": cffake.Complete(), "live": cffake.Live()} {
		b.Run(name, func(b *testing.B) {
			srv := cffake.Start(routes)
			defer srv.Close()
			tokenFile := filepath.Join(b.TempDir(), "token")
			if err := os.WriteFile(tokenFile, []byte(token+"\n"), 0o600); err != nil {
				b.Fatal(err)
			}
			env := map[string]string{"APP_URL": "https://" + cffake.Host, TokenFileEnv: tokenFile}
			b.ReportAllocs()
			b.ResetTimer()
			for i := 0; i < b.N; i++ {
				if code := Run(context.Background(), []string{"--dry-run"}, Deps{
					Getenv: func(k string) string { return env[k] }, Stdout: io.Discard, Stderr: io.Discard, ReadFile: os.ReadFile,
					IsTerminal:   func(int) bool { return false },
					ReadPassword: func(int) ([]byte, error) { return nil, errors.New("no terminal") },
					NewReader:    func(tok string) cfapi.Reader { return cfapi.New(tok, cfapi.WithBaseURL(srv.URL), cfapi.WithRetry()) },
				}); code != 0 {
					b.Fatal(code)
				}
			}
		})
	}
}
