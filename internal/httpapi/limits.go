package httpapi

import (
	"net/http"
	"net/netip"
	"sync"
	"time"

	"golang.org/x/time/rate"
)

// Bound memory independently of the number of remote addresses. New peers
// share a fallback bucket if all slots are active. Never evict a busy peer.
type callerLimits struct {
	mu        sync.Mutex
	peers     map[netip.Addr]*caller
	overflow  *caller
	nextSweep time.Time
}

type caller struct {
	requests, logins *rate.Limiter
	last             time.Time
}

func newCaller() *caller {
	return &caller{requests: rate.NewLimiter(20, 40), logins: rate.NewLimiter(2, 8)}
}

// Only trust the TCP peer. The HTTPS edge must also enforce client limits
// before forwarding traffic from many clients through a single proxy.
func (l *callerLimits) allow(r *http.Request, now time.Time) bool {
	endpoint, _ := netip.ParseAddrPort(r.RemoteAddr)
	addr := endpoint.Addr().Unmap()
	l.mu.Lock()
	defer l.mu.Unlock()
	if l.peers == nil {
		l.peers = make(map[netip.Addr]*caller)
		l.overflow = newCaller()
	}
	if !now.Before(l.nextSweep) {
		for ip, c := range l.peers {
			if now.Sub(c.last) >= time.Minute {
				delete(l.peers, ip)
			}
		}
		l.nextSweep = now.Add(time.Minute)
	}
	c := l.peers[addr]
	if c == nil {
		if len(l.peers) >= 4096 {
			c = l.overflow
		} else {
			c = newCaller()
			l.peers[addr] = c
		}
	}
	c.last = now
	if r.URL.Path == "/auth/login" && !c.logins.AllowN(now, 1) {
		return false
	}
	return c.requests.AllowN(now, 1)
}
