package api

import (
	"net/http"
	"path/filepath"
	"testing"
	"time"

	"trail/internal/sites"
	"trail/internal/store"
)

// One Purchase without props and two with an absurd amount must not take down the site list or
// any report route (#18, #397).
func TestBadPurchasesBreakNoRoute(t *testing.T) {
	st, err := store.Open(filepath.Join(t.TempDir(), "a.db"))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = st.Close() })
	now := time.Now().UnixMilli()
	ev := func(typ, name, props string, age int64) store.Event {
		return store.Event{SiteID: "s", Type: typ, Name: name, Props: props, AnonID: "A", SessionID: "x", Path: "/", TS: now - age, Env: "production",
			UTMSource: "news", UTMCampaign: "launch"}
	}
	for _, e := range []store.Event{
		ev("pageview", "", "", 5000),
		ev("event", "Purchase", "", 4000),
		ev("event", "Purchase", `{"amount":1e30}`, 3000),
		ev("event", "Purchase", `{"amount":1e30}`, 2000),
		ev("event", "purchase", `{"amount":"abc","currency":7}`, 1000),
	} {
		st.Enqueue(e)
	}
	if err := st.Flush(); err != nil {
		t.Fatal(err)
	}
	reg, err := sites.Open(st.DB())
	if err != nil {
		t.Fatal(err)
	}
	for id, d := range map[string]string{"s": "example.com", "b": "b.com"} {
		if _, err := reg.Add(sites.Site{ID: id, Domain: d}); err != nil {
			t.Fatal(err)
		}
	}
	h := New(st.DB(), reg, time.UTC)
	for _, u := range []string{
		"/api/sites", "/api/sites/s/status", "/api/sites/summary?site=all&range=7d",
		"/api/stats?site=s&range=7d", "/api/series?site=s&range=7d&metric=revenue&extras=1", "/api/series?site=s&range=today&metric=visitors&extras=1",
		"/api/breakdown?site=s&range=7d&dim=source", "/api/breakdown?site=s&range=7d&dim=channel", "/api/breakdown?site=s&range=7d&dim=utm_campaign",
		"/api/breakdown?site=s&range=7d&dim=country", "/api/breakdown?site=s&range=7d&dim=event",
		"/api/sessions?site=s&range=7d", "/api/visitors?site=s&range=7d", "/api/journey?site=s&person=A", "/api/campaigns?site=s&range=7d",
		"/api/changes?site=s&range=7d", "/api/revenue?site=s&range=7d", "/api/revenue/breakdown?site=s&range=7d&dim=source",
		"/api/events?site=s&range=7d", "/api/events/detail?site=s&range=7d&name=Purchase", "/api/sessions?site=s&range=7d&format=csv",
	} {
		if w := get(h, u); w.Code != http.StatusOK {
			t.Errorf("%s: status %d: %s", u, w.Code, w.Body)
		}
	}
}
