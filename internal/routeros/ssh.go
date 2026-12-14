package routeros

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"io"
	"net"
	"strings"
	"sync"
	"time"

	"github.com/pkg/sftp"
	"golang.org/x/crypto/ssh"
)

const (
	maxOutputBytes = 8 << 20 // 8 MiB safety limit for command output
	dialAttempts   = 1
)

// SSHTransport implements Transport over golang.org/x/crypto/ssh.
// One TCP connection is reused for many exec sessions within a poll.
type SSHTransport struct {
	cfg DeviceConn

	mu          sync.Mutex
	client      *ssh.Client
	socket      net.Conn
	fingerprint string
	hostKeyText string
	remoteAddr  string
}

// NewSSHTransport creates a transport; the connection is opened lazily.
func NewSSHTransport(cfg DeviceConn) (*SSHTransport, error) {
	if cfg.Host == "" {
		return nil, errors.New("device host is empty")
	}
	if cfg.Port == 0 {
		cfg.Port = 22
	}
	if cfg.Port < 1 || cfg.Port > 65535 {
		return nil, fmt.Errorf("invalid SSH port %d", cfg.Port)
	}
	if cfg.Username == "" || cfg.Password == "" {
		return nil, errors.New("SSH username and password are required")
	}
	if cfg.DialTimeout <= 0 {
		cfg.DialTimeout = 10
	}
	if cfg.CommandTimeout <= 0 {
		cfg.CommandTimeout = 15
	}
	return &SSHTransport{cfg: cfg, remoteAddr: net.JoinHostPort(cfg.Host, fmt.Sprint(cfg.Port))}, nil
}

// Connect opens the SSH connection and verifies the host key.
func (s *SSHTransport) Connect(ctx context.Context) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.connectLocked(ctx)
}

func (s *SSHTransport) connectLocked(ctx context.Context) error {
	if s.client != nil {
		return nil
	}

	var approved ssh.PublicKey
	if s.cfg.ApprovedKeyText != "" {
		key, _, _, _, err := ssh.ParseAuthorizedKey([]byte(s.cfg.ApprovedKeyText))
		if err != nil {
			return NewError(KindHostKey, "parse-approved-key", "stored host key is corrupted", err)
		}
		approved = key
	}

	var observed ssh.PublicKey
	hostKeyCallback := func(hostname string, remote net.Addr, key ssh.PublicKey) error {
		observed = key
		s.fingerprint = ssh.FingerprintSHA256(key)
		s.hostKeyText = strings.TrimSpace(string(ssh.MarshalAuthorizedKey(key)))
		if s.cfg.AllowUnknownKey {
			return nil
		}
		if approved == nil {
			return &Error{Kind: KindHostKey, Op: "host-key", Message: "SSH host key is not approved yet", Fingerprint: s.fingerprint}
		}
		if !bytes.Equal(key.Marshal(), approved.Marshal()) {
			return &Error{Kind: KindHostKey, Op: "host-key", Message: "SSH host key has changed", Fingerprint: s.fingerprint}
		}
		return nil
	}

	authMethods := []ssh.AuthMethod{
		ssh.Password(s.cfg.Password),
		ssh.KeyboardInteractive(func(name, instruction string, questions []string, echos []bool) ([]string, error) {
			answers := make([]string, len(questions))
			for i := range questions {
				answers[i] = s.cfg.Password
			}
			return answers, nil
		}),
	}

	config := &ssh.ClientConfig{
		User:            s.cfg.Username,
		Auth:            authMethods,
		HostKeyCallback: hostKeyCallback,
		Timeout:         time.Duration(s.cfg.DialTimeout) * time.Second,
	}

	dialer := net.Dialer{Timeout: time.Duration(s.cfg.DialTimeout) * time.Second}
	rawConn, err := dialer.DialContext(ctx, "tcp", s.remoteAddr)
	if err != nil {
		return classifyDialError(err)
	}

	deadline := time.Now().Add(time.Duration(s.cfg.DialTimeout) * time.Second)
	if d, ok := ctx.Deadline(); ok && d.Before(deadline) {
		deadline = d
	}
	_ = rawConn.SetDeadline(deadline)

	clientConn, chans, reqs, err := ssh.NewClientConn(rawConn, s.remoteAddr, config)
	if err != nil {
		_ = rawConn.Close()
		// A host key rejection must surface as a host key error even if the
		// ssh package wrapped it.
		var re *Error
		if errors.As(err, &re) {
			if re.Fingerprint == "" {
				re.Fingerprint = s.fingerprint
			}
			return re
		}
		if observed != nil && !s.cfg.AllowUnknownKey {
			if approved == nil {
				return &Error{Kind: KindHostKey, Op: "host-key", Message: "SSH host key is not approved yet", Fingerprint: ssh.FingerprintSHA256(observed)}
			}
			if !bytes.Equal(observed.Marshal(), approved.Marshal()) {
				return &Error{Kind: KindHostKey, Op: "host-key", Message: "SSH host key has changed", Fingerprint: ssh.FingerprintSHA256(observed)}
			}
		}
		return classifyHandshakeError(err)
	}

	_ = rawConn.SetDeadline(time.Time{})
	s.socket = rawConn
	s.client = ssh.NewClient(clientConn, chans, reqs)
	if s.fingerprint == "" && observed != nil {
		s.fingerprint = ssh.FingerprintSHA256(observed)
	}
	// Verify the device is RouterOS, not a generic SSH server.
	if err := s.verifyRouterOS(ctx); err != nil {
		_ = s.client.Close()
		s.client = nil
		return err
	}
	return nil
}

func (s *SSHTransport) verifyRouterOS(ctx context.Context) error {
	out, err := s.execLocked(ctx, cmdIdentity, 0)
	if err != nil {
		return NewError(KindCommand, "verify-routeros", "unexpected SSH server: RouterOS command failed", err)
	}
	if !strings.Contains(strings.ToLower(out), "name:") {
		return NewError(KindCommand, "verify-routeros", "unexpected SSH server: not RouterOS", nil)
	}
	return nil
}

// Exec runs one command.
func (s *SSHTransport) Exec(ctx context.Context, command string) (string, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if err := s.connectLocked(ctx); err != nil {
		return "", err
	}
	return s.execLocked(ctx, command, 0)
}

// ExecWithTimeout runs one command with an explicit timeout. Backup and export
// use it because on low-end hardware they take longer than the command timeout
// that polling relies on: an /export on a hAP ac lite took 18 s.
func (s *SSHTransport) ExecWithTimeout(ctx context.Context, command string, timeout time.Duration) (string, error) {
	if timeout <= 0 {
		return s.Exec(ctx, command)
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	if err := s.connectLocked(ctx); err != nil {
		return "", err
	}
	return s.execLocked(ctx, command, timeout)
}

type syncBuffer struct {
	mu  sync.Mutex
	buf bytes.Buffer
	max int
	n   int64
}

func (b *syncBuffer) Write(p []byte) (int, error) {
	b.mu.Lock()
	defer b.mu.Unlock()
	if b.n+int64(len(p)) > int64(b.max) {
		room := int64(b.max) - b.n
		if room > 0 {
			b.buf.Write(p[:room])
			b.n += room
		}
		return len(p), nil // discard the rest, flag handled by caller
	}
	b.buf.Write(p)
	b.n += int64(len(p))
	return len(p), nil
}

func (b *syncBuffer) String() string {
	b.mu.Lock()
	defer b.mu.Unlock()
	return b.buf.String()
}

func (s *SSHTransport) execLocked(ctx context.Context, command string, timeout time.Duration) (string, error) {
	if s.client == nil {
		return "", NewError(KindNetwork, "exec", "not connected", nil)
	}
	if timeout <= 0 {
		timeout = time.Duration(s.cfg.CommandTimeout) * time.Second
	}
	// A half-open persistent connection can block even before session.Run.
	deadline := time.Now().Add(timeout)
	if limit, ok := ctx.Deadline(); ok && limit.Before(deadline) {
		deadline = limit
	}
	_ = s.socket.SetDeadline(deadline)
	session, err := s.client.NewSession()
	_ = s.socket.SetDeadline(time.Time{})
	if err != nil {
		s.resetLocked()
		return "", classifyNetworkError("new-session", err)
	}

	buf := &syncBuffer{max: maxOutputBytes}
	session.Stdout = buf
	session.Stderr = buf

	cmdCtx, cancel := context.WithTimeout(ctx, timeout)
	defer cancel()

	done := make(chan error, 1)
	go func() { done <- session.Run(command) }()

	var runErr error
	select {
	case runErr = <-done:
	case <-cmdCtx.Done():
		_ = session.Close()
		s.resetLocked() // a hung command leaves the connection in an unknown state
		return "", &Error{Kind: KindTimeout, Op: "exec", Message: "command timed out", Command: command, Err: cmdCtx.Err()}
	}

	out := Sanitize(buf.String())
	if buf.n >= int64(maxOutputBytes) {
		return out, &Error{Kind: KindCommand, Op: "exec", Message: "command output exceeded the safety limit", Command: command}
	}
	if bad, msg := LooksLikeError(out); bad {
		kind := KindCommand
		if LooksLikeUnsupported(out) {
			kind = KindUnsupported
		}
		return out, &Error{Kind: kind, Op: "exec", Message: msg, Command: command}
	}
	if runErr != nil {
		if ctx.Err() != nil {
			return out, &Error{Kind: KindTimeout, Op: "exec", Message: "request cancelled", Command: command, Err: ctx.Err()}
		}
		// A command that produced usable output and a non-zero exit is
		// treated as a command error with the output preserved.
		if strings.TrimSpace(out) == "" {
			return out, &Error{Kind: KindCommand, Op: "exec", Message: "command failed", Command: command, Err: runErr}
		}
		return out, nil
	}
	return out, nil
}

func (s *SSHTransport) resetLocked() {
	if s.client != nil {
		_ = s.client.Close()
		s.client = nil
	}
}

// Fingerprint returns the observed host key fingerprint.
func (s *SSHTransport) Fingerprint() string {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.fingerprint
}

// HostKeyText returns the observed host key as an authorized_keys line.
func (s *SSHTransport) HostKeyText() string {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.hostKeyText
}

// Close closes the SSH connection.
func (s *SSHTransport) Close() error {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.client == nil {
		return nil
	}
	err := s.client.Close()
	s.client = nil
	return err
}

func (s *SSHTransport) newSFTP(ctx context.Context) (*sftp.Client, error) {
	if err := s.Connect(ctx); err != nil {
		return nil, err
	}
	s.mu.Lock()
	client := s.client
	s.mu.Unlock()
	if client == nil {
		return nil, NewError(KindNetwork, "sftp", "not connected", nil)
	}
	sc, err := sftp.NewClient(client)
	if err != nil {
		return nil, classifySFTPError("open", err)
	}
	return sc, nil
}

func (s *SSHTransport) downloadCandidates(name string) []string {
	return []string{name, "/" + name, "/flash/" + name, "/disk1/" + name}
}

// Download copies a file from the router, resolving common RouterOS layouts.
func (s *SSHTransport) Download(ctx context.Context, remoteName string, w io.Writer) (int64, error) {
	if err := SafeFileName(remoteName); err != nil {
		return 0, NewError(KindCommand, "download", "invalid file name", err)
	}
	sc, err := s.newSFTP(ctx)
	if err != nil {
		return 0, err
	}
	defer func() { _ = sc.Close() }()

	var src *sftp.File
	for _, candidate := range s.downloadCandidates(remoteName) {
		f, err := sc.Open(candidate)
		if err == nil {
			src = f
			break
		}
	}
	if src == nil {
		return 0, &Error{Kind: KindCommand, Op: "sftp-open", Message: "file not found on device", Command: remoteName}
	}
	defer func() { _ = src.Close() }()

	done := make(chan struct{})
	stop := context.AfterFunc(ctx, func() {
		_ = src.Close()
		_ = sc.Close()
		close(done)
	})
	defer stop()

	n, err := io.Copy(w, src)
	if err != nil {
		select {
		case <-done:
			return n, &Error{Kind: KindTimeout, Op: "download", Message: "download cancelled", Err: ctx.Err()}
		default:
		}
		return n, classifySFTPError("download", err)
	}
	// /file print shows sizes in rounded units (71.3KiB for a 73014-byte file),
	// so the only exact size comes from the SFTP server. A transfer shorter than
	// the file means the file was still being written or the download was cut
	// off, and that copy must not be stored.
	if st, statErr := src.Stat(); statErr == nil && n != st.Size() {
		return n, &Error{Kind: KindCommand, Op: "download",
			Message: fmt.Sprintf("downloaded %d bytes, device reports %d", n, st.Size()), Command: remoteName}
	}
	return n, nil
}

// Upload sends a file to the router.
func (s *SSHTransport) Upload(ctx context.Context, remoteName string, r io.Reader, size int64) error {
	if err := SafeFileName(remoteName); err != nil {
		return NewError(KindCommand, "upload", "invalid file name", err)
	}
	sc, err := s.newSFTP(ctx)
	if err != nil {
		return err
	}
	defer func() { _ = sc.Close() }()

	var dst *sftp.File
	for _, candidate := range []string{remoteName, "/" + remoteName, "/flash/" + remoteName} {
		f, err := sc.Create(candidate)
		if err == nil {
			dst = f
			break
		}
	}
	if dst == nil {
		return &Error{Kind: KindCommand, Op: "sftp-create", Message: "cannot create file on device", Command: remoteName}
	}
	defer func() { _ = dst.Close() }()

	done := make(chan struct{})
	stop := context.AfterFunc(ctx, func() {
		_ = dst.Close()
		_ = sc.Close()
		close(done)
	})
	defer stop()

	if _, err := io.Copy(dst, r); err != nil {
		select {
		case <-done:
			return &Error{Kind: KindTimeout, Op: "upload", Message: "upload cancelled", Err: ctx.Err()}
		default:
		}
		return classifySFTPError("upload", err)
	}
	if err := dst.Close(); err != nil {
		return classifySFTPError("upload-close", err)
	}
	return nil
}

// Remove deletes files from the router file list.
func (s *SSHTransport) Remove(ctx context.Context, remoteNames ...string) error {
	for _, name := range remoteNames {
		if err := SafeFileName(name); err != nil {
			return NewError(KindCommand, "remove", "invalid file name", err)
		}
	}
	for _, name := range remoteNames {
		if _, err := s.Exec(ctx, "/file remove "+name); err != nil {
			// "no such item" is harmless when cleaning up.
			if strings.Contains(strings.ToLower(err.Error()), "no such") {
				continue
			}
			return err
		}
	}
	return nil
}

func classifyDialError(err error) error {
	if errors.Is(err, context.Canceled) || errors.Is(err, context.DeadlineExceeded) {
		return &Error{Kind: KindTimeout, Op: "dial", Message: "connection timed out", Err: err}
	}
	var ne net.Error
	if errors.As(err, &ne) && ne.Timeout() {
		return &Error{Kind: KindTimeout, Op: "dial", Message: "connection timed out", Err: err}
	}
	return &Error{Kind: KindNetwork, Op: "dial", Message: "cannot reach device", Err: err}
}

func classifyHandshakeError(err error) error {
	var authErr *ssh.ServerAuthError
	if errors.As(err, &authErr) || strings.Contains(strings.ToLower(err.Error()), "unable to authenticate") {
		return &Error{Kind: KindAuth, Op: "handshake", Message: "SSH authentication failed", Err: err}
	}
	if errors.Is(err, context.Canceled) || errors.Is(err, context.DeadlineExceeded) {
		return &Error{Kind: KindTimeout, Op: "handshake", Message: "SSH handshake timed out", Err: err}
	}
	var ne net.Error
	if errors.As(err, &ne) && ne.Timeout() {
		return &Error{Kind: KindTimeout, Op: "handshake", Message: "SSH handshake timed out", Err: err}
	}
	return &Error{Kind: KindNetwork, Op: "handshake", Message: "SSH handshake failed", Err: err}
}

func classifyNetworkError(op string, err error) error {
	if errors.Is(err, context.Canceled) || errors.Is(err, context.DeadlineExceeded) {
		return &Error{Kind: KindTimeout, Op: op, Message: "operation cancelled", Err: err}
	}
	var ne net.Error
	if errors.As(err, &ne) && ne.Timeout() {
		return &Error{Kind: KindTimeout, Op: op, Message: "network timeout", Err: err}
	}
	return &Error{Kind: KindNetwork, Op: op, Message: "SSH connection failed", Err: err}
}

func classifySFTPError(op string, err error) error {
	msg := strings.ToLower(err.Error())
	if strings.Contains(msg, "subsystem") || strings.Contains(msg, "unsupported") {
		return &Error{Kind: KindUnsupported, Op: op, Message: "SFTP is not available on this device", Err: err}
	}
	if errors.Is(err, context.Canceled) || errors.Is(err, context.DeadlineExceeded) {
		return &Error{Kind: KindTimeout, Op: op, Message: "SFTP operation cancelled", Err: err}
	}
	return &Error{Kind: KindCommand, Op: op, Message: "SFTP operation failed", Err: err}
}
