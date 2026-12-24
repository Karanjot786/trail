package meta

import (
	"crypto/sha256"
	"errors"
	"strings"
	"testing"
	"time"
)

func TestTokensHashedAtRest(t *testing.T) {
	db := openDB(t)
	nt, err := CreateToken(db, "ci", ScopeRead, "s")
	if err != nil {
		t.Fatal(err)
	}
	var hash []byte
	var prefix string
	if err := db.QueryRow(`SELECT hash, prefix FROM api_tokens WHERE id=?`, nt.ID).Scan(&hash, &prefix); err != nil {
		t.Fatal(err)
	}
	want := sha256.Sum256([]byte(nt.Token))
	if string(hash) != string(want[:]) || prefix != nt.Token[:12] {
		t.Fatalf("stored hash/prefix wrong")
	}
	var n int
	_ = db.QueryRow(`SELECT count(*) FROM api_tokens WHERE hash=? OR prefix=? OR name=?`, nt.Token, nt.Token, nt.Token).Scan(&n)
	if n != 0 {
		t.Fatal("plaintext stored")
	}
	tok, ok := LookupToken(db, nt.Token)
	if !ok || tok.Scope != ScopeRead || tok.Site != "s" || tok.ID != nt.ID || tok.FromEnv {
		t.Fatalf("lookup: %+v %v", tok, ok)
	}
	for _, bad := range []string{"", nt.Token + "x", strings.ToUpper(nt.Token), "trl_" + strings.Repeat("a", 32)} {
		if _, ok := LookupToken(db, bad); ok {
			t.Errorf("%q accepted", bad)
		}
	}
	list, _ := ListTokens(db)
	if len(list) != 1 || list[0].LastUsed == nil {
		t.Fatalf("list/last used: %+v", list)
	}
	if err := RevokeToken(db, nt.ID); err != nil {
		t.Fatal(err)
	}
	if _, ok := LookupToken(db, nt.Token); ok {
		t.Fatal("revoked token still works")
	}
	if err := RevokeToken(db, nt.ID); !errors.Is(err, ErrNotFound) {
		t.Errorf("revoke twice: %v", err)
	}
}

func TestTokenValidation(t *testing.T) {
	db := openDB(t)
	for _, c := range []struct{ name, scope, site string }{
		{"", ScopeRead, ""}, {"x", "admin", ""}, {"crawler", ScopeCrawl, ""},
	} {
		if _, err := CreateToken(db, c.name, c.scope, c.site); !errors.Is(err, ErrInvalid) {
			t.Errorf("%+v: %v", c, err)
		}
	}
	if _, err := CreateToken(db, "dup", ScopeRead, ""); err != nil {
		t.Fatal(err)
	}
	if _, err := CreateToken(db, "dup", ScopeRead, ""); !errors.Is(err, ErrExists) {
		t.Errorf("duplicate name: %v", err)
	}
}

// The name of a revoked token can be used again (#273), as often as one likes: no list shows the
// revoked one, so "already exists" named a token nobody could find.
func TestRevokedTokenFreesItsName(t *testing.T) {
	db := openDB(t)
	var revoked []string
	for range 3 {
		nt, err := CreateToken(db, "laptop", ScopeRead, "")
		if err != nil {
			t.Fatal(err)
		}
		if _, err := CreateToken(db, " laptop ", ScopeWrite, ""); !errors.Is(err, ErrExists) {
			t.Fatalf("a second live token of that name: %v", err)
		}
		if err := RevokeToken(db, nt.ID); err != nil {
			t.Fatal(err)
		}
		revoked = append(revoked, nt.Token)
	}
	live, err := CreateToken(db, "laptop", ScopeRead, "")
	if err != nil {
		t.Fatal(err)
	}
	if list, err := ListTokens(db); err != nil || len(list) != 1 || list[0].ID != live.ID || list[0].Name != "laptop" {
		t.Errorf("list %+v, %v; want the live one", list, err)
	}
	for _, plain := range revoked {
		if _, ok := LookupToken(db, plain); ok {
			t.Error("a revoked token works again")
		}
	}
	if tok, ok := LookupToken(db, live.Token); !ok || tok.ID != live.ID {
		t.Errorf("the new token: %+v %v", tok, ok)
	}
}

// A read with a token or a share link does not wait for another write on the server, only to note that it was used.
func TestLookupDoesNotWaitForAWriter(t *testing.T) {
	db := openDB(t)
	nt, err := CreateToken(db, "ci", ScopeRead, "s")
	if err != nil {
		t.Fatal(err)
	}
	_, link, err := CreateShare(db, "s", "", "", false, 0)
	if err != nil {
		t.Fatal(err)
	}
	tx, err := db.Begin()
	if err != nil {
		t.Fatal(err)
	}
	if _, err := tx.Exec(`INSERT INTO settings(key, value) VALUES('x', '1')`); err != nil {
		t.Fatal(err)
	}
	start := time.Now()
	if _, ok := LookupToken(db, nt.Token); !ok {
		t.Error("token not found")
	}
	if _, _, err := LookupShare(db, link, time.Now()); err != nil {
		t.Error(err)
	}
	if took := time.Since(start); took > 2*time.Second {
		t.Errorf("two reads took %v while another write held the lock", took)
	}
	if err := tx.Rollback(); err != nil {
		t.Fatal(err)
	}
	// The time is still written once the lock is free.
	for range 100 {
		tokens, _ := ListTokens(db)
		shares, _ := ListShares(db)
		if tokens[0].LastUsed != nil && shares[0].LastUsed != nil {
			return
		}
		time.Sleep(50 * time.Millisecond)
	}
	t.Error("last_used was never written")
}
