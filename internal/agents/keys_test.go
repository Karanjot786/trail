package agents

import (
	"context"
	"crypto/ed25519"
	"encoding/base64"
	"fmt"
	"net/http"
	"os"
	"testing"
	"time"
)

func TestJWKThumbprint(t *testing.T) {
	// RFC 7638 §3.1.
	rsa := map[string]string{
		"kty": "RSA",
		"e":   "AQAB",
		"n":   "0vx7agoebGcQSuuPiLJXZptN9nndrQmbXEps2aiAFbWhM78LhWx4cbbfAAtVT86zwu1RK7aPFFxuhDR1L6tSoc_BJECPebWKRXjBZCiFV4n3oknjhMstn64tZ_2W-5JsGY4Hc5n9yBXArwl93lqt7_RN5w6Cf0h4QyQ5v-65YGjQR0_FDW2QvzqY368QQMicAtaSqzs8KJZgnYb9c7d0zgdAZHzu6qMQvRL5hajrn1n91CbOpbISD08qNLyrdkt-bFTWhAI4vMQFh6WeZu0fM4lFd2NcRwr3XPksINHaQ-G_xBniIqbw0Ls1jF44-csFCur-kEgU8awapJzKnqDKgw",
	}
	if got := thumbprint(rsa); got != "NzbLsXh8uDCcd-6MNwXF4W_7noWXFZAfHkxZsRGC9Xs" {
		t.Errorf("RSA thumbprint %s", got)
	}
	pub := ed25519.NewKeyFromSeed(make([]byte, 32)).Public().(ed25519.PublicKey)
	okp := map[string]string{"kty": "OKP", "crv": "Ed25519", "x": base64.RawURLEncoding.EncodeToString(pub)}
	if got := thumbprint(okp); got != "9ZP03Nu8GrXPAUkbKNxHOKBzxPX83SShgFkRNK-f2lw" {
		t.Errorf("OKP thumbprint %s", got)
	}
}

func TestParseJWKS(t *testing.T) {
	keys, err := parseJWKS([]byte(`{"keys":[
		{"kty":"OKP","crv":"Ed25519","x":"11qYAYKxCrfVS_7TyWQHOg7hcvPapiMlrwIaaPcHURo","kid":"a"},
		{"kty":"RSA","n":"x","e":"AQAB"},
		{"kty":"OKP","crv":"Ed25519","x":"short"},
		{"kty":"OKP","crv":"X25519","x":"11qYAYKxCrfVS_7TyWQHOg7hcvPapiMlrwIaaPcHURo"}]}`))
	if err != nil || len(keys) != 1 || keys[0].kid != "a" || len(keys[0].pub) != ed25519.PublicKeySize || keys[0].thumb == "" {
		t.Fatalf("%+v %v", keys, err)
	}
	for _, bad := range []string{`{"keys":[]}`, `[]`, `x`} {
		if _, err := parseJWKS([]byte(bad)); err == nil {
			t.Errorf("%s: no error", bad)
		}
	}
}

// The live OpenAI directory uses RFC 7638 thumbprints as kid; Google uses short opaque ids.
func TestParseJWKSLiveCopies(t *testing.T) {
	for _, name := range []string{"openai-keys.json", "google-keys.json"} {
		b, err := os.ReadFile("testdata/live/" + name)
		if err != nil {
			t.Skip("no live copy: ", err)
		}
		keys, err := parseJWKS(b)
		if err != nil || len(keys) == 0 {
			t.Fatalf("%s: %v", name, err)
		}
		if name == "openai-keys.json" && keys[0].kid != keys[0].thumb {
			t.Errorf("openai kid %s is not its thumbprint %s", keys[0].kid, keys[0].thumb)
		}
	}
}

func TestDirectoryKeySource(t *testing.T) {
	pub := testPriv.Public().(ed25519.PublicKey)
	x := base64.RawURLEncoding.EncodeToString(pub)
	jwks := `{"keys":[{"kty":"OKP","crv":"Ed25519","x":"` + x + `","kid":"short"},` +
		`{"kty":"OKP","crv":"Ed25519","x":"11qYAYKxCrfVS_7TyWQHOg7hcvPapiMlrwIaaPcHURo","kid":"old","exp":1000}]}`
	srv, n := listServer(t, func(w http.ResponseWriter, r *http.Request) { _, _ = w.Write([]byte(jwks)) })
	clock := testNow
	d := testDir(srv, map[string]string{"openai-keys": srv.URL}, func() time.Time { return clock })
	l := d.byName["openai-keys"]
	if _, ok := d.Key("https://chatgpt.com", "short"); ok {
		t.Fatal("key before any fetch")
	}
	if len(l.kick) != 1 {
		t.Fatal("a miss did not schedule a refresh")
	}
	<-l.kick
	if err := d.refresh(context.Background(), l); err != nil {
		t.Fatal(err)
	}
	thumb := thumbprint(map[string]string{"kty": "OKP", "crv": "Ed25519", "x": x})
	for _, id := range []string{"short", thumb} {
		if k, ok := d.Key("https://chatgpt.com", id); !ok || !k.Equal(pub) {
			t.Errorf("Key(%s) missing", id)
		}
	}
	if _, ok := d.Key("https://chatgpt.com", "old"); ok {
		t.Error("expired key returned")
	}
	// Many misses are one request for a refresh, and none is forgotten: the loop decides when it may come.
	d.Key("https://chatgpt.com", "nope")
	d.Key("https://chatgpt.com", "nope2")
	if len(l.kick) != 1 {
		t.Errorf("%d refreshes asked for, want 1", len(l.kick))
	}
	if _, ok := d.Key("https://evil.example", "short"); ok {
		t.Error("unlisted origin returned a key")
	}
	if n.Load() != 1 {
		t.Errorf("%d fetches, want 1 (Key never fetches inline)", n.Load())
	}
	// End to end: a signature made with this key verifies through the directory.
	s := signWBA(wbaReq{origin: "https://chatgpt.com", authority: "shop.example", keyid: thumb})
	if a, err := Verify(s, "shop.example", d, testNow); err != nil || a.ID != "chatgpt-agent" {
		t.Errorf("Verify through directory: %q %v", a.ID, err)
	}
}

func TestThumbprintIgnoresPadding(t *testing.T) {
	x := "11qYAYKxCrfVS_7TyWQHOg7hcvPapiMlrwIaaPcHURo"
	a, _ := parseJWKS([]byte(`{"keys":[{"kty":"OKP","crv":"Ed25519","x":"` + x + `"}]}`))
	b, _ := parseJWKS([]byte(`{"keys":[{"kty":"OKP","crv":"Ed25519","x":"` + x + `="}]}`))
	if len(a) != 1 || len(b) != 1 || a[0].thumb != b[0].thumb {
		t.Errorf("padded x changes the thumbprint: %v %v", a, b)
	}
}

func jwksFor(kid string, priv ed25519.PrivateKey) string {
	x := base64.RawURLEncoding.EncodeToString(priv.Public().(ed25519.PublicKey))
	return `{"keys":[{"kty":"OKP","crv":"Ed25519","x":"` + x + `","kid":"` + kid + `"}]}`
}

// An operator starts to sign with a key Trail has not fetched yet. The first signed page asks for the new keys and is
// checked again once they are here, also when a made-up key id had asked just before.
func TestNewSigningKeyKeepsTheFirstVisit(t *testing.T) {
	d, body, hits := bodyServer(t, func() time.Time { return testNow }, "openai-keys")
	d.kickEvery = 100 * time.Millisecond
	body.Store(jwksFor("old", ed25519.NewKeyFromSeed(make([]byte, 32))))
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	d.Start(ctx)
	waitFor(t, "the old key", func() bool { return statusOf(d, "openai-keys").OK })
	ok := func(string) bool { return true }
	sign := func(kid string) Signed {
		return signWBA(wbaReq{origin: "https://chatgpt.com", authority: "shop.example", keyid: kid})
	}
	// Anyone can send a key id that does not exist.
	for i := range 50 {
		d.RelaySigned("s", "198.51.100.1", chromeUA, sign(fmt.Sprint("junk", i)), ok)
	}
	waitFor(t, "a fetch for the junk", func() bool { return hits.Load() >= 2 })
	body.Store(jwksFor("new", testPriv))
	if r := d.RelaySigned("s", "203.0.113.9", chromeUA, sign("new"), ok); r.ID != "" {
		t.Fatalf("verified with a key nobody has: %+v", r)
	}
	forged := sign("new")
	forged.Signature = signWBA(wbaReq{origin: "https://chatgpt.com", authority: "evil.example", keyid: "new"}).Signature
	d.RelaySigned("s", "203.0.113.66", chromeUA, forged, ok)
	waitFor(t, "the first visit is recognised", func() bool {
		return d.Classify(Input{Site: "s", UA: chromeUA, IP: "203.0.113.9"}).Via == ViaRelay
	})
	for _, ip := range []string{"203.0.113.66", "198.51.100.1"} {
		if r := d.Classify(Input{Site: "s", UA: chromeUA, IP: ip}); r != (Result{}) {
			t.Errorf("%s: a signature that does not verify was relayed: %+v", ip, r)
		}
	}
	// Junk does not make Trail hammer the operator.
	before := hits.Load()
	for i := range 200 {
		d.RelaySigned("s", "198.51.100.1", chromeUA, sign(fmt.Sprint("more", i)), ok)
		time.Sleep(time.Millisecond)
	}
	if n := hits.Load() - before; n > 5 {
		t.Errorf("%d fetches in about 0.2 s, want at most one per 0.1 s", n)
	}
}

func waitFor(t *testing.T, what string, cond func() bool) {
	t.Helper()
	for end := time.Now().Add(5 * time.Second); !cond(); time.Sleep(5 * time.Millisecond) {
		if time.Now().After(end) {
			t.Fatal("never happened: " + what)
		}
	}
}

// Pages that wait for a key are few and forgotten soon, so junk cannot fill the memory or crowd out another site.
func TestWaitingPagesAreBounded(t *testing.T) {
	now := testNow
	d, body, _ := bodyServer(t, func() time.Time { return now }, "openai-keys")
	ok := func(string) bool { return true }
	page := func(kid string) Signed {
		return signWBA(wbaReq{origin: "https://chatgpt.com", authority: "shop.example", keyid: kid, expires: testNow.Unix() + 3600})
	}
	d.RelaySigned("quiet", "203.0.113.9", chromeUA, page("new"), ok)
	for i := range 5000 {
		d.RelaySigned("noisy", fmt.Sprint(i), chromeUA, page("junk"), ok)
	}
	if n := len(d.waiting); n > maxWaiting {
		t.Errorf("%d pages wait, want at most %d", n, maxWaiting)
	}
	body.Store(jwksFor("new", testPriv))
	if err := d.refresh(context.Background(), d.byName["openai-keys"]); err != nil {
		t.Fatal(err)
	}
	if r := d.Classify(Input{Site: "quiet", UA: chromeUA, IP: "203.0.113.9"}); r.Via != ViaRelay {
		t.Errorf("the quiet site's page was crowded out: %+v", r)
	}
	now = now.Add(5 * time.Minute)
	if err := d.refresh(context.Background(), d.byName["openai-keys"]); err != nil {
		t.Fatal(err)
	}
	if n := len(d.waiting); n != 0 {
		t.Errorf("%d pages still wait after 5 minutes", n)
	}
}
