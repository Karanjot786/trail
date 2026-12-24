package meta

import (
	"database/sql"
	"errors"
	"path/filepath"
	"strings"
	"testing"

	"trail/internal/store"
)

func openDB(t *testing.T) *sql.DB {
	t.Helper()
	st, err := store.Open(filepath.Join(t.TempDir(), "m.db"))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = st.Close() })
	return st.DB()
}

func TestNotesCRUDAndRange(t *testing.T) {
	db := openDB(t)
	const at = 1_700_000_000_000 // a real time: AddNote refuses one in 1970 (#287)
	for i, ts := range []int64{at + 100, at + 200, at + 300} {
		n, err := AddNote(db, Note{Site: "s", TS: ts, Label: " Deploy " + string(rune('A'+i)) + " ", Kind: "deploy"})
		if err != nil || n.ID == 0 || n.Label != "Deploy "+string(rune('A'+i)) {
			t.Fatalf("add: %+v %v", n, err)
		}
	}
	if _, err := AddNote(db, Note{Site: "other", TS: at + 150, Label: "x"}); err != nil {
		t.Fatal(err)
	}
	got, total, err := ListNotes(db, "s", at+150, at+300)
	if err != nil || total != 2 || len(got) != 2 || got[0].TS != at+200 || got[1].TS != at+300 {
		t.Fatalf("range: %+v %v", got, err)
	}
	if got, _, _ := ListNotes(db, "none", 0, 1000); got == nil || len(got) != 0 {
		t.Fatalf("empty list must be [] not nil: %#v", got)
	}
	for _, bad := range []Note{
		{Site: "s", TS: at, Label: ""},
		{Site: "s", TS: at, Label: strings.Repeat("x", 81)},
		{Site: "s", TS: at, Label: "x", Kind: "nope"},
		{Site: "s", TS: 0, Label: "x"},
		{Site: "s", TS: at / 1000, Label: "x"}, // seconds: a day in January 1970
		{Site: "s", TS: at * 1000, Label: "x"}, // microseconds
		{Site: "s", TS: 1e18, Label: "x"},
	} {
		if _, err := AddNote(db, bad); !errors.Is(err, ErrInvalid) {
			t.Errorf("%+v: %v, want ErrInvalid", bad, err)
		}
	}
	if err := DeleteNote(db, "other", got[0].ID); !errors.Is(err, ErrNotFound) {
		t.Errorf("delete another site's note: %v", err)
	}
	if err := DeleteNote(db, "s", got[0].ID); err != nil {
		t.Errorf("delete: %v", err)
	}
}

// A list holds at most 1000 notes: the newest ones, and it says how many there are (#276). It kept
// the oldest, so the latest deploys were missing from the charts without a word.
func TestListNotesKeepsTheNewest(t *testing.T) {
	db := openDB(t)
	const at = 1_700_000_000_000
	tx, err := db.Begin()
	if err != nil {
		t.Fatal(err)
	}
	for i := range 1010 {
		if _, err := tx.Exec(`INSERT INTO notes(site_id, ts, label, kind, created) VALUES('s',?,'x','other',0)`, at+i/2); err != nil {
			t.Fatal(err)
		}
	}
	if err := tx.Commit(); err != nil {
		t.Fatal(err)
	}
	got, total, err := ListNotes(db, "s", at, at+10_000)
	if err != nil || total != 1010 || len(got) != 1000 {
		t.Fatalf("%d of %d notes, %v; want 1000 of 1010", len(got), total, err)
	}
	if got[0].ID != 11 || got[999].ID != 1010 {
		t.Errorf("notes %d..%d, want the newest, oldest first: 11..1010", got[0].ID, got[999].ID)
	}
	if got, total, err := ListNotes(db, "s", at, at+1); err != nil || total != 4 || len(got) != 4 || got[0].ID != 1 {
		t.Errorf("a short range: %d of %d, %v", len(got), total, err)
	}
}

func TestViewsRejectsHugeState(t *testing.T) {
	db := openDB(t)
	site := "s"
	v, err := AddView(db, SavedView{Name: "Mobile India", Site: &site, State: "?range=30d&f=country:IN"})
	if err != nil || v.ID == 0 || v.State != "range=30d&f=country:IN" {
		t.Fatalf("add: %+v %v", v, err)
	}
	for _, bad := range []SavedView{
		{Name: "big", State: "a=" + strings.Repeat("x", 2048)},
		{Name: "", State: "a=1"},
		{Name: strings.Repeat("n", 61), State: "a=1"},
		{Name: "bad", State: "a=%zz"},
	} {
		if _, err := AddView(db, bad); !errors.Is(err, ErrInvalid) {
			t.Errorf("%q: %v, want ErrInvalid", bad.Name, err)
		}
	}
	for i := range maxViews - 1 {
		if _, err := AddView(db, SavedView{Name: "v" + string(rune('a'+i%26)), Site: &site}); err != nil {
			t.Fatal(err)
		}
	}
	if _, err := AddView(db, SavedView{Name: "one too many", Site: &site}); !errors.Is(err, ErrInvalid) {
		t.Errorf("view 51: %v", err)
	}
	other := "o" // one site's views leave room for those of the others (#76)
	for _, s := range []*string{&other, nil} {
		if _, err := AddView(db, SavedView{Name: "elsewhere", Site: s}); err != nil {
			t.Errorf("after 50 views of another site: %v", err)
		}
	}
	list, _ := ListViews(db)
	if len(list) != maxViews+2 || list[0].Site == nil || *list[0].Site != "s" || list[maxViews+1].Site != nil {
		t.Fatalf("list: %d %+v", len(list), list[:2])
	}
	if err := DeleteView(db, list[0].ID, ""); err != nil {
		t.Fatal(err)
	}
	if err := DeleteView(db, list[0].ID, ""); !errors.Is(err, ErrNotFound) {
		t.Fatalf("delete twice: %v", err)
	}
}

func TestDeleteViewSiteScoped(t *testing.T) {
	db := openDB(t)
	site := "s"
	a, err := AddView(db, SavedView{Name: "a", Site: &site})
	if err != nil {
		t.Fatal(err)
	}
	b, err := AddView(db, SavedView{Name: "b"})
	if err != nil {
		t.Fatal(err)
	}
	if err := DeleteView(db, a.ID, "o"); !errors.Is(err, ErrNotFound) {
		t.Errorf("other site's token: %v", err)
	}
	if err := DeleteView(db, b.ID, "s"); !errors.Is(err, ErrNotFound) {
		t.Errorf("all-sites view by site token: %v", err)
	}
	if err := DeleteView(db, a.ID, "s"); err != nil {
		t.Errorf("own view: %v", err)
	}
	if err := DeleteView(db, b.ID, ""); err != nil {
		t.Errorf("unbound: %v", err)
	}
}
