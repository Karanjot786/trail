package ingest

import (
	"net/http"
	"testing"
)

// BUGS.md #38: identify(user?.id) before the user has loaded.
func TestIdentifyNeedsARealUID(t *testing.T) {
	st, h := setup(t)
	// "false": a tracker up to v0.2.0 after identify(loggedIn && user.id) for a signed-out visitor
	for _, uid := range []string{"undefined", "null", "NaN", "[object Object]", "", "  ", " undefined ", "false", "true"} {
		body := `{"s":"s1","t":"identify","a":"anon-1","ss":"sess-1","uid":"` + uid + `"}`
		if w := post(h, body); w.Code != http.StatusBadRequest {
			t.Errorf("identify uid %q: status %d, want 400", uid, w.Code)
		}
	}
	// a tracker from before the fix goes on sending the name with every event:
	// the events count, the name does not
	if w := post(h, `{"s":"s1","t":"pageview","a":"anon-1","ss":"sess-1","uid":"undefined","u":"https://example.com/"}`); w.Code != http.StatusNoContent {
		t.Fatalf("pageview: status %d", w.Code)
	}
	for _, uid := range []string{"u1", "Null Byte", "undefined-user", "0", "False Start", "falsetto"} {
		body := `{"s":"s1","t":"identify","a":"anon-1","ss":"sess-1","uid":"` + uid + `"}`
		if w := post(h, body); w.Code != http.StatusNoContent {
			t.Errorf("identify uid %q: status %d, want 204", uid, w.Code)
		}
	}
	rows(t, st)
	var bad, mapped int
	if err := st.DB().QueryRow(`SELECT count(*) FROM events WHERE user_id IN ('undefined','null','NaN','[object Object]','false','true')`).Scan(&bad); err != nil {
		t.Fatal(err)
	}
	if err := st.DB().QueryRow(`SELECT count(*) FROM identity_map`).Scan(&mapped); err != nil {
		t.Fatal(err)
	}
	if bad != 0 || mapped != 6 {
		t.Errorf("%d rows named after a missing id, %d identities; want 0 and 6", bad, mapped)
	}
}
