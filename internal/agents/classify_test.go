package agents

import (
	"context"
	"crypto/ed25519"
	"encoding/base64"
	"fmt"
	"net/http"
	"strings"
	"testing"
	"time"
)

const chromeUA = "Mozilla/5.0 (Windows NT 10.0; Win64; x64) AppleWebKit/537.36 (KHTML, like Gecko) Chrome/131.0 Safari/537.36"

// classifyDir is a directory with Google's agent list (192.0.2.0/24) and
// OpenAI's key directory (the test key) loaded, on a fixed clock.
func classifyDir(t *testing.T, now *time.Time) *Directory {
	t.Helper()
	x := base64.RawURLEncoding.EncodeToString(testPriv.Public().(ed25519.PublicKey))
	srv, _ := listServer(t, func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == "/keys" {
			_, _ = w.Write([]byte(`{"keys":[{"kty":"OKP","crv":"Ed25519","x":"` + x + `","kid":"` + testKeyID + `"}]}`))
			return
		}
		_, _ = w.Write([]byte(prefixDoc))
	})
	d := testDir(srv, map[string]string{"google-agents": srv.URL + "/g", "openai-keys": srv.URL + "/keys"}, func() time.Time { return *now })
	for _, l := range d.lists {
		if err := d.refresh(context.Background(), l); err != nil {
			t.Fatal(err)
		}
	}
	return d
}

func TestClassifyOrder(t *testing.T) {
	now := testNow
	d := classifyDir(t, &now)
	sig := signWBA(wbaReq{origin: "https://chatgpt.com", authority: "shop.example"})
	const listIP, otherIP = "192.0.2.5", "198.51.100.5"
	relayUA := chromeUA + " relay"
	if r := d.RelaySigned("s", listIP, relayUA, sig, func(h string) bool { return h == "shop.example" }); r.ID != "chatgpt-agent" {
		t.Fatalf("relay = %+v", r)
	}
	googleUA := "compatible; Google-Agent"
	for _, c := range []struct {
		name string
		in   Input
		want Result
	}{
		{"sig beats all", Input{Site: "s", UA: googleUA, IP: listIP, Signed: sig}, Result{"chatgpt-agent", ViaSig}},
		{"relay beats ip and ua", Input{Site: "s", UA: relayUA, IP: listIP}, Result{"chatgpt-agent", ViaRelay}},
		{"ip beats ua", Input{Site: "s", UA: claudeAgentUA, IP: listIP}, Result{"google-agent", ViaIP}},
		{"ua", Input{Site: "s", UA: googleUA, IP: otherIP}, Result{"google-agent", ViaUA}},
		{"bad sig falls back", Input{Site: "s", UA: googleUA, IP: otherIP, Signed: Signed{Authority: "x", SignatureAgent: `"https://chatgpt.com"`, SignatureInput: "((", Signature: "x"}}, Result{"google-agent", ViaUA}},
		{"relay is per site", Input{Site: "other", UA: relayUA, IP: otherIP}, Result{}},
	} {
		if got := d.Classify(c.in); got != c.want {
			t.Errorf("%s: %+v, want %+v", c.name, got, c.want)
		}
	}
}

func TestClassifyIPWithoutUAToken(t *testing.T) {
	now := testNow
	d := classifyDir(t, &now)
	if r := d.Classify(Input{Site: "s", UA: chromeUA, IP: "192.0.2.77"}); r != (Result{"google-agent", ViaIP}) {
		t.Errorf("%+v", r)
	}
	if r := d.Classify(Input{Site: "s", UA: chromeUA, IP: "::ffff:192.0.2.77"}); r != (Result{"google-agent", ViaIP}) {
		t.Errorf("mapped: %+v", r)
	}
}

func TestClassifyUAOnlyIsClaimed(t *testing.T) {
	d := NewDirectory(DirOptions{Disabled: true})
	r := d.Classify(Input{Site: "s", UA: claudeAgentUA, IP: "203.0.113.1"})
	if r != (Result{"claude-agent", ViaUA}) || r.Via.Verified() {
		t.Errorf("%+v", r)
	}
}

func TestClassifyHumanIsEmpty(t *testing.T) {
	now := testNow
	d := classifyDir(t, &now)
	for _, in := range []Input{
		{Site: "s", UA: chromeUA, IP: "203.0.113.1"},
		{Site: "s", UA: "", IP: ""},
		{Site: "s", UA: "ClaudeBot/1.0", IP: "not-an-ip"},
	} {
		if r := d.Classify(in); r != (Result{}) {
			t.Errorf("%+v → %+v", in, r)
		}
	}
}

func TestRelayExpiresAfter30m(t *testing.T) {
	now := testNow
	d := classifyDir(t, &now)
	sig := signWBA(wbaReq{origin: "https://chatgpt.com", authority: "shop.example"})
	d.RelaySigned("s", "203.0.113.9", chromeUA, sig, func(string) bool { return true })
	in := Input{Site: "s", UA: chromeUA, IP: "203.0.113.9"}
	now = now.Add(29 * time.Minute)
	if r := d.Classify(in); r.Via != ViaRelay {
		t.Fatalf("at 29 min: %+v", r)
	}
	now = now.Add(2 * time.Minute)
	if r := d.Classify(in); r != (Result{}) {
		t.Errorf("at 31 min: %+v", r)
	}
}

func TestRelayEvictsOldest(t *testing.T) {
	now := testNow
	c := newRelayCache(func() time.Time { return now })
	c.max = 3
	for _, ua := range []string{"a", "b", "c", "d"} {
		c.put("s", relayKey("s", "203.0.113.1", ua), "chatgpt-agent")
		now = now.Add(time.Second)
	}
	if _, ok := c.get("s", relayKey("s", "203.0.113.1", "a")); ok {
		t.Error("oldest kept")
	}
	for _, ua := range []string{"b", "c", "d"} {
		if _, ok := c.get("s", relayKey("s", "203.0.113.1", ua)); !ok {
			t.Errorf("%s evicted", ua)
		}
	}
	if c.len() != 3 {
		t.Errorf("len %d", c.len())
	}
}

func TestRelayRejectsForeignHost(t *testing.T) {
	now := testNow
	d := classifyDir(t, &now)
	sig := signWBA(wbaReq{origin: "https://chatgpt.com", authority: "evil.example"})
	if r := d.RelaySigned("s", "203.0.113.9", chromeUA, sig, func(h string) bool { return h == "shop.example" }); r != (Result{}) {
		t.Errorf("foreign host relayed: %+v", r)
	}
	if r := d.RelaySigned("s", "203.0.113.9", chromeUA, sig, nil); r != (Result{}) {
		t.Errorf("nil hostOK relayed: %+v", r)
	}
	bad := signWBA(wbaReq{origin: "https://chatgpt.com", authority: "shop.example"})
	bad.Signature = "sig1=:AAAA:"
	if r := d.RelaySigned("s", "203.0.113.9", chromeUA, bad, func(string) bool { return true }); r != (Result{}) {
		t.Errorf("bad signature relayed: %+v", r)
	}
	if d.relay.len() != 0 {
		t.Errorf("cache holds %d entries", d.relay.len())
	}
}

// A signature captured from a visit to another host is not replayable.
func TestClassifySigNeedsAllowedHost(t *testing.T) {
	now := testNow
	d := classifyDir(t, &now)
	sig := signWBA(wbaReq{origin: "https://chatgpt.com", authority: "evil.example"})
	allowed := func(h string) bool { return h == "shop.example" }
	if r := d.Classify(Input{Site: "s", UA: chromeUA, IP: "203.0.113.1", Signed: sig, HostOK: allowed}); r != (Result{}) {
		t.Errorf("foreign authority: %+v", r)
	}
	ok := signWBA(wbaReq{origin: "https://chatgpt.com", authority: "shop.example:443"})
	if r := d.Classify(Input{Site: "s", UA: chromeUA, IP: "203.0.113.1", Signed: ok, HostOK: allowed}); r != (Result{"chatgpt-agent", ViaSig}) {
		t.Errorf("allowed authority with port: %+v", r)
	}
}

// One site's relays, however many addresses its token makes up, never push out another site's agents.
func TestRelayIsFairBetweenSites(t *testing.T) {
	now := testNow
	d := classifyDir(t, &now)
	sig := signWBA(wbaReq{origin: "https://chatgpt.com", authority: "shop.example"})
	ok := func(string) bool { return true }
	d.RelaySigned("quiet", "203.0.113.9", chromeUA, sig, ok)
	addr := func(i int) string { return fmt.Sprintf("10.%d.%d.%d", i>>16, i>>8&255, i&255) }
	const flood = 2 * relayMax
	for i := range flood {
		d.relay.put("noisy", relayKey("noisy", addr(i), chromeUA), "chatgpt-agent")
	}
	if r := d.Classify(Input{Site: "quiet", UA: chromeUA, IP: "203.0.113.9"}); r.Via != ViaRelay {
		t.Errorf("the quiet site's agent was pushed out: %+v", r)
	}
	// The noisy site keeps its newest entries, and the whole cache stays bounded.
	if r := d.Classify(Input{Site: "noisy", UA: chromeUA, IP: addr(flood - 1)}); r.Via != ViaRelay {
		t.Errorf("newest entry of the noisy site: %+v", r)
	}
	for i := range 30 {
		for j := range relayMax / 20 {
			site := fmt.Sprint("site", i)
			d.relay.put(site, relayKey(site, addr(j), chromeUA), "chatgpt-agent")
		}
	}
	if n := d.relay.len(); n > relayMax {
		t.Errorf("%d entries, want at most %d", n, relayMax)
	}
	if r := d.Classify(Input{Site: "quiet", UA: chromeUA, IP: "203.0.113.9"}); r.Via != ViaRelay {
		t.Errorf("the quiet site's agent was pushed out by many sites: %+v", r)
	}
}

// One site may use the whole cache while nobody else needs it, and gives entries back when others do.
func TestRelayOneSiteMayFillTheCache(t *testing.T) {
	now := testNow
	d := classifyDir(t, &now)
	put := func(site string, i int) {
		d.relay.put(site, relayKey(site, fmt.Sprint(i), chromeUA), "chatgpt-agent")
	}
	has := func(site string, i int) bool {
		_, ok := d.relay.get(site, relayKey(site, fmt.Sprint(i), chromeUA))
		return ok
	}
	for i := range relayMax {
		put("only", i)
	}
	if !has("only", 0) || d.relay.len() != relayMax {
		t.Fatalf("the first of %d agents is forgotten, %d entries", relayMax, d.relay.len())
	}
	put("other", 0)
	if !has("other", 0) || has("only", 0) || !has("only", 1) || d.relay.len() != relayMax {
		t.Errorf("the oldest entry of the largest site did not make room; %d entries", d.relay.len())
	}
}

// A captured signature is of little use to anyone else: it works for the first site and address that used it, and
// for an hour, whatever expiry the signer gave it.
func TestSignatureReuse(t *testing.T) {
	now := testNow
	d := classifyDir(t, &now)
	// Signed for Trail's own host, which is fine for every site there.
	sig := signWBA(wbaReq{origin: "https://chatgpt.com", authority: "stats.example", expires: testNow.Unix() + 20*3600})
	use := func(site, ip string, s Signed) Via {
		return d.Classify(Input{Site: site, UA: chromeUA, IP: ip, Signed: s, HostOK: func(h string) bool { return h == "stats.example" }}).Via
	}
	relabelled := sig
	relabelled.SignatureInput = strings.Replace(sig.SignatureInput, "sig1=", "other=", 1)
	relabelled.Signature = strings.Replace(sig.Signature, "sig1=", "other=", 1)
	for _, c := range []struct {
		name, site, ip string
		sig            Signed
		after          time.Duration
		want           Via
	}{
		{"first use", "demo", "203.0.113.9", sig, 0, ViaSig},
		{"the agent's next request", "demo", "203.0.113.9", sig, time.Second, ViaSig},
		{"another site", "other", "203.0.113.9", sig, time.Second, ViaNone},
		{"another address", "demo", "198.51.100.7", sig, time.Second, ViaNone},
		{"another address, new label", "demo", "198.51.100.7", relabelled, time.Second, ViaNone},
		{"within the hour", "demo", "203.0.113.9", sig, 59 * time.Minute, ViaSig},
		{"two hours later", "demo", "203.0.113.9", sig, 2 * time.Hour, ViaNone},
	} {
		now = testNow.Add(c.after)
		if got := use(c.site, c.ip, c.sig); got != c.want {
			t.Errorf("%s: via %q, want %q", c.name, got, c.want)
		}
	}
	now = testNow
	if got := use("other", "198.51.100.7", signWBA(wbaReq{origin: "https://chatgpt.com", authority: "stats.example", created: testNow.Unix() - 9})); got != ViaSig {
		t.Errorf("a signature of its own on another site: %q", got)
	}
}

func TestSignatureUsesAreBounded(t *testing.T) {
	now := testNow
	d := classifyDir(t, &now)
	for i := range maxUses + 500 {
		if !d.uses.claim(sigBytes{byte(i), byte(i >> 8)}, relayKey("s", "203.0.113.9", ""), now) {
			t.Fatal("a fresh signature was refused")
		}
	}
	if n := len(d.uses.m); n > maxUses {
		t.Errorf("%d uses remembered, want at most %d", n, maxUses)
	}
	now = now.Add(3 * time.Hour)
	d.uses.claim(sigBytes{1, 2, 3}, relayKey("s", "203.0.113.9", ""), now)
	if n := len(d.uses.m); n > maxUses {
		t.Errorf("%d uses", n)
	}
}
