// Package mock provides an in-memory RouterOS transport for tests.
// It is not used in production.
package mock

import (
	"bytes"
	"context"
	"fmt"
	"io"
	"sync"

	"github.com/ashtik/ashtik-manager/internal/routeros"
)

// Mock is a programmable routeros.Transport.
type Mock struct {
	mu          sync.Mutex
	outputs     map[string]string
	errors      map[string]error
	files       map[string][]byte
	uploads     map[string][]byte
	executed    []string
	handler     func(command string, call int) (string, error)
	fingerprint string
	hostKeyText string
	closed      bool
	connectErr  error
}

// MockHostKey is a valid ed25519 public key used by the mock transport.
const MockHostKey = "ssh-ed25519 AAAAC3NzaC1lZDI1NTE5AAAAIPGTWiYEE5MNXHjMW+3yJRedLXwacbg0MieLbcV3EevI ashtik-mock@example"

// MockFingerprint is the SHA256 fingerprint of MockHostKey.
const MockFingerprint = "SHA256:lhi8iKLbAw38k4hmO4iVxkrUQEz4dKaR83JgmnS1xe8"

// New creates a mock transport with a fixed fingerprint.
func New() *Mock {
	return &Mock{
		outputs:     map[string]string{},
		errors:      map[string]error{},
		files:       map[string][]byte{},
		uploads:     map[string][]byte{},
		fingerprint: MockFingerprint,
		hostKeyText: MockHostKey,
	}
}

// SetOutput registers a successful command output.
func (m *Mock) SetOutput(command, out string) *Mock {
	m.mu.Lock()
	defer m.mu.Unlock()
	m.outputs[command] = out
	return m
}

// SetError registers a command failure.
func (m *Mock) SetError(command string, err error) *Mock {
	m.mu.Lock()
	defer m.mu.Unlock()
	m.errors[command] = err
	return m
}

// SetHandler installs a dynamic handler. It receives the command and the
// 1-based call count for that command.
func (m *Mock) SetHandler(fn func(command string, call int) (string, error)) *Mock {
	m.mu.Lock()
	defer m.mu.Unlock()
	m.handler = fn
	return m
}

// SetConnectError makes Connect fail.
func (m *Mock) SetConnectError(err error) *Mock {
	m.mu.Lock()
	defer m.mu.Unlock()
	m.connectErr = err
	return m
}

// AddFile makes a remote file available for download.
func (m *Mock) AddFile(name string, data []byte) *Mock {
	m.mu.Lock()
	defer m.mu.Unlock()
	m.files[name] = append([]byte(nil), data...)
	return m
}

// Uploaded returns an uploaded file.
func (m *Mock) Uploaded(name string) ([]byte, bool) {
	m.mu.Lock()
	defer m.mu.Unlock()
	data, ok := m.uploads[name]
	return data, ok
}

// Executed returns the commands executed so far.
func (m *Mock) Executed() []string {
	m.mu.Lock()
	defer m.mu.Unlock()
	out := make([]string, len(m.executed))
	copy(out, m.executed)
	return out
}

// Connect implements routeros.Transport.
func (m *Mock) Connect(ctx context.Context) error {
	if m.connectErr != nil {
		return m.connectErr
	}
	return ctx.Err()
}

// Exec implements routeros.Transport.
func (m *Mock) Exec(ctx context.Context, command string) (string, error) {
	if err := ctx.Err(); err != nil {
		return "", &routeros.Error{Kind: routeros.KindTimeout, Op: "mock", Message: "cancelled", Err: err}
	}
	m.mu.Lock()
	m.executed = append(m.executed, command)
	count := 0
	for _, c := range m.executed {
		if c == command {
			count++
		}
	}
	handler := m.handler
	err := m.errors[command]
	out, hasOut := m.outputs[command]
	m.mu.Unlock()

	if handler != nil {
		return handler(command, count)
	}
	if err != nil {
		return "", err
	}
	if !hasOut {
		return "", &routeros.Error{Kind: routeros.KindUnsupported, Op: "mock", Message: "command not mocked", Command: command}
	}
	return out, nil
}

// Download implements routeros.Transport.
func (m *Mock) Download(ctx context.Context, remoteName string, w io.Writer) (int64, error) {
	m.mu.Lock()
	data, ok := m.files[remoteName]
	m.mu.Unlock()
	if !ok {
		return 0, fmt.Errorf("mock: %w", routeros.ErrFileNotFound)
	}
	if err := ctx.Err(); err != nil {
		return 0, err
	}
	n, err := io.Copy(w, bytes.NewReader(data))
	return n, err
}

// Upload implements routeros.Transport.
func (m *Mock) Upload(ctx context.Context, remoteName string, r io.Reader, size int64) error {
	if err := ctx.Err(); err != nil {
		return err
	}
	data, err := io.ReadAll(r)
	if err != nil {
		return err
	}
	m.mu.Lock()
	defer m.mu.Unlock()
	m.uploads[remoteName] = data
	return nil
}

// Remove implements routeros.Transport.
func (m *Mock) Remove(ctx context.Context, names ...string) error {
	m.mu.Lock()
	defer m.mu.Unlock()
	for _, n := range names {
		delete(m.files, n)
	}
	return ctx.Err()
}

// Fingerprint implements routeros.Transport.
func (m *Mock) Fingerprint() string {
	m.mu.Lock()
	defer m.mu.Unlock()
	return m.fingerprint
}

// SetFingerprint changes the reported fingerprint.
func (m *Mock) SetFingerprint(fp string) {
	m.mu.Lock()
	defer m.mu.Unlock()
	m.fingerprint = fp
}

// HostKeyText implements routeros.Transport.
func (m *Mock) HostKeyText() string {
	m.mu.Lock()
	defer m.mu.Unlock()
	return m.hostKeyText
}

// SetHostKey changes the reported host key.
func (m *Mock) SetHostKey(text string) {
	m.mu.Lock()
	defer m.mu.Unlock()
	m.hostKeyText = text
}

// Close implements routeros.Transport.
func (m *Mock) Close() error {
	m.mu.Lock()
	defer m.mu.Unlock()
	m.closed = true
	return nil
}
