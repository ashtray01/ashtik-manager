package devices

import (
	"context"
	"sync"

	"github.com/ashtik/ashtik-manager/internal/routeros"
)

// MonitorSession owns one device's transport. Only active polls consume a
// concurrency slot, so idle connections cannot starve backup or update jobs.
type MonitorSession struct {
	mu        sync.Mutex
	conn      routeros.DeviceConn
	transport routeros.Transport
}

func (m *MonitorSession) reset() {
	if m.transport != nil {
		_ = m.transport.Close()
	}
	m.transport = nil
	m.conn = routeros.DeviceConn{}
}

func (m *MonitorSession) Close() {
	m.mu.Lock()
	defer m.mu.Unlock()
	m.reset()
}

func (s *Service) Monitor(ctx context.Context, id string, m *MonitorSession) (*routeros.Client, func(bool), error) {
	d, err := s.Get(ctx, id)
	if err != nil {
		return nil, nil, err
	}
	if err = s.EnsureOperable(d); err != nil {
		return nil, nil, err
	}
	conn, err := s.LoadConn(ctx, d)
	if err != nil {
		return nil, nil, err
	}
	select {
	case s.sshSem <- struct{}{}:
	case <-ctx.Done():
		return nil, nil, ctx.Err()
	}
	m.mu.Lock()
	release := func(failed bool) {
		if failed {
			m.reset()
		}
		m.mu.Unlock()
		<-s.sshSem
	}
	if m.transport == nil || m.conn != conn {
		m.reset()
		m.transport, err = s.dialer.Dial(conn)
		if err != nil {
			release(true)
			return nil, nil, err
		}
		m.conn = conn
	}
	return routeros.NewClient(m.transport), release, nil
}
