package query

import (
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"sort"
	"strings"
)

// ErrBadRequest is returned for a request that names something out of range (a funnel step, for example).
var ErrBadRequest = errors.New("bad request")

// funnelRun is how far one person got: the time each reached step was matched.
type funnelRun struct {
	person string
	ident  bool   // the person is identified (a user id)
	path   string // the page of the last matched step
	at     []int64
}

// sourceUnknown is the source of a drop-off row for a person with no pageview in the range: the
// range does not hold the page they arrived on. An empty source would read "Came directly".
const sourceUnknown = "(not known)"

// stepMatches reports whether a pageview or event row satisfies step s.
func stepMatches(s FunnelStep, typ, path, name string) bool {
	if s.Kind == "event" {
		return (typ == "event" || typ == "form") && name == s.Match
	}
	if typ != "pageview" {
		return false
	}
	if prefix, ok := strings.CutSuffix(s.Match, "*"); ok {
		return strings.HasPrefix(path, prefix)
	}
	return path == s.Match
}

// funnelRuns walks every person's matching rows in time order. A person enters at their first step-1
// match in the window; each later step must follow in order within WindowMs of that entry.
func funnelRuns(db DB, p Params, f Funnel) ([]funnelRun, error) {
	runs := []funnelRun{}
	if len(f.Steps) == 0 {
		return runs, nil
	}
	cte, args, err := base(p)
	if err != nil {
		return nil, err
	}
	conds := make([]string, len(f.Steps))
	for i, s := range f.Steps {
		w, wargs := goalWhere(Goal{Kind: s.Kind, Match: s.Match})
		conds[i] = "(" + w + ")"
		args = append(args, wargs...)
	}
	var cur *funnelRun
	done := false
	err = forRows(db, cte+`SELECT person, ts, type, path, name, ident FROM ev WHERE `+strings.Join(conds, " OR ")+
		` ORDER BY person, ts, id`, args, func(r *sql.Rows) error {
		var person, typ, path, name string
		var ts int64
		var ident bool
		if err := r.Scan(&person, &ts, &typ, &path, &name, &ident); err != nil {
			return err
		}
		if cur == nil || cur.person != person {
			runs = append(runs, funnelRun{person: person, ident: ident})
			cur, done = &runs[len(runs)-1], false
		}
		next := len(cur.at)
		if done || next == len(f.Steps) || !stepMatches(f.Steps[next], typ, path, name) {
			return nil
		}
		if next > 0 && ts-cur.at[0] > f.WindowMs {
			done = true // the window closed before this step
			return nil
		}
		cur.at, cur.path = append(cur.at, ts), path
		return nil
	})
	if err != nil {
		return nil, fmt.Errorf("funnel: %w", err)
	}
	out := runs[:0]
	for _, r := range runs {
		if len(r.at) > 0 {
			out = append(out, r)
		}
	}
	return out, nil
}

// FunnelReport runs funnel id over the window: people reaching each step, people who left after it,
// conversion from the start and from the previous step, the median time from the previous step and
// the biggest drop (ties go to the earlier step).
func FunnelReport(db DB, p Params, id int64) (FunnelReportResult, error) {
	res := FunnelReportResult{Window: p.Win, Steps: []FunnelStepResult{}}
	if err := needSite(p); err != nil {
		return res, err
	}
	f, err := GetFunnel(db, p.Site, id)
	if err != nil {
		return res, err
	}
	res.Funnel = f
	runs, err := funnelRuns(db, p, f)
	if err != nil {
		return res, err
	}
	n := len(f.Steps)
	reached := make([]int, n)
	gaps := make([][]int64, n)
	for _, r := range runs {
		if privateID(r.person, r.ident) {
			res.PrivateStarted++
		}
		for i := range r.at {
			reached[i]++
			if i > 0 {
				gaps[i] = append(gaps[i], r.at[i]-r.at[i-1])
			}
		}
	}
	if n > 0 {
		res.Started = reached[0]
	}
	for i, s := range f.Steps {
		st := FunnelStepResult{Label: s.Label, Reached: reached[i]}
		if i+1 < n {
			st.LeftAfter = reached[i] - reached[i+1]
		}
		if reached[0] > 0 {
			st.FromStart = float64(reached[i]) / float64(reached[0])
		}
		switch {
		case i == 0 && reached[0] > 0:
			st.FromPrev = 1
		case i > 0 && reached[i-1] > 0:
			st.FromPrev = float64(reached[i]) / float64(reached[i-1])
		}
		if len(gaps[i]) > 0 {
			g := gaps[i]
			sort.Slice(g, func(a, b int) bool { return g[a] < g[b] })
			m := g[len(g)/2]
			if len(g)%2 == 0 {
				m = (g[len(g)/2-1] + g[len(g)/2]) / 2
			}
			st.MedianMsFromPrev = &m
		}
		if st.LeftAfter > 0 && (res.BiggestDrop == nil || st.LeftAfter > res.BiggestDrop.People) {
			res.BiggestDrop = &FunnelDrop{After: i + 1, People: st.LeftAfter}
		}
		res.Steps = append(res.Steps, st)
	}
	return res, nil
}

// FunnelDropoff lists the people who reached step (1-based) and never the next one, newest last
// visit first, paged by p.Limit and p.Offset, with the total count. A step outside 1…len wraps ErrBadRequest.
// LastVisit, Source and ExitPage are those of the visit the person was last active in.
func FunnelDropoff(db DB, p Params, id int64, step int) ([]DropoffPerson, int, error) {
	out := []DropoffPerson{}
	if err := needSite(p); err != nil {
		return out, 0, err
	}
	f, err := GetFunnel(db, p.Site, id)
	if err != nil {
		return out, 0, err
	}
	if step < 1 || step > len(f.Steps) {
		return out, 0, fmt.Errorf("step %d of %d: %w", step, len(f.Steps), ErrBadRequest)
	}
	runs, err := funnelRuns(db, p, f)
	if err != nil {
		return out, 0, err
	}
	persons := []string{}
	left := map[string]funnelRun{}
	for _, r := range runs {
		if len(r.at) == step && step < len(f.Steps) {
			persons = append(persons, r.person)
			left[r.person] = r
		}
	}
	if len(persons) == 0 {
		return out, 0, nil
	}
	who, err := json.Marshal(persons)
	if err != nil {
		return out, 0, err
	}
	cte, args, err := base(p)
	if err != nil {
		return out, 0, err
	}
	// A person's row describes one visit: the one they were last active in. Its start and source
	// come from that session's own first pageview in the range and its exit from its last one. Two
	// visits can be open at once (a laptop and a phone), so the rows of one person do not come
	// session by session: each session is kept apart, and the last row decides which one it is.
	type visit struct {
		start        int64
		source, exit string
	}
	type last struct {
		DropoffPerson
		visits map[string]*visit
		active *visit // the session of the newest pageview so far
	}
	byPerson := map[string]*last{}
	err = forRows(db, cte+`SELECT person, ident, session_id, ts, type, path, `+sourceNameExpr+` FROM ev
WHERE person IN (SELECT value FROM json_each(?)) AND type='pageview' ORDER BY person, ts, id`, append(args, string(who)),
		func(r *sql.Rows) error {
			var person, sid, typ, path, src string
			var ident bool
			var ts int64
			if err := r.Scan(&person, &ident, &sid, &ts, &typ, &path, &src); err != nil {
				return err
			}
			l := byPerson[person]
			if l == nil {
				l = &last{DropoffPerson: DropoffPerson{Person: person, Label: personLabel(person, ident)}, visits: map[string]*visit{}}
				byPerson[person] = l
			}
			v := l.visits[sid]
			if v == nil { // the session's first pageview: when the visit began and where it came from
				v = &visit{start: ts, source: src}
				l.visits[sid] = v
			}
			v.exit, l.active = path, v
			return nil
		})
	if err != nil {
		return out, 0, fmt.Errorf("dropoff: %w", err)
	}
	for _, person := range persons {
		if l := byPerson[person]; l != nil {
			l.LastVisit, l.Source, l.ExitPage = l.active.start, l.active.source, l.active.exit
			out = append(out, l.DropoffPerson)
		} else {
			// Reached the step only through events, with no pageview in the range (a tab opened
			// before it began, or a private visitor after midnight). What is known is who it is,
			// when the last step happened and on which page; the source is not.
			r := left[person]
			out = append(out, DropoffPerson{Person: person, Label: personLabel(person, r.ident), LastVisit: r.at[len(r.at)-1],
				ExitPage: r.path, Source: sourceUnknown})
		}
	}
	sort.Slice(out, func(i, j int) bool {
		if out[i].LastVisit != out[j].LastVisit {
			return out[i].LastVisit > out[j].LastVisit
		}
		return out[i].Person < out[j].Person
	})
	total := len(out)
	lo := min(max(p.Offset, 0), total)
	hi := min(lo+clampLimit(p.Limit), total)
	return out[lo:hi], total, nil
}
