package api

import (
	"errors"
	"fmt"
	"net/http"
	"strconv"

	"trail/internal/auth"
	"trail/internal/query"
)

// list is a report result plus its total row count (sent as X-Total-Count).
type list struct {
	rows  any
	total int
}

// reportRoutes wires the v3 report routes of plan §0.4 to their query functions.
func (s *server) reportRoutes(mux *http.ServeMux) {
	mux.HandleFunc("GET /api/stats", s.handleWindow(func(p query.Params, r *http.Request) (any, error) {
		st, err := query.Stats(s.q(r), p)
		if err != nil {
			return nil, err
		}
		if p.Site != "all" {
			n, configured, err := query.CrawlTotal(s.q(r), p)
			switch {
			case errors.Is(err, query.ErrNotImplemented):
			case err != nil:
				return nil, err
			case configured:
				st.BotRequests = &n
			}
		}
		return st, nil
	}))
	mux.HandleFunc("GET /api/series", s.handleWindow(func(p query.Params, r *http.Request) (any, error) {
		return query.Series(s.q(r), p, r.URL.Query().Get("metric"), r.URL.Query().Get("extras") == "1")
	}))
	mux.HandleFunc("GET /api/breakdown", s.handleWindow(func(p query.Params, r *http.Request) (any, error) {
		q := r.URL.Query()
		if err := noSort(p); err != nil {
			return nil, err
		}
		rows, total, err := query.BreakdownPage(s.q(r), p, q.Get("dim"), q.Get("q"))
		return list{rows, total}, err
	}))
	mux.HandleFunc("GET /api/sites/summary", s.handleAll(func(p query.Params, r *http.Request) (any, error) {
		return query.SitesSummary(s.q(r), p, s.visibleSiteIDs(r))
	}))
	mux.HandleFunc("GET /api/changes", s.handle(func(p query.Params, r *http.Request) (any, error) {
		return query.Changes(s.q(r), p)
	}))
	mux.HandleFunc("GET /api/heatmap", s.handle(func(p query.Params, r *http.Request) (any, error) {
		return query.Heatmap(s.q(r), p)
	}))
	mux.HandleFunc("GET /api/live", s.handle(func(p query.Params, r *http.Request) (any, error) {
		return query.Live(s.q(r), p)
	}))
	mux.HandleFunc("GET /api/visitors", s.handle(func(p query.Params, r *http.Request) (any, error) {
		rows, total, err := query.Visitors(s.q(r), p, r.URL.Query().Get("q"))
		if inShare(r.Context()) {
			for i := range rows {
				rows[i].VisitsAll = rows[i].Visits // how often they came outside the range is not the link's to tell
			}
		}
		return list{rows, total}, err
	}))
	mux.HandleFunc("GET /api/sessions", s.handle(func(p query.Params, r *http.Request) (any, error) {
		rows, total, err := query.Sessions(s.q(r), p, r.URL.Query().Get("person"))
		return list{rows, total}, err
	}))
	mux.HandleFunc("GET /api/journey", s.handle(func(p query.Params, r *http.Request) (any, error) {
		person := r.URL.Query().Get("person")
		if person == "" {
			return nil, fmt.Errorf("%w: person is required", errBadRequest)
		}
		goals, err := query.ListGoals(s.q(r), p.Site)
		if err != nil {
			return nil, err
		}
		lim := query.DefaultJourney
		lim.Session = r.URL.Query().Get("session")
		js, err := query.JourneyPart(s.q(r), p.Site, person, goals, lim)
		if err != nil {
			return nil, err
		}
		// A share link's viewer sees only what is inside the link's range, env and filters;
		// the dashboard keeps the person's whole history.
		if inShare(r.Context()) {
			return query.KeepSessions(s.q(r), p, js)
		}
		return js, nil
	}))
	mux.HandleFunc("GET /api/acquisition", s.handle(func(p query.Params, r *http.Request) (any, error) {
		return query.Acquisition(s.q(r), p)
	}))
	mux.HandleFunc("GET /api/campaigns", s.handle(func(p query.Params, r *http.Request) (any, error) {
		if err := noSort(p); err != nil {
			return nil, err
		}
		rows, total, err := query.CampaignsPage(s.q(r), p)
		return list{rows, total}, err
	}))
	mux.HandleFunc("GET /api/ai-referrals", s.handle(func(p query.Params, r *http.Request) (any, error) {
		if err := onePage(p); err != nil {
			return nil, err
		}
		return query.AIReferrals(s.q(r), p)
	}))
	mux.HandleFunc("GET /api/events", s.handle(func(p query.Params, r *http.Request) (any, error) {
		if err := onePage(p); err != nil {
			return nil, err
		}
		return query.EventCatalogue(s.q(r), p)
	}))
	mux.HandleFunc("GET /api/events/detail", s.handle(func(p query.Params, r *http.Request) (any, error) {
		name := r.URL.Query().Get("name")
		if name == "" {
			return nil, fmt.Errorf("%w: name is required", errBadRequest)
		}
		return query.EventDetail(s.q(r), p, name)
	}))
	mux.HandleFunc("GET /api/goals/report", s.handle(func(p query.Params, r *http.Request) (any, error) {
		if err := onePage(p); err != nil {
			return nil, err
		}
		return query.GoalReport(s.q(r), p)
	}))
	mux.HandleFunc("GET /api/goals/{id}/detail", s.handle(func(p query.Params, r *http.Request) (any, error) {
		id, err := pathID(r)
		if err != nil {
			return nil, err
		}
		return query.GoalDetail(s.q(r), p, id)
	}))
	mux.HandleFunc("GET /api/paths", s.handle(func(p query.Params, r *http.Request) (any, error) {
		id, err := strconv.ParseInt(r.URL.Query().Get("goal"), 10, 64)
		if err != nil {
			return nil, fmt.Errorf("%w: goal must be the id of a goal", errBadRequest)
		}
		return query.PathsToGoal(s.q(r), p, id)
	}))
	mux.HandleFunc("GET /api/funnels/{id}/report", s.handle(func(p query.Params, r *http.Request) (any, error) {
		id, err := s.funnelID(p, r)
		if err != nil {
			return nil, err
		}
		return query.FunnelReport(s.q(r), p, id)
	}))
	mux.HandleFunc("GET /api/funnels/{id}/dropoff", s.handle(func(p query.Params, r *http.Request) (any, error) {
		id, err := s.funnelID(p, r)
		if err != nil {
			return nil, err
		}
		step, err := strconv.Atoi(r.URL.Query().Get("step"))
		if err != nil || step < 0 {
			return nil, fmt.Errorf("%w: step must be the number of a step, from 1", errBadRequest)
		}
		if err := noSort(p); err != nil {
			return nil, err
		}
		rows, total, err := query.FunnelDropoff(s.q(r), p, id, step)
		return list{rows, total}, err
	}))
	mux.HandleFunc("GET /api/revenue", s.handle(func(p query.Params, r *http.Request) (any, error) {
		return query.Revenue(s.q(r), p)
	}))
	mux.HandleFunc("GET /api/revenue/breakdown", s.handle(func(p query.Params, r *http.Request) (any, error) {
		if err := onePage(p); err != nil {
			return nil, err
		}
		return query.RevenueBreakdown(s.q(r), p, r.URL.Query().Get("dim"))
	}))
	mux.HandleFunc("GET /api/crawlers", s.handle(func(p query.Params, r *http.Request) (any, error) {
		return query.Crawlers(s.q(r), p)
	}))
	mux.HandleFunc("GET /api/delivery", s.handle(func(p query.Params, r *http.Request) (any, error) {
		return query.Delivery(s.q(r), p)
	}))
	// AI agents plan §0.5.
	mux.HandleFunc("GET /api/ai-visibility", s.handle(func(p query.Params, r *http.Request) (any, error) {
		return query.AIVisibility(s.q(r), p)
	}))
	mux.HandleFunc("GET /api/agents", s.handle(func(p query.Params, r *http.Request) (any, error) {
		return query.Agents(s.q(r), p)
	}))
	mux.HandleFunc("GET /api/ai-setup", s.aiSetup)
}

// noSort refuses sort on a list that has one order. The caller would take the first rows for the
// top ones by the column it named.
func noSort(p query.Params) error {
	if p.Sort != "" {
		return fmt.Errorf("%w: sort works on visitors and sessions only", errBadRequest)
	}
	return nil
}

// onePage is noSort for a list that comes whole: a second page would be the first one again.
func onePage(p query.Params) error {
	if p.Offset > 0 {
		return fmt.Errorf("%w: offset does not work here: this route sends all its rows at once", errBadRequest)
	}
	return noSort(p)
}

// funnelID parses {id} and checks the funnel exists for the site (404 otherwise).
func (s *server) funnelID(p query.Params, r *http.Request) (int64, error) {
	id, err := pathID(r)
	if err != nil {
		return 0, err
	}
	if _, err := query.GetFunnel(s.q(r), p.Site, id); err != nil {
		return 0, err
	}
	return id, nil
}

// pathID parses the {id} path segment.
func pathID(r *http.Request) (int64, error) {
	id, err := strconv.ParseInt(r.PathValue("id"), 10, 64)
	if err != nil || id <= 0 {
		return 0, fmt.Errorf("%w: the id in the path must be a number above 0", errBadRequest)
	}
	return id, nil
}

// visibleSiteIDs is every site id, or only the bearer token's site.
func (s *server) visibleSiteIDs(r *http.Request) []string {
	ids := []string{}
	t, scoped := auth.TokenFrom(r.Context())
	for _, site := range s.sites.List() {
		if scoped && t.Site != "" && t.Site != site.ID {
			continue
		}
		ids = append(ids, site.ID)
	}
	return ids
}
