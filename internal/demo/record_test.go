package demo

import (
	"bytes"
	"context"
	"encoding/json"
	"net/url"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"trail/internal/query"
)

var recNow = t0

// smallPlan is the real plan cut down to one site and a few routes, so tests stay quick.
func smallPlan(t *testing.T) Plan {
	t.Helper()
	p, err := LoadPlan("../../testdata/fixtures/plan.json")
	if err != nil {
		t.Fatal(err)
	}
	p.Sites = []string{"demo"}
	p.Ranges = []string{"30d", "d:{spikeDay}"}
	p.Combos = p.Combos[:1]
	p.Routes.PerCombo = []string{"/sites/summary", "/stats", "/series", "/visitors"}
	p.Metrics = []string{"visitors"}
	return p
}

func TestRecordDeterministic(t *testing.T) {
	p := smallPlan(t)
	a, b := t.TempDir(), t.TempDir()
	// Left by an earlier recording into the same directory, and a file that is not ours.
	for _, name := range []string{"0123456789abcdef.json", "package.json"} {
		if err := os.WriteFile(filepath.Join(a, name), []byte("{}"), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	if _, err := record(context.Background(), sharedDemo(t), p, a, recNow, ist); err != nil {
		t.Fatal(err)
	}
	if _, err := record(context.Background(), sharedDemo(t), p, b, recNow, ist); err != nil {
		t.Fatal(err)
	}
	if _, err := os.Stat(filepath.Join(a, "0123456789abcdef.json")); err == nil {
		t.Error("a file of the earlier recording is still there")
	}
	if err := os.Remove(filepath.Join(a, "package.json")); err != nil {
		t.Error(err)
	}
	files, _ := os.ReadDir(a)
	if len(files) < 10 {
		t.Fatalf("only %d files", len(files))
	}
	for _, f := range files {
		x, _ := os.ReadFile(filepath.Join(a, f.Name()))
		y, err := os.ReadFile(filepath.Join(b, f.Name()))
		if err != nil || !bytes.Equal(x, y) {
			t.Fatalf("%s differs between runs:\n%.600s\n%.600s", f.Name(), x, y)
		}
	}
}

func TestRecordCoversPlan(t *testing.T) {
	p := smallPlan(t)
	out := t.TempDir()
	man, err := record(context.Background(), sharedDemo(t), p, out, recNow, ist)
	if err != nil {
		t.Fatal(err)
	}
	var idx Manifest
	raw, _ := os.ReadFile(filepath.Join(out, "index.json"))
	if err := json.Unmarshal(raw, &idx); err != nil || idx.Now != recNow.UnixMilli() || idx.TZ != "Asia/Kolkata" || len(idx.Keys) != len(man.Keys) {
		t.Fatalf("index: %v %+v", err, idx.TZ)
	}
	base := "cmp=prev&env=production&range=30d&site=demo"
	for _, key := range []string{
		"/sites?", "/views?", "/goals?site=demo", "/funnels?site=demo", "/sites/demo/status?site=demo",
		"/stats?" + base, "/series?" + base[:len("cmp=prev&env=production")] + "&extras=1&metric=visitors&range=30d&site=demo",
		"/sites/summary?cmp=prev&env=production&range=30d&site=all", "/live?" + base,
		"/goals/1/detail?" + base, "/paths?" + base + "&goal=1", "/funnels/1/report?" + base,
	} {
		if _, ok := idx.Keys[key]; !ok && !strings.Contains(key, "&goal=") {
			t.Errorf("missing %s", key)
		}
	}
	spike := false
	for k := range idx.Keys {
		if strings.Contains(k, "range=d%3A2026-") {
			spike = true
		}
		if strings.Contains(k, "tz=") || strings.Contains(k, "limit=") {
			t.Errorf("key keeps tz or paging: %s", k)
		}
	}
	if !spike {
		t.Error("no spike-day range recorded")
	}
	var env envelope
	raw, _ = os.ReadFile(filepath.Join(out, idx.Keys["/visitors?"+base]+".json"))
	if err := json.Unmarshal(raw, &env); err != nil || env.Status != 200 || env.Headers["x-total-count"] == "" {
		t.Fatalf("visitors envelope: %v %+v", err, env.Headers)
	}
}

// Every range and filter the demo records has its notes too: one route that falls back to 30 days puts
// "showing the last 30 days" over an exact report (#328).
func TestRecordNotesForEveryCombo(t *testing.T) {
	p := smallPlan(t)
	full, err := LoadPlan("../../testdata/fixtures/plan.json")
	if err != nil {
		t.Fatal(err)
	}
	if !slices.Contains(full.Routes.PerCombo, "/notes") {
		t.Fatal("/notes is not recorded per combo")
	}
	p.Combos, p.Ranges = full.Combos, []string{"7d", "30d"}
	p.Routes.PerCombo = []string{"/stats", "/notes"}
	man, err := record(context.Background(), sharedDemo(t), p, t.TempDir(), recNow, ist)
	if err != nil {
		t.Fatal(err)
	}
	n := 0
	for key := range man.Keys {
		q, ok := strings.CutPrefix(key, "/stats?")
		if !ok {
			continue
		}
		n++
		if man.Keys["/notes?"+q] == "" {
			t.Errorf("no notes for %s", q)
		}
	}
	if n < 9 {
		t.Fatalf("only %d combos", n)
	}
}

func TestRecordKeysMatchTS(t *testing.T) {
	raw, err := os.ReadFile("../../testdata/fixtures/keys.json")
	if err != nil {
		t.Fatal(err)
	}
	var vec struct {
		Vectors []struct {
			Path   string     `json:"path"`
			Params [][]string `json:"params"`
			Key    string     `json:"key"`
		} `json:"vectors"`
	}
	if err := json.Unmarshal(raw, &vec); err != nil || len(vec.Vectors) == 0 {
		t.Fatal(err)
	}
	for _, v := range vec.Vectors {
		p := url.Values{}
		for _, kv := range v.Params {
			p.Add(kv[0], kv[1])
		}
		if got := query.FixtureKey(v.Path, p); got != v.Key {
			t.Errorf("got  %s\nwant %s", got, v.Key)
		}
	}
}

func TestRecordSizeCap(t *testing.T) {
	p := smallPlan(t)
	p.Limits.MaxDiskBytes = 1000
	if _, err := record(context.Background(), sharedDemo(t), p, t.TempDir(), recNow, ist); err == nil || !strings.Contains(err.Error(), "limit") {
		t.Fatalf("disk cap: %v", err)
	}
	p = smallPlan(t)
	p.Limits.MaxGzipBytes = 100
	out := t.TempDir()
	if _, err := record(context.Background(), sharedDemo(t), p, out, recNow, ist); err == nil {
		t.Fatal("gzip cap not enforced")
	}
	if files, _ := os.ReadDir(out); len(files) != 0 {
		t.Fatal("wrote files past the cap")
	}
}

// The demo lists people in tables, sheets and Live. Each of them opens a journey, so the recording needs one
// for every person any recorded answer names (#327).
func TestRecordJourneyForEveryListedPerson(t *testing.T) {
	p := smallPlan(t)
	p.Sites = []string{"demo", "docs"}
	p.Ranges = []string{"30d", "90d"}
	p.Routes.PerCombo = []string{"/visitors", "/sessions", "/agents"}
	out := t.TempDir()
	man, err := record(context.Background(), sharedDemo(t), p, out, recNow, ist)
	if err != nil {
		t.Fatal(err)
	}
	body := func(file string) []byte {
		var env envelope
		raw, err := os.ReadFile(filepath.Join(out, file+".json"))
		if err == nil {
			err = json.Unmarshal(raw, &env)
		}
		if err != nil {
			t.Fatal(err)
		}
		return env.Body
	}
	listed, missing := map[string]bool{}, 0
	for key, file := range man.Keys {
		path, raw, _ := strings.Cut(key, "?")
		if path != "/visitors" && path != "/sessions" {
			continue
		}
		q, err := url.ParseQuery(raw)
		if err != nil {
			t.Fatal(err)
		}
		var rows []struct{ Person string }
		if err := json.Unmarshal(body(file), &rows); err != nil {
			t.Fatal(err)
		}
		for _, r := range rows {
			jk := query.FixtureKey("/journey", url.Values{"site": q["site"], "range": {"30d"}, "cmp": {"prev"}, "env": {"production"}, "person": {r.Person}})
			if listed[jk] {
				continue
			}
			listed[jk] = true
			if f := man.Keys[jk]; f == "" || string(body(f)) == "[]" {
				missing++
			}
		}
	}
	if len(listed) < 100 || missing != 0 {
		t.Fatalf("%d of %d listed people have no journey", missing, len(listed))
	}
}
