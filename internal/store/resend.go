package store

import "database/sql"

// resendSlack is how far apart the times of one event can be in two sends. A time is when the request arrived less the
// event's age, so it differs by how much slower one request was than the other, and by what the visitor's clock was
// set right in between: the copy that the last page of a visit leaves in the browser can come days later.
const resendSlack = 60_000

// storedBeforeSQL finds the stored rows that can be an event the tracker has sent again, the closest in time first. It
// reads the nearest rows of the event's session on both sides through events_site_session_ts. A visitor makes a
// handful in this time, and a client that floods one session makes it read 200 of them per event and no more.
// INDEXED BY pins the index: left to itself the planner reads the rows of the whole site in this time.
const storedBeforeSQL = `SELECT id FROM (
	SELECT * FROM (SELECT id, ts, anon_id, type, name, host, path, route, referrer_url, props, is_bot
		FROM events INDEXED BY events_site_session_ts
		WHERE site_id=?1 AND session_id=?2 AND ts BETWEEN ?3-?4 AND ?3 ORDER BY ts DESC LIMIT 100)
	UNION ALL
	SELECT * FROM (SELECT id, ts, anon_id, type, name, host, path, route, referrer_url, props, is_bot
		FROM events INDEXED BY events_site_session_ts
		WHERE site_id=?1 AND session_id=?2 AND ts>?3 AND ts<=?3+?4 ORDER BY ts LIMIT 100))
	WHERE anon_id=?5 AND type=?6 AND name=?7 AND host=?8 AND path=?9 AND route=?10 AND referrer_url=?11 AND props=?12 AND is_bot=?13
	ORDER BY abs(ts-?3), id`

// resent finds, during one write, the events that are stored already.
type resent struct {
	tx   *sql.Tx
	stmt *sql.Stmt // prepared for the first event that was sent again: most writes have none
	// The events of one request are never copies of each other: two equal clicks in it are two clicks. So taken holds,
	// for the rows that this write has matched or stored, the request they belong to, and a request takes each row once.
	taken map[int64]int64
}

func (r *resent) close() {
	if r.stmt != nil {
		_ = r.stmt.Close()
	}
}

func (r *resent) take(id int64, e *Event) {
	if r.taken == nil {
		r.taken = map[int64]int64{}
	}
	r.taken[id] = e.request
}

// storedBefore reports whether e, an event that the tracker sends again, is stored already. The tracker sends a failed
// event again, and a failure can also be an answer that got lost on its way back: without this, that event counts
// twice, a purchase too. Ingest knows the copies of the last minutes exactly (copies.go). This is for the others, after
// a restart for example: a row does not keep the event's id, so it is known by what it says and when.
func (r *resent) storedBefore(e *Event) (bool, error) {
	if r.stmt == nil {
		var err error
		if r.stmt, err = r.tx.Prepare(storedBeforeSQL); err != nil {
			return false, err
		}
	}
	rows, err := r.stmt.Query(e.SiteID, e.SessionID, e.TS, resendSlack,
		e.AnonID, e.Type, e.Name, e.Host, e.Path, e.Route, e.RefURL, e.Props, e.IsBot)
	if err != nil {
		return false, err
	}
	defer rows.Close()
	for rows.Next() {
		var id int64
		if err := rows.Scan(&id); err != nil {
			return false, err
		}
		if r.taken[id] != e.request {
			r.take(id, e)
			return true, nil
		}
	}
	return false, rows.Err()
}
