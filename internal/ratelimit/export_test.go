package ratelimit

// This file exposes internals to the external test package only.

// LimiterCountForTest exposes the number of tracked per-client limiters so
// the external tests can verify the expiry behavior of Cleanup. The count is
// not observable through Allow alone because a limiter with a full burst
// behaves exactly like a freshly created one.
func (m *Manager) LimiterCountForTest() int {
	m.mu.Lock()
	defer m.mu.Unlock()
	return len(m.limiters)
}
