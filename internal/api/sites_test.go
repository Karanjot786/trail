package api

import (
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"

	"trail/internal/auth"
	"trail/internal/query"
	"trail/internal/sites"
	"trail/internal/store"
)

type siteRow struct {
	ID          string   `json:"id"`
	Domain      string   `json:"domain"`
	Origins     []string `json:"origins"`
	Created     int64    `json:"created"`
	LastEventAt *int64   `json:"lastEventAt"`
	Events24h   int      `json:"events24h"`
	Features    struct {
		Revenue  bool   `json:"revenue"`
		Crawlers bool   `json:"crawlers"`
		Currency string `json:"currency"`
	} `json:"features"`
}

func TestAPISitesList(t *testing.T) {
	h := setup(t)
	w := get(h, "/api/sites")
	var rows []siteRow
	decodeStrict(t, w.Body.Bytes(), &rows)
	if len(rows) != 2 || rows[0].ID != "b" || rows[1].ID != "s" {
		t.Fatalf("rows %+v", rows)
	}
	b, s := rows[0], rows[1]
	if b.LastEventAt != nil || b.Events24h != 0 || b.Origins == nil {
		t.Errorf("empty site %+v (origins must be [] not null)", b)
	}
	if s.LastEventAt == nil || s.Events24h != 1 || s.Domain != "example.com" || s.Created == 0 {
		t.Errorf("site with an event %+v", s)
	}
	if !strings.Contains(w.Body.String(), `"lastEventAt":null`) {
		t.Errorf("want lastEventAt null in %s", w.Body)
	}
}

func TestAPISiteCreate(t *testing.T) {
	h := setup(t)
	w := send(h, http.MethodPost, "/api/sites", `{"id":"blog","domain":"Blog.dev","origins":["*.vercel.app"]}`)
	if w.Code != http.StatusCreated {
		t.Fatalf("create: %d %s", w.Code, w.Body)
	}
	var s siteRow
	decodeStrict(t, w.Body.Bytes(), &s)
	if s.ID != "blog" || s.Domain != "blog.dev" || len(s.Origins) != 1 || s.LastEventAt != nil {
		t.Fatalf("created %+v", s)
	}
	if w := send(h, http.MethodPost, "/api/sites", `{"id":"blog","domain":"x.dev"}`); w.Code != http.StatusConflict {
		t.Errorf("duplicate: %d", w.Code)
	}
	for _, body := range []string{
		`{"id":"Bad Id","domain":"x.dev"}`,
		`{"id":"ok","domain":"https://x.dev"}`,
		`{"id":"ok","domain":"x.dev","origins":["https://y.dev"]}`,
		`{"id":"ok","domain":"x.dev","extra":1}`,
		`{"id":"ok"`,
	} {
		if w := send(h, http.MethodPost, "/api/sites", body); w.Code != http.StatusBadRequest {
			t.Errorf("%s: %d, want 400", body, w.Code)
		}
	}
	for _, ct := range []string{"text/plain", "", "application/x-www-form-urlencoded"} {
		if w := sendCT(h, "/api/sites", ct, `{"id":"ct","domain":"ct.dev"}`); w.Code != http.StatusUnsupportedMediaType {
			t.Errorf("Content-Type %q: %d, want 415", ct, w.Code)
		}
	}
	if strings.Contains(get(h, "/api/sites").Body.String(), `"ct"`) {
		t.Error("a non-JSON post created a site")
	}
	// The new site is usable by the report API at once.
	if w := get(h, "/api/stats?site=blog"); w.Code != 200 {
		t.Errorf("stats for new site: %d %s", w.Code, w.Body)
	}
}

func TestAPISitePatch(t *testing.T) {
	h := setup(t)
	w := send(h, http.MethodPatch, "/api/sites/s", `{"origins":["*.vercel.app","staging.io"]}`)
	if w.Code != 200 {
		t.Fatalf("patch: %d %s", w.Code, w.Body)
	}
	var s siteRow
	decodeStrict(t, w.Body.Bytes(), &s)
	if s.Domain != "example.com" || len(s.Origins) != 2 {
		t.Fatalf("patched %+v", s)
	}
	if w := send(h, http.MethodPatch, "/api/sites/s", `{"domain":"new.com"}`); w.Code != 200 || !strings.Contains(w.Body.String(), `"staging.io"`) {
		t.Errorf("domain-only patch dropped origins: %d %s", w.Code, w.Body)
	}
	if w := send(h, http.MethodPatch, "/api/sites/nope", `{"domain":"x.com"}`); w.Code != http.StatusNotFound {
		t.Errorf("missing: %d", w.Code)
	}
	if w := send(h, http.MethodPatch, "/api/sites/s", `{"domain":"x.com/path"}`); w.Code != http.StatusBadRequest {
		t.Errorf("bad domain: %d", w.Code)
	}
	req := send(h, http.MethodPatch, "/api/sites/s", "")
	if req.Code != http.StatusUnsupportedMediaType {
		t.Errorf("patch without JSON type: %d", req.Code)
	}
}

// A site that only bots visited has no visits yet, in the list as in its install check.
func TestSiteActivityLeavesBotsOut(t *testing.T) {
	f := newShareFixtureWith(t, store.Event{SiteID: "bots", Type: "pageview", AnonID: "b", SessionID: "b", Path: "/", IsBot: true})
	reg, err := sites.Open(f.db)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := reg.Add(sites.Site{ID: "bots", Domain: "bots.example.com"}); err != nil {
		t.Fatal(err)
	}
	w := get(New(f.db, reg, time.UTC), "/api/sites/bots/status")
	if !strings.Contains(w.Body.String(), `"lastEventAt":null,"events24h":0`) {
		t.Errorf("only bots: %s", w.Body)
	}
}

// The id of a website whose data is still being deleted is free again soon. A taken one never is, so a client must be able
// to tell the two apart.
func TestAPISiteAddDuringPurge(t *testing.T) {
	st, err := store.Open(filepath.Join(t.TempDir(), "a.db"))
	if err != nil {
		t.Fatal(err)
	}
	defer st.Close()
	if _, err := st.DB().Exec(`INSERT INTO settings(key, value) VALUES('purge:gone', '1')`); err != nil {
		t.Fatal(err)
	}
	reg, err := sites.Open(st.DB())
	if err != nil {
		t.Fatal(err)
	}
	h := New(st.DB(), reg, time.UTC)
	add := func(id string) *httptest.ResponseRecorder {
		return send(h, http.MethodPost, "/api/sites", `{"id":"`+id+`","domain":"example.com"}`)
	}
	if w := add("gone"); w.Code != http.StatusConflict || w.Header().Get("Retry-After") == "" {
		t.Errorf("during the purge: %d, Retry-After %q", w.Code, w.Header().Get("Retry-After"))
	}
	add("s")
	if w := add("s"); w.Code != http.StatusConflict || w.Header().Get("Retry-After") != "" {
		t.Errorf("a taken id: %d, Retry-After %q", w.Code, w.Header().Get("Retry-After"))
	}
}

func TestAPISiteDelete(t *testing.T) {
	h := setup(t)
	if w := send(h, http.MethodDelete, "/api/sites/s", ""); w.Code != http.StatusNoContent {
		t.Fatalf("delete: %d %s", w.Code, w.Body)
	}
	if w := get(h, "/api/stats?site=s"); w.Code != http.StatusBadRequest {
		t.Errorf("deleted site still served: %d", w.Code)
	}
	// purge=0 kept the data: re-adding the site brings it back.
	send(h, http.MethodPost, "/api/sites", `{"id":"s","domain":"example.com"}`)
	if w := get(h, "/api/sites"); !strings.Contains(w.Body.String(), `"events24h":1`) {
		t.Errorf("soft delete lost data: %s", w.Body)
	}
	if w := send(h, http.MethodDelete, "/api/sites/s?purge=1", ""); w.Code != http.StatusNoContent {
		t.Fatalf("purge: %d", w.Code)
	}
	send(h, http.MethodPost, "/api/sites", `{"id":"s","domain":"example.com"}`)
	if w := get(h, "/api/sites"); strings.Contains(w.Body.String(), `"events24h":1`) {
		t.Errorf("purge kept events: %s", w.Body)
	}
	if w := send(h, http.MethodDelete, "/api/sites/nope", ""); w.Code != http.StatusNotFound {
		t.Errorf("missing: %d", w.Code)
	}
	if w := send(h, http.MethodDelete, "/api/sites/b?purge=yes", ""); w.Code != http.StatusBadRequest {
		t.Errorf("bad purge: %d", w.Code)
	}
}

func TestAPISiteStatus(t *testing.T) {
	h, reg := setupReg(t)
	reg.Reject("s")
	reg.Reject("s")
	w := get(h, "/api/sites/s/status")
	var st query.SiteStatus
	decodeStrict(t, w.Body.Bytes(), &st)
	if st.LastEventAt == nil || st.Events24h != 1 || st.Rejected24h != 2 {
		t.Fatalf("status %s", w.Body)
	}
	if st.Geo == nil || st.Geo.Source != "db" || st.Geo.Share != 1 {
		t.Fatalf("geo %s", w.Body)
	}
	w = get(h, "/api/sites/b/status")
	var raw map[string]any
	_ = json.Unmarshal(w.Body.Bytes(), &raw)
	if v, ok := raw["geo"]; raw["lastEventAt"] != nil || raw["events24h"] != float64(0) || raw["rejected24h"] != float64(0) || !ok || v != nil {
		t.Errorf("empty status %s", w.Body)
	}
	if w := get(h, "/api/sites/nope/status"); w.Code != http.StatusNotFound {
		t.Errorf("missing: %d", w.Code)
	}
}

// A token for one site gets the same answer for a site that exists and one that does not, so it
// cannot find out which other sites there are (#75).
func TestSiteTokenCannotFindOtherSites(t *testing.T) {
	h, reg := setupReg(t)
	if _, err := reg.Add(sites.Site{ID: "other", Domain: "other.com"}); err != nil {
		t.Fatal(err)
	}
	ask := func(url string) string {
		r := httptest.NewRequest(http.MethodGet, url, nil)
		w := httptest.NewRecorder()
		h.ServeHTTP(w, r.WithContext(auth.WithToken(r.Context(), auth.Token{ID: "t", Scope: "read", Site: "s"})))
		return fmt.Sprint(w.Code, " ", w.Body)
	}
	for _, url := range []string{"/api/stats?site=%s", "/api/goals?site=%s", "/api/funnels?site=%s", "/api/sites/%s/status", "/api/sites/%s/check"} {
		there, not := ask(fmt.Sprintf(url, "other")), ask(fmt.Sprintf(url, "nope"))
		if there != not || !strings.HasPrefix(there, "403") {
			t.Errorf("%s: %q for a site that exists, %q for one that does not", url, there, not)
		}
	}
}

// An upgrade backup that cannot be cleaned keeps the website, and the answer says what to do (#373).
func TestAPISitePurgeNamesABackupItCannotClean(t *testing.T) {
	path := filepath.Join(t.TempDir(), "a.db")
	st, err := store.Open(path)
	if err != nil {
		t.Fatal(err)
	}
	defer st.Close()
	reg, err := sites.Open(st.DB())
	if err != nil {
		t.Fatal(err)
	}
	if _, err := reg.Add(sites.Site{ID: "s", Domain: "example.com"}); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(path+".pre-fold", []byte(strings.Repeat("damaged ", 200)), 0o600); err != nil {
		t.Fatal(err)
	}
	h := New(st.DB(), reg, time.UTC)
	if w := send(h, http.MethodDelete, "/api/sites/s?purge=1", ""); w.Code != http.StatusInternalServerError || !strings.Contains(w.Body.String(), ".pre-fold") {
		t.Errorf("purge: %d %s", w.Code, w.Body)
	}
	if _, ok := reg.Get("s"); !ok {
		t.Error("the website is gone, its data in the backup is not")
	}
	if os.Geteuid() == 0 {
		return // root may write every file
	}
	if err := os.Remove(path + ".pre-fold"); err != nil {
		t.Fatal(err)
	}
	if _, err := st.DB().Exec(`VACUUM INTO ?`, path+".pre-fold"); err != nil {
		t.Fatal(err)
	}
	if err := os.Chmod(path+".pre-fold", 0o400); err != nil {
		t.Fatal(err)
	}
	if w := send(h, http.MethodDelete, "/api/sites/s?purge=1", ""); w.Code != http.StatusInternalServerError || !strings.Contains(w.Body.String(), ".pre-fold") {
		t.Errorf("purge with a backup that may not be written: %d %s", w.Code, w.Body)
	}
}

// Two people edit one site at the same moment, one its domain and one its origins. Both got 200, but the later
// write put back the other column from an old copy.
func TestAPIParallelSiteEditsKeepBoth(t *testing.T) {
	h, reg := setupReg(t)
	for round := range 100 {
		send(h, http.MethodPatch, "/api/sites/s", `{"domain":"example.com","origins":[]}`)
		var wg sync.WaitGroup
		for _, body := range []string{`{"domain":"new.com"}`, `{"origins":["*.vercel.app"]}`} {
			wg.Go(func() {
				if w := send(h, http.MethodPatch, "/api/sites/s", body); w.Code != http.StatusOK {
					t.Errorf("%s: %d %s", body, w.Code, w.Body)
				}
			})
		}
		wg.Wait()
		if s, _ := reg.Get("s"); s.Domain != "new.com" || len(s.Origins) != 1 {
			t.Fatalf("round %d: %+v", round, s)
		}
	}
}
