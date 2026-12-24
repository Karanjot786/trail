package query

import (
	"fmt"
	"testing"
	"time"

	"trail/internal/store"
)

// A person can be a login that a whole office uses. Their journey lists where they came from and the latest visits,
// and says what it leaves out.
func TestLongJourneyIsCut(t *testing.T) {
	var evs []store.Event
	for i := range 400 { // 400 visits with 20 steps each
		sid := fmt.Sprintf("s%d", i)
		for k := range 20 {
			evs = append(evs, pv("A", sid, fmt.Sprintf("/p%d", k), t0+int64(i)*hour+int64(k)*1000))
		}
		evs = append(evs, engage("A", sid, t0+int64(i)*hour+30_000, 9000))
	}
	db := fixture(t, evs...)
	check := func(js []JourneySession, wantLen, wantSteps int) {
		t.Helper()
		steps, visit := 0, 0
		for _, j := range js {
			steps += len(j.Steps)
			visit += j.Skipped + 1
			if j.Visit != visit {
				t.Errorf("%s is visit %d, but %d were listed or skipped up to it", j.SessionID, j.Visit, visit)
			}
		}
		if len(js) != wantLen || steps != wantSteps || visit != 400 {
			t.Errorf("%d visits, %d steps, %d in all", len(js), steps, visit)
		}
		if js[0].SessionID != "s0" || js[len(js)-1].SessionID != "s399" || js[len(js)-1].DurationMs != 30_000 {
			t.Errorf("from %s to %s, %d ms", js[0].SessionID, js[len(js)-1].SessionID, js[len(js)-1].DurationMs)
		}
	}
	js, err := Journey(db, "s", "A", nil)
	if err != nil {
		t.Fatal(err)
	}
	check(js, 200, 4000) // the visits run out first

	lim := JourneyLimit{Sessions: 50, Steps: 100, PerVisit: 20, Session: "s7"}
	if js, err = JourneyPart(db, "s", "A", nil, lim); err != nil {
		t.Fatal(err)
	}
	check(js, 5, 100) // the steps run out first; a visit asked for by its id is there
	if js[1].SessionID != "s7" || js[1].Skipped != 6 || js[2].Skipped != 389 {
		t.Errorf("the asked visit: %+v", js[1])
	}
	lim.Session = "nope"
	if js, err = JourneyPart(db, "s", "A", nil, lim); err != nil || len(js) != 5 {
		t.Errorf("an unknown visit: %d, %v", len(js), err)
	}
}

// One endless visit is listed with its first steps.
func TestLongVisitIsCut(t *testing.T) {
	var evs []store.Event
	for k := range 700 {
		evs = append(evs, pv("K", "kiosk", fmt.Sprintf("/p%d", k), t0+int64(k)*1000))
	}
	evs = append(evs, store.Event{Type: "engage", AnonID: "K", SessionID: "kiosk", Path: "/p699", TS: t0 + 705_000, EngagedMs: 5000})
	js, err := Journey(fixture(t, evs...), "s", "K", nil)
	if err != nil {
		t.Fatal(err)
	}
	if len(js) != 1 || len(js[0].Steps) != 500 || js[0].MoreSteps < 200 || js[0].DurationMs != 705_000 {
		t.Fatalf("%d visits, %d steps, %d more, %d ms", len(js), len(js[0].Steps), js[0].MoreSteps, js[0].DurationMs)
	}
	for _, s := range js[0].Steps {
		if s.EngagedMs != 0 {
			t.Errorf("%s has the reading time of a page that is not listed", s.Path)
		}
	}
}

func TestLiveListsAreShort(t *testing.T) {
	now := t0 + minute
	var evs []store.Event
	for i := range 300 {
		e := pv(fmt.Sprintf("A%d", i), fmt.Sprintf("s%d", i), fmt.Sprintf("/p%d", i), t0+int64(i))
		e.RefHost, e.Country = fmt.Sprintf("site%d.example", i), "IN"
		evs = append(evs, e)
	}
	evs = append(evs, pv("B", "sb", "/p7", t0)) // the most viewed page
	p := around()
	p.Now = time.UnixMilli(now)
	l, err := Live(fixture(t, evs...), p)
	if err != nil {
		t.Fatal(err)
	}
	if len(l.Pages) != 50 || l.PagesTotal != 300 || l.Pages[0].Key != "/p7" {
		t.Errorf("%d of %d pages, first %+v", len(l.Pages), l.PagesTotal, l.Pages[0])
	}
	if len(l.Sources) != 50 || l.SourcesTotal != 301 {
		t.Errorf("%d of %d sources", len(l.Sources), l.SourcesTotal)
	}
	if l.Active != 301 || len(l.Countries) != 1 {
		t.Errorf("active %d, countries %v", l.Active, l.Countries)
	}
}
