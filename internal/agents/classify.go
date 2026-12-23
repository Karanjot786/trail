package agents

import (
	"net"
	"sync"
	"time"
)

// Classify recognises an AI agent in one beacon request, strongest first:
//  1. a valid Web Bot Auth signature on this request (sig), verified for
//     in.Signed.Authority. A caller with several candidate authorities (the
//     verified proxy's X-Trail-Host, then r.Host) calls Classify per candidate;
//  2. a verified signed request for the same site+IP+UA relayed by the server
//     hook in the last 30 minutes (relay);
//  3. the client IP in the agent operator's published list (ip);
//  4. a UA token such as Claude-Agent (ua, "Claimed").
//
// When in.HostOK is set, the signed authority must be one it accepts. A
// signature also works only for the first site and address that used it, so a
// captured one cannot be replayed elsewhere.
//
// It never waits on the network: it uses what is cached now.
func (d *Directory) Classify(in Input) Result {
	hostOK := in.HostOK == nil || in.HostOK(hostOnly(in.Signed.Authority))
	if in.Signed.SignatureAgent != "" && hostOK {
		now, sig := d.o.Now(), sigBytes{}
		if a, err := verify(in.Signed, in.Signed.Authority, d, now, &sig); err == nil && d.uses.claim(sig, relayKey(in.Site, in.IP, ""), now) {
			return Result{ID: a.ID, Via: ViaSig}
		}
	}
	if in.IP != "" && in.UA != "" {
		if id, ok := d.relay.get(in.Site, relayKey(in.Site, in.IP, in.UA)); ok {
			return Result{ID: id, Via: ViaRelay}
		}
	}
	if in.IP != "" {
		for _, a := range Catalogue {
			if d.inAgentList(a, in.IP) {
				return Result{ID: a.ID, Via: ViaIP}
			}
		}
	}
	if a, ok := MatchUA(in.UA); ok {
		return Result{ID: a.ID, Via: ViaUA}
	}
	return Result{}
}

// hostOnly drops a port from an authority ("shop.example:443" → "shop.example").
func hostOnly(h string) string {
	if host, _, err := net.SplitHostPort(h); err == nil {
		return host
	}
	return h
}

const maxUses = 10_000

// uses remembers who used each signature first, as sha256(site|ip), for as long as it can verify.
type uses struct {
	mu sync.Mutex
	m  map[sigBytes]use
}

type use struct {
	by    [32]byte
	until time.Time
}

// claim reports whether by may use sig: nobody has, or by was the first.
func (u *uses) claim(sig sigBytes, by [32]byte, now time.Time) bool {
	u.mu.Lock()
	defer u.mu.Unlock()
	if first, ok := u.m[sig]; ok && now.Before(first.until) {
		return first.by == by
	}
	if len(u.m) >= maxUses {
		for k, v := range u.m {
			if !now.Before(v.until) {
				delete(u.m, k)
			}
		}
		for k := range u.m { // still full: forget any one
			if len(u.m) < maxUses {
				break
			}
			delete(u.m, k)
		}
	}
	u.m[sig] = use{by: by, until: now.Add(maxAge + 2*clockSkew)}
	return true
}
