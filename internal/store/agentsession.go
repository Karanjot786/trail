package store

import (
	"database/sql"
	"errors"
)

// agentMarks keeps a browser session on one side: a visitor, or an AI agent. An agent known by its signature or its
// address can be recognised on some requests of a session and not on others: its relay entry runs out, or a beacon
// arrives before the page's signature does. Once one event of a session is a verified agent, all of them are. The
// stored rows carry the mark, so it outlives a restart. One value serves one batch.
type agentMarks map[[2]string]agentMark

type agentMark struct{ agent, via string }

// verified reports whether the mark rests on more than a user agent, which never changes within a session.
func (m agentMark) verified() bool {
	return m.agent != "" && (m.via == "sig" || m.via == "relay" || m.via == "ip")
}

// apply marks e when its session is a verified agent, and marks the session's stored rows when e is the first event
// to show it. Every row of a marked session carries the mark, so one row answers for all of them.
func (ms agentMarks) apply(tx *sql.Tx, e *Event) error {
	if e.SessionID == "" {
		return nil
	}
	key := [2]string{e.SiteID, e.SessionID}
	m, seen := ms[key]
	if !seen {
		err := tx.QueryRow(`SELECT agent, agent_via FROM events WHERE site_id=? AND session_id=? ORDER BY ts DESC LIMIT 1`,
			e.SiteID, e.SessionID).Scan(&m.agent, &m.via)
		if err != nil && !errors.Is(err, sql.ErrNoRows) {
			return err
		}
	}
	own := agentMark{e.Agent, e.AgentVia}
	switch {
	case m.verified() && e.Agent == "":
		e.Agent, e.AgentVia, e.IsBot = m.agent, m.via, true
	case !m.verified() && own.verified():
		m = own
		if _, err := tx.Exec(`UPDATE events SET agent=?, agent_via=?, is_bot=1 WHERE site_id=? AND session_id=? AND agent=''`,
			m.agent, m.via, e.SiteID, e.SessionID); err != nil {
			return err
		}
	}
	ms[key] = m
	return nil
}

// joined is called when a private visit was moved to e's session: what is remembered of the two sessions is out of
// date, and when one of them is a verified agent, the rows of the other carry its mark from now on.
func (ms agentMarks) joined(tx *sql.Tx, e *Event) error {
	key := [2]string{e.SiteID, e.SessionID}
	delete(ms, [2]string{e.SiteID, e.LinkSession})
	delete(ms, key)
	var m agentMark
	err := tx.QueryRow(`SELECT agent, agent_via FROM events WHERE site_id=? AND session_id=? AND agent!='' AND agent_via IN ('sig','relay','ip')
		ORDER BY ts DESC LIMIT 1`, e.SiteID, e.SessionID).Scan(&m.agent, &m.via)
	if errors.Is(err, sql.ErrNoRows) {
		return nil
	}
	if err == nil {
		_, err = tx.Exec(`UPDATE events SET agent=?, agent_via=?, is_bot=1 WHERE site_id=? AND session_id=? AND agent=''`,
			m.agent, m.via, e.SiteID, e.SessionID)
	}
	if err == nil {
		ms[key] = m
	}
	return err
}
