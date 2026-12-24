package api

import (
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"trail/internal/auth"
	"trail/internal/meta"
	"trail/internal/query"
)

func TestNotesRoutes(t *testing.T) {
	h := setup(t)
	now := time.Now().UnixMilli()
	w := send(h, http.MethodPost, "/api/notes", fmt.Sprintf(`{"site":"s","ts":%d,"label":"Launch","kind":"press"}`, now-1000))
	if w.Code != http.StatusCreated {
		t.Fatalf("create: %d %s", w.Code, w.Body)
	}
	var n meta.Note
	decodeStrict(t, w.Body.Bytes(), &n)
	if n.ID == 0 || n.Kind != "press" || n.Site != "s" {
		t.Fatalf("note %+v", n)
	}
	w = get(h, "/api/notes?site=s&range=7d")
	var list []meta.Note
	decodeStrict(t, w.Body.Bytes(), &list)
	if len(list) != 1 {
		t.Fatalf("list %s", w.Body)
	}
	for _, body := range []string{`{"site":"s","label":""}`, `{"site":"x","label":"a"}`, `{"site":"s","label":"a","kind":"bad"}`} {
		if w := send(h, http.MethodPost, "/api/notes", body); w.Code != http.StatusBadRequest {
			t.Errorf("%s: %d", body, w.Code)
		}
	}
	if got := w.Header().Get("X-Total-Count"); got != "1" {
		t.Errorf("X-Total-Count %q, want 1", got)
	}
	// Without ts a note is about now, as with add_note over MCP; a time in seconds is refused (#287).
	before := time.Now().UnixMilli()
	w = send(h, http.MethodPost, "/api/notes", `{"site":"s","label":"No time"}`)
	var dated meta.Note
	if w.Code != http.StatusCreated {
		t.Fatalf("without ts: %d %s", w.Code, w.Body)
	}
	decodeStrict(t, w.Body.Bytes(), &dated)
	if dated.TS < before || dated.TS > time.Now().UnixMilli() {
		t.Errorf("without ts: %d, want now", dated.TS)
	}
	for _, ts := range []int64{0, -5, now / 1000, now * 1000} {
		w := send(h, http.MethodPost, "/api/notes", fmt.Sprintf(`{"site":"s","ts":%d,"label":"x"}`, ts))
		if w.Code != http.StatusBadRequest || !strings.Contains(w.Body.String(), "milliseconds") {
			t.Errorf("ts %d: %d %s", ts, w.Code, w.Body)
		}
	}
	if w := send(h, http.MethodDelete, fmt.Sprintf("/api/notes/%d?site=b", n.ID), ""); w.Code != http.StatusNotFound {
		t.Errorf("delete via other site: %d", w.Code)
	}
	if w := send(h, http.MethodDelete, fmt.Sprintf("/api/notes/%d?site=s", n.ID), ""); w.Code != http.StatusNoContent {
		t.Errorf("delete: %d", w.Code)
	}
}

func TestViewsRoutes(t *testing.T) {
	h := setup(t)
	w := send(h, http.MethodPost, "/api/views", `{"name":"Mobile","site":"s","state":"range=7d&f=device:mobile"}`)
	if w.Code != http.StatusCreated {
		t.Fatalf("create: %d %s", w.Code, w.Body)
	}
	var v meta.SavedView
	decodeStrict(t, w.Body.Bytes(), &v)
	if w := send(h, http.MethodPost, "/api/views", `{"name":"Huge","site":null,"state":"a=`+strings.Repeat("x", 2100)+`"}`); w.Code != http.StatusBadRequest {
		t.Errorf("huge state: %d", w.Code)
	}
	if w := send(h, http.MethodPost, "/api/views", `{"name":"X","site":"nope","state":""}`); w.Code != http.StatusBadRequest {
		t.Errorf("unknown site: %d", w.Code)
	}
	w = get(h, "/api/views")
	var list []meta.SavedView
	decodeStrict(t, w.Body.Bytes(), &list)
	if len(list) != 1 || list[0].ID != v.ID {
		t.Fatalf("list %s", w.Body)
	}
	if w := send(h, http.MethodDelete, fmt.Sprintf("/api/views/%d", v.ID), ""); w.Code != http.StatusNoContent {
		t.Errorf("delete: %d", w.Code)
	}
}

func TestFunnelValidation(t *testing.T) {
	h := setup(t)
	steps := func(n int) string {
		parts := make([]string, n)
		for i := range parts {
			parts[i] = fmt.Sprintf(`{"kind":"page","match":"/s%d","label":""}`, i)
		}
		return "[" + strings.Join(parts, ",") + "]"
	}
	for name, body := range map[string]string{
		"1 step":     `{"site":"s","name":"a","windowMs":86400000,"steps":` + steps(1) + `}`,
		"9 steps":    `{"site":"s","name":"a","windowMs":86400000,"steps":` + steps(9) + `}`,
		"bad window": `{"site":"s","name":"a","windowMs":1234,"steps":` + steps(2) + `}`,
	} {
		if w := send(h, http.MethodPost, "/api/funnels", body); w.Code != http.StatusBadRequest {
			t.Errorf("%s: %d %s", name, w.Code, w.Body)
		}
	}
}

func TestFunnelCRUDRoutes(t *testing.T) {
	h := setup(t)
	w := send(h, http.MethodPost, "/api/funnels",
		`{"site":"s","name":"Trial","windowMs":604800000,"steps":[{"kind":"page","match":"/pricing","label":"Pricing"},{"kind":"event","match":"Signup","label":"Signup"}]}`)
	if w.Code != http.StatusCreated {
		t.Fatalf("create: %d %s", w.Code, w.Body)
	}
	var f query.Funnel
	decodeStrict(t, w.Body.Bytes(), &f)
	w = get(h, "/api/funnels?site=s")
	var list []query.Funnel
	decodeStrict(t, w.Body.Bytes(), &list)
	if len(list) != 1 || list[0].ID != f.ID || list[0].Name != "Trial" || len(list[0].Steps) != 2 || list[0].Created != f.Created {
		t.Fatalf("list %s", w.Body)
	}
	w = send(h, http.MethodPatch, fmt.Sprintf("/api/funnels/%d", f.ID),
		`{"site":"s","name":"Trial 2","windowMs":3600000,"steps":[{"kind":"page","match":"/a","label":"A"},{"kind":"page","match":"/b","label":"B"}]}`)
	if w.Code != 200 || !strings.Contains(w.Body.String(), `"Trial 2"`) {
		t.Fatalf("patch: %d %s", w.Code, w.Body)
	}
	if w := send(h, http.MethodDelete, fmt.Sprintf("/api/funnels/%d?site=b", f.ID), ""); w.Code != http.StatusNotFound {
		t.Errorf("delete via other site: %d", w.Code)
	}
	if w := send(h, http.MethodDelete, fmt.Sprintf("/api/funnels/%d?site=s", f.ID), ""); w.Code != http.StatusNoContent {
		t.Errorf("delete: %d", w.Code)
	}
}

func TestGoalPatch(t *testing.T) {
	h := setup(t)
	w := send(h, http.MethodPost, "/api/goals", `{"site":"s","name":"A","kind":"page","match":"/a"}`)
	var g query.Goal
	_ = json.Unmarshal(w.Body.Bytes(), &g)
	w = send(h, http.MethodPatch, fmt.Sprintf("/api/goals/%d", g.ID), `{"site":"s","name":"A2","kind":"event","match":"Signup"}`)
	if w.Code != 200 || !strings.Contains(w.Body.String(), `"A2"`) {
		t.Fatalf("patch: %d %s", w.Code, w.Body)
	}
	if w := send(h, http.MethodPatch, "/api/goals/999", `{"site":"s","name":"Z","kind":"page","match":"/z"}`); w.Code != http.StatusNotFound {
		t.Errorf("patch unknown: %d", w.Code)
	}
}

func TestDeleteViewTokenSiteScope(t *testing.T) {
	h := setup(t)
	w := send(h, http.MethodPost, "/api/views", `{"name":"B","site":"b","state":""}`)
	if w.Code != http.StatusCreated {
		t.Fatalf("create: %d %s", w.Code, w.Body)
	}
	var v meta.SavedView
	decodeStrict(t, w.Body.Bytes(), &v)
	del := func(site string) int {
		r := httptest.NewRequest(http.MethodDelete, fmt.Sprintf("/api/views/%d", v.ID), nil)
		r = r.WithContext(auth.WithToken(r.Context(), auth.Token{ID: "t", Scope: meta.ScopeWrite, Site: site}))
		rec := httptest.NewRecorder()
		h.ServeHTTP(rec, r)
		return rec.Code
	}
	if c := del("s"); c != http.StatusNotFound {
		t.Fatalf("other site's token: %d", c)
	}
	if c := del("b"); c != http.StatusNoContent {
		t.Fatalf("own site's token: %d", c)
	}
}

// Requests sent together cannot get past the limits on goals, funnels and saved views (#285): the
// count and the insert were two steps, and everyone counted before anyone inserted.
func TestLimitsHoldForRequestsSentTogether(t *testing.T) {
	h := setup(t)
	for _, c := range []struct {
		list, create string
		body         string // %d makes the name unique
		most         int
	}{
		{"/api/goals?site=s", "/api/goals", `{"site":"s","name":"G%d","kind":"page","match":"/"}`, 50},
		{"/api/funnels?site=s", "/api/funnels", `{"site":"s","name":"F%d","windowMs":3600000,"steps":[{"kind":"page","match":"/"},{"kind":"page","match":"/x"}]}`, 20},
		{"/api/views", "/api/views", `{"name":"V%d","site":null,"state":"range=7d"}`, 50},
	} {
		var wg sync.WaitGroup
		var made atomic.Int32
		start := make(chan struct{})
		for i := range c.most + 30 {
			wg.Go(func() {
				<-start
				switch w := send(h, http.MethodPost, c.create, fmt.Sprintf(c.body, i)); w.Code {
				case http.StatusCreated:
					made.Add(1)
				case http.StatusBadRequest:
					if !strings.Contains(w.Body.String(), fmt.Sprintf("at most %d", c.most)) {
						t.Errorf("%s: %s", c.create, w.Body)
					}
				default:
					t.Errorf("%s: %d %s", c.create, w.Code, w.Body)
				}
			})
		}
		close(start)
		wg.Wait()
		var rows []json.RawMessage
		if err := json.Unmarshal(get(h, c.list).Body.Bytes(), &rows); err != nil || len(rows) != c.most || int(made.Load()) != c.most {
			t.Errorf("%s: %d rows and %d created, want %d (%v)", c.create, len(rows), made.Load(), c.most, err)
		}
	}
}
