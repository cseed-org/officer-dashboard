package cfprovision

import (
	"context"
	"errors"
	"sync"
)

// MemorySink is a SecretSink in memory. FailStore makes Store fail for the
// named secret (after the secret was handed to it, as a full disk would).
type MemorySink struct {
	mu        sync.Mutex
	secrets   map[SecretName]Secret
	FailStore map[SecretName]error
}

// ErrSinkFull is a ready-made failure for FailStore.
var ErrSinkFull = errors.New("no space left on device")

func (m *MemorySink) Store(_ context.Context, s Secret) error {
	m.mu.Lock()
	defer m.mu.Unlock()
	if err := m.FailStore[s.Name]; err != nil {
		return err
	}
	if m.secrets == nil {
		m.secrets = map[SecretName]Secret{}
	}
	m.secrets[s.Name] = s
	return nil
}

func (m *MemorySink) Has(_ context.Context, name SecretName) (bool, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	_, ok := m.secrets[name]
	return ok, nil
}

func (m *MemorySink) Load(_ context.Context, name SecretName) (string, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	s, ok := m.secrets[name]
	if !ok {
		return "", ErrNotKept
	}
	return s.Value, nil
}

// Get returns a stored secret.
func (m *MemorySink) Get(name SecretName) (Secret, bool) {
	m.mu.Lock()
	defer m.mu.Unlock()
	s, ok := m.secrets[name]
	return s, ok
}
