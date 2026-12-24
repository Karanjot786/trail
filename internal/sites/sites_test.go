package sites

import (
	"database/sql"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"

	"trail/internal/store"
)

func open(t *testing.T) (*Registry, *store.Store) {
	t.Helper()
	st, err := store.Open(filepath.Join(t.TempDir(), "s.db"))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = st.Close() })
	r, err := Open(st.DB())
	if err != nil {
		t.Fatal(err)
	}
	return r, st
}

func TestAddGetList(t *testing.T) {
	r, st := open(t)
	s, err := r.Add(Site{ID: "blog", Domain: " Example.COM ", Origins: []string{"*.Vercel.app", "staging.example.org"}})
	if err != nil {
		t.Fatal(err)
	}
	if s.Domain != "example.com" || !slices.Equal(s.Origins, []string{"*.vercel.app", "staging.example.org"}) || s.Created == 0 {
		t.Fatalf("added %+v", s)
	}
	if _, err := r.Add(Site{ID: "a", Domain: "a.dev"}); err != nil {
		t.Fatal(err)
	}
	if got, ok := r.Get("blog"); !ok || got.Domain != "example.com" {
		t.Fatalf("get %+v %v", got, ok)
	}
	if l := r.List(); len(l) != 2 || l[0].ID != "a" || l[1].ID != "blog" {
		t.Fatalf("list %+v", l)
	}
	if _, err := r.Add(Site{ID: "blog", Domain: "other.com"}); !errors.Is(err, ErrExists) {
		t.Fatalf("duplicate: %v", err)
	}
	// A second registry on the same DB sees the rows.
	r2, err := Open(st.DB())
	if err != nil {
		t.Fatal(err)
	}
	if got, ok := r2.Get("blog"); !ok || !slices.Equal(got.Origins, s.Origins) {
		t.Fatalf("reload %+v %v", got, ok)
	}
}

func TestValidation(t *testing.T) {
	r, _ := open(t)
	many := make([]string, 21)
	for i := range many {
		many[i] = string(rune('a'+i)) + ".com"
	}
	for name, s := range map[string]Site{
		"empty id":              {ID: "", Domain: "a.com"},
		"upper id":              {ID: "Blog", Domain: "a.com"},
		"leading dash":          {ID: "-blog", Domain: "a.com"},
		"long id":               {ID: "a1234567890123456789012345678901234567890", Domain: "a.com"},
		"id with dot":           {ID: "a.b", Domain: "a.com"},
		"no domain":             {ID: "a", Domain: ""},
		"scheme":                {ID: "a", Domain: "https://a.com"},
		"path":                  {ID: "a", Domain: "a.com/x"},
		"port":                  {ID: "a", Domain: "a.com:8080"},
		"space":                 {ID: "a", Domain: "a b.com"},
		"bad origin":            {ID: "a", Domain: "a.com", Origins: []string{"https://b.com"}},
		"bare wildcard":         {ID: "a", Domain: "a.com", Origins: []string{"*"}},
		"tld wildcard":          {ID: "a", Domain: "a.com", Origins: []string{"*.com"}},
		"inner wildcard":        {ID: "a", Domain: "a.com", Origins: []string{"a.*.com"}},
		"21 origins":            {ID: "a", Domain: "a.com", Origins: many},
		"hyphen on registrable": {ID: "a", Domain: "a.com", Origins: []string{"*-shop.com"}},
		"hyphen no host":        {ID: "a", Domain: "a.com", Origins: []string{"*-"}},
		"star mid":              {ID: "a", Domain: "a.com", Origins: []string{"a*-b.vercel.app"}},
	} {
		if _, err := r.Add(s); !errors.Is(err, ErrInvalid) {
			t.Errorf("%s: err %v, want ErrInvalid", name, err)
		}
	}
	for _, s := range []Site{
		{ID: "a", Domain: "localhost"},
		{ID: "b-2", Domain: "my-app.co.uk", Origins: []string{"*.vercel.app", "  ", "x.dev"}},
		{ID: "a123456789012345678901234567890123456789", Domain: "x.io"}, // 40 chars
	} {
		if _, err := r.Add(s); err != nil {
			t.Errorf("%+v: %v", s, err)
		}
	}
	if s, _ := r.Get("b-2"); len(s.Origins) != 2 {
		t.Errorf("blank origins kept: %q", s.Origins)
	}
}

func TestUpdate(t *testing.T) {
	r, _ := open(t)
	orig, _ := r.Add(Site{ID: "s", Domain: "example.com"})
	domain, bad, origins := "new.com", "bad/", []string{"*.vercel.app"}
	s, err := r.Update("s", &domain, &origins)
	if err != nil {
		t.Fatal(err)
	}
	if s.Domain != "new.com" || s.Created != orig.Created || !r.Allowed("s", "x.vercel.app") {
		t.Fatalf("updated %+v", s)
	}
	if _, err := r.Update("nope", &domain, nil); !errors.Is(err, ErrNotFound) {
		t.Errorf("missing: %v", err)
	}
	if _, err := r.Update("s", &bad, nil); !errors.Is(err, ErrInvalid) {
		t.Errorf("invalid: %v", err)
	}
}

func TestAllowed(t *testing.T) {
	r, _ := open(t)
	if _, err := r.Add(Site{ID: "s", Domain: "example.com", Origins: []string{"*.vercel.app", "partner.io"}}); err != nil {
		t.Fatal(err)
	}
	for host, want := range map[string]bool{
		"example.com":             true,
		"EXAMPLE.com.":            true,
		"www.example.com":         true,
		"a.b.example.com":         true,
		"my-app-git-x.vercel.app": true,
		"vercel.app":              false, // *.x means subdomains only
		"partner.io":              true,
		"sub.partner.io":          false, // exact entries are exact
		"evil-example.com":        false,
		"example.com.evil.com":    false,
		"notexample.com":          false,
		"localhost":               true,
		"127.0.0.1":               true,
		"::1":                     true,
		"[::1]":                   true,
		"":                        false,
	} {
		if got := r.Allowed("s", host); got != want {
			t.Errorf("Allowed(%q) = %v, want %v", host, got, want)
		}
	}
	if r.Allowed("unknown", "example.com") {
		t.Error("unknown site allowed")
	}
}

func TestRemovePurge(t *testing.T) {
	r, st := open(t)
	for _, id := range []string{"keep", "gone", "soft"} {
		if _, err := r.Add(Site{ID: id, Domain: id + ".com"}); err != nil {
			t.Fatal(err)
		}
		st.Enqueue(store.Event{SiteID: id, Type: "identify", AnonID: "a", UserID: "u", TS: 1})
		st.Enqueue(store.Event{SiteID: id, Type: "pageview", AnonID: "a", TS: 2})
		if _, err := st.DB().Exec(`INSERT INTO goals(site_id,name,kind,match,created) VALUES(?,?,?,?,?)`, id, "g", "page", "/", 1); err != nil {
			t.Fatal(err)
		}
	}
	if err := st.Flush(); err != nil {
		t.Fatal(err)
	}
	if err := r.Remove("gone", true); err != nil {
		t.Fatal(err)
	}
	if err := r.Remove("soft", false); err != nil {
		t.Fatal(err)
	}
	if err := r.Remove("gone", false); !errors.Is(err, ErrNotFound) {
		t.Errorf("remove twice: %v", err)
	}
	if _, ok := r.Get("gone"); ok {
		t.Error("gone still listed")
	}
	count := func(table, id string) int {
		var n int
		if err := st.DB().QueryRow(`SELECT count(*) FROM `+table+` WHERE site_id=?`, id).Scan(&n); err != nil {
			t.Fatal(err)
		}
		return n
	}
	for _, table := range []string{"events", "goals", "identity_map"} {
		if n := count(table, "gone"); n != 0 {
			t.Errorf("%s: %d rows left for purged site", table, n)
		}
		if count(table, "keep") == 0 || count(table, "soft") == 0 {
			t.Errorf("%s: other sites' rows were deleted", table)
		}
	}
}

// Deleting a site's data deletes it from the files too: from the free pages of the database, and
// from the copy that an upgrade made (#59, #373). Other sites keep theirs in both.
func TestRemovePurgeLeavesNothingInTheFiles(t *testing.T) {
	path := filepath.Join(t.TempDir(), "s.db")
	st, err := store.Open(path)
	if err != nil {
		t.Fatal(err)
	}
	defer st.Close()
	r, err := Open(st.DB())
	if err != nil {
		t.Fatal(err)
	}
	for _, id := range []string{"keep", "gone"} {
		if _, err := r.Add(Site{ID: id, Domain: id + ".com"}); err != nil {
			t.Fatal(err)
		}
		for i := range 300 {
			st.Enqueue(store.Event{SiteID: id, Type: "identify", AnonID: fmt.Sprint(id, i), UserID: "MARK-" + id + "@example.com", TS: int64(i)})
		}
	}
	if err := st.Flush(); err != nil {
		t.Fatal(err)
	}
	if _, err := st.DB().Exec(`VACUUM INTO ?`, path+".pre-fold"); err != nil {
		t.Fatal(err)
	}
	if err := r.Remove("gone", true); err != nil {
		t.Fatal(err)
	}
	for _, f := range []string{path, path + "-wal", path + ".pre-fold"} {
		b, err := os.ReadFile(f)
		if err != nil {
			t.Fatal(err)
		}
		if n := strings.Count(string(b), "MARK-gone"); n > 0 {
			t.Errorf("%s still has the deleted site %d times", filepath.Base(f), n)
		}
		if f != path+"-wal" && !strings.Contains(string(b), "MARK-keep") {
			t.Errorf("%s lost the other site", filepath.Base(f))
		}
	}
}

// v0.2.0 left copies of deleted and moved rows in the pages of its files, which no later delete reaches. Trail
// rebuilds the upgrade's copy by itself, and "trail compact" the database, also while a server uses it (#59, #373).
func TestPurgedDataOfAnOldDatabaseIsGoneAfterCompact(t *testing.T) {
	path := filepath.Join(t.TempDir(), "s.db")
	st, err := store.Open(path)
	if err != nil {
		t.Fatal(err)
	}
	defer st.Close()
	old, err := sql.Open("sqlite", path+"?_pragma=secure_delete(OFF)")
	if err != nil {
		t.Fatal(err)
	}
	defer old.Close()
	for _, q := range []string{
		`INSERT INTO sites(id, domain, created) VALUES('gone', 'gone.com', 1), ('keep', 'keep.com', 1)`,
		`WITH RECURSIVE c(i) AS (SELECT 0 UNION ALL SELECT i+1 FROM c WHERE i<1999)
			INSERT INTO events(site_id, ts, type, anon_id, session_id, user_id, path)
			SELECT iif(i%2, 'gone', 'keep'), i, 'pageview', iif(i%2, 'MARK-gone', 'MARK-keep')||(i%97), iif(i%2, 'MARK-gone', 'MARK-keep')||(i%89), '', iif(i%2, '/MARK-gone', '/MARK-keep')||(i%83) FROM c`,
		`VACUUM INTO '` + path + `.pre-fold'`,
	} {
		if _, err := old.Exec(q); err != nil {
			t.Fatalf("%s: %v", q, err)
		}
	}
	r, err := Open(st.DB())
	if err != nil {
		t.Fatal(err)
	}
	left := func(f string) int {
		b, err := os.ReadFile(f)
		if err != nil {
			t.Fatal(err)
		}
		if f != path+"-wal" && !strings.Contains(string(b), "MARK-keep") {
			t.Errorf("%s lost the other site", filepath.Base(f))
		}
		return strings.Count(string(b), "gone")
	}
	if err := r.Remove("gone", true); err != nil {
		t.Fatal(err)
	}
	if n := left(path + ".pre-fold"); n > 0 {
		t.Errorf("the copy still has the deleted site %d times", n)
	}
	if left(path) == 0 {
		t.Error("nothing is left before the compact, so this test shows nothing")
	}
	// A report that is still running keeps the old content in place, and whoever asked to have it gone must hear that.
	if _, err := st.DB().Exec(`UPDATE sites SET created=2`); err != nil {
		t.Fatal(err)
	}
	report, err := st.DB().Begin()
	if err != nil {
		t.Fatal(err)
	}
	var n int
	if err := report.QueryRow(`SELECT count(*) FROM events`).Scan(&n); err != nil {
		t.Fatal(err)
	}
	if err := store.EmptyWAL(t.Context(), st.DB()); err == nil {
		t.Error("the log of a database in use was reported as empty")
	}
	if err := report.Rollback(); err != nil {
		t.Fatal(err)
	}
	if err := store.Compact(path); err != nil {
		t.Fatal(err)
	}
	if n := left(path) + left(path+"-wal"); n > 0 {
		t.Errorf("the database still has the deleted site %d times", n)
	}
}

func TestRejectedCounter(t *testing.T) {
	r, _ := open(t)
	now := time.Date(2026, 1, 1, 12, 0, 0, 0, time.UTC)
	r.now = func() time.Time { return now }
	if _, err := r.Add(Site{ID: "s", Domain: "a.com"}); err != nil {
		t.Fatal(err)
	}
	r.Reject("s")
	r.Reject("s")
	r.Reject("unknown") // not tracked: the map stays bounded by real sites
	now = now.Add(23 * time.Hour)
	r.Reject("s")
	if n := r.Rejected24h("s"); n != 3 {
		t.Fatalf("rejected = %d, want 3", n)
	}
	now = now.Add(2 * time.Hour) // first two are now older than 24h
	if n := r.Rejected24h("s"); n != 1 {
		t.Fatalf("rejected after a day = %d, want 1", n)
	}
	if n := r.Rejected24h("unknown"); n != 0 {
		t.Fatalf("unknown = %d", n)
	}
}

func TestPurgeCascades(t *testing.T) {
	r, st := open(t)
	db := st.DB()
	for _, id := range []string{"keep", "gone"} {
		if _, err := r.Add(Site{ID: id, Domain: id + ".com"}); err != nil {
			t.Fatal(err)
		}
		for _, q := range []string{
			`INSERT INTO events(site_id,ts,type) VALUES(?,1,'pageview')`,
			`INSERT INTO goals(site_id,name,kind,match,created) VALUES(?,'g','page','/',1)`,
			`INSERT INTO identity_map(site_id,anon_id,user_id,ts) VALUES(?,'a','u',1)`,
			`INSERT INTO funnels(site_id,name,window_ms,steps,created) VALUES(?,'f',1,'[]',1)`,
			`INSERT INTO notes(site_id,ts,label,created) VALUES(?,1,'n',1)`,
			`INSERT INTO shares(id,site_id,hash,pkey,state,created) VALUES(?||'-sh',?,randomblob(32),randomblob(32),'',1)`,
			`INSERT INTO api_tokens(id,name,prefix,hash,scope,site_id,created) VALUES(?||'-t',?||'-t','p',randomblob(32),'read',?,1)`,
			`INSERT INTO views(name,site_id,state,created) VALUES('v',?,'',1)`,
			`INSERT INTO crawl_hits(site_id,hour,bot,path,status,n,last_ts) VALUES(?,1,'GPTBot','/',2,1,1)`,
			`INSERT INTO crawl_batches(site_id,id,ts) VALUES(?,'0123456789abcdef',1)`,
		} {
			args := []any{id}
			for range strings.Count(q, "?") - 1 {
				args = append(args, id)
			}
			if _, err := db.Exec(q, args...); err != nil {
				t.Fatalf("%s: %v", q, err)
			}
		}
	}
	// Every table with a site_id, from the database itself, so that a new one cannot be forgotten here or in purgeTables.
	var tables []string
	rows, err := db.Query(`SELECT m.name FROM sqlite_master m, pragma_table_info(m.name) c WHERE m.type='table' AND c.name='site_id'`)
	if err != nil {
		t.Fatal(err)
	}
	for rows.Next() {
		var name string
		if err := rows.Scan(&name); err != nil {
			t.Fatal(err)
		}
		tables = append(tables, name)
	}
	if err := rows.Close(); err != nil || len(tables) < 10 {
		t.Fatalf("tables %q, %v", tables, err)
	}
	count := func(table, site string) (n int) {
		t.Helper()
		if err := db.QueryRow(`SELECT count(*) FROM `+table+` WHERE site_id=?`, site).Scan(&n); err != nil {
			t.Fatal(err)
		}
		return n
	}
	for _, table := range tables {
		if count(table, "gone") == 0 {
			t.Errorf("%s: this test adds no row", table)
		}
	}
	if err := r.Remove("gone", true); err != nil {
		t.Fatal(err)
	}
	for _, table := range tables {
		if n := count(table, "gone"); n != 0 {
			t.Errorf("%s: %d rows left", table, n)
		}
		if count(table, "keep") == 0 {
			t.Errorf("%s: other site's rows deleted", table)
		}
	}
}

func TestRejectFromRemembersHost(t *testing.T) {
	r, _ := open(t)
	if _, err := r.Add(Site{ID: "s", Domain: "a.com"}); err != nil {
		t.Fatal(err)
	}
	r.RejectFrom("s", "preview.other.app")
	if r.Rejected24h("s") != 1 || r.LastRejectedHost("s") != "preview.other.app" {
		t.Fatalf("count %d host %q", r.Rejected24h("s"), r.LastRejectedHost("s"))
	}
	r.RejectFrom("unknown", "x.com")
	if r.LastRejectedHost("unknown") != "" {
		t.Fatal("unknown site should not be tracked")
	}
}

func TestHyphenWildcardOrigins(t *testing.T) {
	r, _ := open(t)
	s, err := r.Add(Site{ID: "s", Domain: "example.com", Origins: []string{"*-Acme.vercel.app", "*--docs.netlify.app"}})
	if err != nil {
		t.Fatal(err)
	}
	if !slices.Equal(s.Origins, []string{"*-acme.vercel.app", "*--docs.netlify.app"}) {
		t.Fatalf("origins %q", s.Origins)
	}
	for host, want := range map[string]bool{
		"myapp-git-feat-x-acme.vercel.app":    true,
		"myapp-a1b2c3d4e-acme.vercel.app":     true,
		"deploy-preview-12--docs.netlify.app": true,
		"acme.vercel.app":                     false,
		"myapp-evil.vercel.app":               false,
		"x.myapp-acme.vercel.app.evil.com":    false,
	} {
		if got := r.Allowed("s", host); got != want {
			t.Errorf("Allowed(%q) = %v, want %v", host, got, want)
		}
	}
}

func TestBadProxyCounter(t *testing.T) {
	r, _ := open(t)
	now := time.Date(2026, 1, 1, 12, 0, 0, 0, time.UTC)
	r.now = func() time.Time { return now }
	if _, err := r.Add(Site{ID: "s", Domain: "a.com"}); err != nil {
		t.Fatal(err)
	}
	r.NoteBadProxy("s")
	r.NoteBadProxy("unknown")
	if r.BadProxy24h("s") != 1 || r.BadProxy24h("unknown") != 0 || r.Rejected24h("s") != 0 {
		t.Fatalf("counts %d %d %d", r.BadProxy24h("s"), r.BadProxy24h("unknown"), r.Rejected24h("s"))
	}
	now = now.Add(25 * time.Hour)
	if r.BadProxy24h("s") != 0 {
		t.Fatal("did not expire")
	}
	r.NoteBadProxy("s")
	if err := r.Remove("s", false); err != nil {
		t.Fatal(err)
	}
	if r.BadProxy24h("s") != 0 {
		t.Fatal("Remove did not clear")
	}
}

// "all" is every website in the dashboard and the API, so no new site may have that id (#275). One
// that exists keeps working, can be edited, and TRAIL_SITES may go on naming it.
func TestReservedID(t *testing.T) {
	r, st := open(t)
	if _, err := r.Add(Site{ID: "all", Domain: "all.com"}); !errors.Is(err, ErrInvalid) || !strings.Contains(err.Error(), `"all"`) {
		t.Fatalf("add all: %v, want ErrInvalid that names it", err)
	}
	if _, err := st.DB().Exec(`INSERT INTO sites(id, domain, origins, created) VALUES('all','all.com','',1)`); err != nil {
		t.Fatal(err)
	}
	r, err := Open(st.DB())
	if err != nil {
		t.Fatal(err)
	}
	if _, err := r.Add(Site{ID: "all", Domain: "all.com"}); !errors.Is(err, ErrExists) {
		t.Errorf("an existing one: %v, want ErrExists", err)
	}
	if s, err := r.Update("all", new("all.dev"), nil); err != nil || s.Domain != "all.dev" {
		t.Errorf("update: %+v %v", s, err)
	}
}

// A domain without a dot would let every host under it send events: "com" is half the web (#294).
// A site that has one from before keeps it.
func TestDomainNeedsADot(t *testing.T) {
	r, st := open(t)
	if _, err := r.Add(Site{ID: "a", Domain: "com"}); !errors.Is(err, ErrInvalid) || !strings.Contains(err.Error(), "dot") {
		t.Fatalf("add com: %v, want ErrInvalid", err)
	}
	if _, err := r.Add(Site{ID: "a", Domain: "intranet.example.com", Origins: []string{"intranet"}}); err != nil || !r.Allowed("a", "intranet") || r.Allowed("a", "x.intranet") {
		t.Errorf("a one-word host among the origins: %v", err)
	}
	if _, err := r.Update("a", new("com"), nil); !errors.Is(err, ErrInvalid) {
		t.Errorf("update to com: %v, want ErrInvalid", err)
	}
	for _, id := range []string{"loc", "old"} {
		if _, err := st.DB().Exec(`INSERT INTO sites(id, domain, origins, created) VALUES(?,?,'',1)`, id, map[string]string{"loc": "localhost", "old": "intranet"}[id]); err != nil {
			t.Fatal(err)
		}
	}
	r, err := Open(st.DB())
	if err != nil {
		t.Fatal(err)
	}
	if _, err := r.Add(Site{ID: "old", Domain: "intranet"}); !errors.Is(err, ErrExists) { // TRAIL_SITES at every start
		t.Errorf("an existing one: %v, want ErrExists", err)
	}
	if s, err := r.Update("old", new("intranet"), &[]string{"wiki"}); err != nil || len(s.Origins) != 1 || !r.Allowed("old", "app.intranet") {
		t.Errorf("other settings of an old site: %+v %v", s, err)
	}
	if _, err := r.Update("old", new("localhost"), nil); err != nil {
		t.Errorf("localhost: %v", err)
	}
	if _, err := r.Update("nope", new("com"), nil); !errors.Is(err, ErrNotFound) && !errors.Is(err, ErrInvalid) {
		t.Errorf("missing site: %v", err)
	}
}
