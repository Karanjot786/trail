package store

import "fmt"

// RegionName maps a region code in a country to its name (enrich.RegionName; cmd/trail sets it). Without it
// nameRegions has nothing to do.
var RegionName func(country, code string) (string, bool)

// nameRegions gives the regions that edge headers sent as codes ("MH") the names that are stored since v0.2.0
// ("Maharashtra"), for one rowid range. The position is a setting, so a restart goes on from there. It reports
// whether there is more to do.
func (s *Store) nameRegions(chunk int64) (more bool, err error) {
	if RegionName == nil {
		return false, nil
	}
	pos, _, err := setting(s.db, "regions_named")
	if err != nil || pos == "done" {
		return false, err
	}
	lo := atoi(pos)
	// No event is written between the read and the update: after a purge a new one can get a rowid that was read.
	s.mu.Lock()
	defer s.mu.Unlock()
	rows, err := s.db.Query(`SELECT id, country, region FROM events WHERE id>? AND id<=? AND geo_src<>'' AND region<>''`, lo, lo+chunk)
	if err != nil {
		return false, fmt.Errorf("name regions: %w", err)
	}
	defer rows.Close()
	names := map[int64]string{}
	for rows.Next() {
		var id int64
		var country, region string
		if err := rows.Scan(&id, &country, &region); err != nil {
			return false, fmt.Errorf("name regions: %w", err)
		}
		if name, ok := RegionName(country, region); ok && name != region {
			names[id] = name
		}
	}
	if err := rows.Err(); err != nil {
		return false, fmt.Errorf("name regions: %w", err)
	}
	if err := s.db.QueryRow(`SELECT EXISTS(SELECT 1 FROM events WHERE id>?)`, lo+chunk).Scan(&more); err != nil {
		return false, fmt.Errorf("name regions: %w", err)
	}
	pos = "done"
	if more {
		pos = fmt.Sprint(lo + chunk)
	}
	tx, err := s.db.Begin()
	if err != nil {
		return false, fmt.Errorf("name regions: %w", err)
	}
	defer func() { _ = tx.Rollback() }() // no-op after Commit
	for id, name := range names {
		if _, err := tx.Exec(`UPDATE events SET region=? WHERE id=?`, name, id); err != nil {
			return false, fmt.Errorf("name regions: %w", err)
		}
	}
	if err := setSetting(tx, "regions_named", pos); err != nil {
		return false, err
	}
	return more, tx.Commit()
}
