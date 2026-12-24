// SPDX-License-Identifier: GPL-3.0-or-later
package main

import (
	"bytes"
	"context"
	"encoding/csv"
	"encoding/json"
	"errors"
	"math"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

func sampleRaw(t *testing.T) []byte {
	t.Helper()
	raw, err := os.ReadFile("testdata/sample.json")
	if err != nil {
		t.Fatal(err)
	}
	return raw
}

func sampleCapture(t *testing.T) Capture {
	t.Helper()
	scope, err := scopeByKey("city")
	if err != nil {
		t.Fatal(err)
	}
	capture, err := parseCapture(sampleRaw(t), scope)
	if err != nil {
		t.Fatal(err)
	}
	return capture
}

func sampleOptions(t *testing.T, args ...string) Options {
	t.Helper()
	opts, err := parseOptions(args, &bytes.Buffer{})
	if err != nil {
		t.Fatal(err)
	}
	return opts
}

func testSite(t *testing.T, kind string, id int64, lat, lon float64, tags map[string]string) Site {
	t.Helper()
	element := OSMElement{Type: kind, ID: id, Tags: tags}
	if kind == "node" {
		element.Lat, element.Lon = &lat, &lon
	} else {
		element.Center = &OSMCoordinate{Lat: &lat, Lon: &lon}
	}
	site, err := classifyElement(element)
	if err != nil {
		t.Fatal(err)
	}
	return site
}

func TestQueryScopes(t *testing.T) {
	city, err := scopeByKey("city")
	if err != nil || city.RelationID != 1529146 {
		t.Fatal("wrong city relation")
	}
	municipality, err := scopeByKey("municipality")
	if err != nil || municipality.RelationID != 968952 {
		t.Fatal("wrong municipality relation")
	}
	for _, scope := range []Scope{city, municipality} {
		query := buildQuery(scope)
		if !strings.Contains(query, "map_to_area") ||
			strings.Count(query, "out count;") != 2 ||
			!strings.Contains(query, "place_of_worship") ||
			!strings.Contains(query, "church|cathedral|chapel") ||
			!strings.Contains(query, "out body center;") {
			t.Fatalf("incomplete query: %s", query)
		}
	}
}

func TestCaptureValidation(t *testing.T) {
	capture := sampleCapture(t)
	if len(capture.Records) != 12 || capture.Scope.Key != "city" {
		t.Fatalf("unexpected capture: %+v", capture)
	}
	municipality, _ := scopeByKey("municipality")
	if _, err := parseCapture(sampleRaw(t), municipality); err == nil {
		t.Fatal("wrong boundary accepted")
	}
}

func mutateCapture(t *testing.T, action func(*overpassResponse)) []byte {
	t.Helper()
	var response overpassResponse
	if err := json.Unmarshal(sampleRaw(t), &response); err != nil {
		t.Fatal(err)
	}
	action(&response)
	raw, err := json.Marshal(response)
	if err != nil {
		t.Fatal(err)
	}
	return raw
}

func TestCaptureRejectsPartialResponse(t *testing.T) {
	scope, _ := scopeByKey("city")
	cases := []func(*overpassResponse){
		func(r *overpassResponse) { r.Remark = "runtime error: timeout" },
		func(r *overpassResponse) { r.Elements = r.Elements[:len(r.Elements)-1] },
		func(r *overpassResponse) { r.Elements[1].Tags["total"] = "0" },
		func(r *overpassResponse) { r.Elements[len(r.Elements)-1].Tags["total"] = "999" },
		func(r *overpassResponse) { r.Elements[0].Tags["boundary"] = "not-administrative" },
	}
	for i, action := range cases {
		if _, err := parseCapture(mutateCapture(t, action), scope); err == nil {
			t.Errorf("accepted incomplete response %d", i)
		}
	}
}

func TestValidEmptyArea(t *testing.T) {
	scope, _ := scopeByKey("city")
	raw := mutateCapture(t, func(r *overpassResponse) {
		last := r.Elements[len(r.Elements)-1]
		last.Tags["total"] = "0"
		r.Elements = []OSMElement{r.Elements[0], r.Elements[1], last}
	})
	capture, err := parseCapture(raw, scope)
	if err != nil || len(capture.Records) != 0 {
		t.Fatalf("valid empty area rejected: %v", err)
	}
	snap := makeSnapshot(capture, sampleOptions(t), time.Now())
	if snap.Summary.Sites != 0 {
		t.Fatal("empty inventory should have zero sites")
	}
}

func TestMappedCandidateClassification(t *testing.T) {
	site := testSite(t, "way", 1, 54.69, 25.28, map[string]string{
		"building": "church", "historic": "church", "name": "Bandomoji",
	})
	if site.Kind != "church" || site.Religion != "christian" ||
		site.ReligionEvidence == "explicit religion tag" || site.Status != "building-only" {
		t.Fatalf("bad architecture-only classification: %+v", site)
	}
	site = testSite(t, "node", 2, 54.69, 25.28, map[string]string{
		"amenity": "place_of_worship", "religion": "christian",
	})
	if site.Kind != "worship-site" || site.Status != "worship-tagged" ||
		site.ReligionEvidence != "explicit religion tag" {
		t.Fatalf("bad worship-site classification: %+v", site)
	}
	site = testSite(t, "way", 3, 54.69, 25.28, map[string]string{
		"disused:building": "chapel",
	})
	if site.Kind != "chapel" || site.Status != "former-tagged" {
		t.Fatalf("bad former classification: %+v", site)
	}
}

func TestConflictAndExplicitReligion(t *testing.T) {
	site := testSite(t, "way", 1, 54.69, 25.28, map[string]string{
		"building": "church", "religion": "muslim",
		"amenity": "place_of_worship", "disused": "yes",
	})
	if site.Religion != "muslim" || site.Status != "conflicting-tags" ||
		!site.WorshipTagged || !site.FormerTagged {
		t.Fatalf("explicit religion or conflicting status lost: %+v", site)
	}
}

func TestCoordinatesAndMissingCenter(t *testing.T) {
	site, err := classifyElement(OSMElement{
		Type: "way", ID: 1, Tags: map[string]string{"building": "church"},
	})
	if err != nil || site.Position != nil {
		t.Fatalf("missing coordinates should be retained: %+v %v", site, err)
	}
	point := testSite(t, "way", 2, 54.69, 25.28, map[string]string{"building": "church"})
	if point.Position.Method != "overpass_bbox_center" {
		t.Fatal("way center method incorrectly identified")
	}
	point = testSite(t, "node", 3, 54.69, 25.28, map[string]string{"building": "church"})
	if point.Position.Method != "node" {
		t.Fatal("node location incorrectly identified")
	}
}

func TestQualityAndMergedInventory(t *testing.T) {
	capture := sampleCapture(t)
	snap := makeSnapshot(capture, sampleOptions(t), time.Now())
	q := snap.Quality
	if q.RawCandidates != 12 || q.RejectedCandidates != 1 ||
		q.DuplicateReferences != 1 || q.MergedCandidates != 1 ||
		snap.Inventory.Sites != 9 || snap.Summary.Sites != 7 {
		t.Fatalf("wrong quality/inventory: %+v %+v", q, snap.Inventory)
	}
	if snap.Summary.ChristianChurches != 4 ||
		snap.Summary.ChristianCathedrals != 1 ||
		snap.Summary.ChristianChapels != 1 ||
		snap.Summary.ChristianOther != 1 || snap.Summary.ChristianChurchOrCathedral != 5 {
		t.Fatalf("wrong church counts: %+v", snap.Summary)
	}
	if snap.Summary.ChristianExplicit != 4 || snap.Summary.ChristianInferred != 3 ||
		snap.Summary.WorshipTagged != 4 || snap.Summary.BuildingOnly != 1 ||
		snap.Summary.FormerTagged != 1 || snap.Summary.ConflictingTags != 1 ||
		snap.Summary.WithoutCoordinates != 1 {
		t.Fatalf("wrong evidence/status counts: %+v", snap.Summary)
	}
	found := false
	for _, site := range snap.Sites {
		if site.Reference.ID == 201 {
			found = true
			if len(site.References) != 2 || len(site.Evidence) != 2 ||
				site.ReligionEvidence != "explicit religion tag" ||
				!site.WorshipTagged || site.Address == "" {
				t.Fatalf("merged site lost evidence: %+v", site)
			}
		}
	}
	if !found {
		t.Fatal("canonical merged building missing")
	}
}

func TestDedupDisabled(t *testing.T) {
	snap := makeSnapshot(sampleCapture(t), sampleOptions(t, "-dedup=false"), time.Now())
	if snap.Inventory.Sites != 10 || snap.Summary.Sites != 8 || snap.Quality.MergedCandidates != 0 ||
		snap.Quality.DuplicateReferences != 1 {
		t.Fatalf("incorrect per-object inventory: %+v", snap)
	}
}

func TestNoProximityOnlyMerge(t *testing.T) {
	a := testSite(t, "way", 1, 54.69, 25.28, map[string]string{"building": "church", "name": "Church A"})
	b := testSite(t, "node", 2, 54.69, 25.28, map[string]string{"amenity": "place_of_worship", "name": "Church B"})
	var q Quality
	if groups := deduplicate([]Site{a, b}, &q); len(groups) != 2 {
		t.Fatal("distance-only merge occurred")
	}
}

func TestNoMergeDistinctArchitecture(t *testing.T) {
	a := testSite(t, "way", 1, 54.69, 25.28, map[string]string{"building": "church", "name": "Same Name"})
	b := testSite(t, "node", 2, 54.69, 25.28, map[string]string{"building": "chapel", "name": "Same Name"})
	var q Quality
	if groups := deduplicate([]Site{a, b}, &q); len(groups) != 2 ||
		q.NearbyUnmergedNameMatches != 1 {
		t.Fatal("church and chapel must remain distinct")
	}
}

func TestSharedWikidata(t *testing.T) {
	a := testSite(t, "way", 1, 54.69, 25.28,
		map[string]string{"building": "church", "name": "First label", "wikidata": "Q12345"})
	b := testSite(t, "node", 2, 54.69001, 25.28001,
		map[string]string{"amenity": "place_of_worship", "name": "Different label", "wikidata": "Q12345"})
	var q Quality
	groups := deduplicate([]Site{a, b}, &q)
	if len(groups) != 1 || len(groups[0].References) != 2 ||
		!strings.Contains(groups[0].MergeReasons[0], "Wikidata") {
		t.Fatalf("shared identifier not merged: %+v", groups)
	}
}

func TestAmbiguousMatchRetained(t *testing.T) {
	a := testSite(t, "way", 1, 54.69, 25.28, map[string]string{"building": "church", "name": "Same Name"})
	b := testSite(t, "way", 2, 54.69002, 25.28002, map[string]string{"building": "church", "name": "Same Name"})
	c := testSite(t, "node", 3, 54.69001, 25.28001, map[string]string{"amenity": "place_of_worship", "name": "Same Name"})
	var q Quality
	if groups := deduplicate([]Site{a, b, c}, &q); len(groups) != 3 ||
		q.AmbiguousMergeCandidates != 1 {
		t.Fatalf("ambiguous candidate should remain separate: %+v", q)
	}
}

func TestRelationOuterMember(t *testing.T) {
	element := OSMElement{
		Type: "relation", ID: 10, Tags: map[string]string{"building": "church", "name": "Same Place"},
		Members: []Member{{Type: "way", Ref: 2, Role: "outer"}},
	}
	relation, err := classifyElement(element)
	if err != nil {
		t.Fatal(err)
	}
	way := testSite(t, "way", 2, 54.69, 25.28, map[string]string{"building": "church", "name": "Same Place"})
	var q Quality
	if groups := deduplicate([]Site{way, relation}, &q); len(groups) != 1 {
		t.Fatal("explicit outer member identity should merge")
	}
}

func TestProximityAndLimit(t *testing.T) {
	opts := sampleOptions(t, "-near", "54.69,25.28", "-radius-km", "0.1", "-sort", "distance", "-limit", "1")
	snap := makeSnapshot(sampleCapture(t), opts, time.Now())
	if snap.MatchedSites != 2 || snap.ReturnedSites != 1 || snap.Summary.Sites != 2 ||
		snap.Sites[0].Reference.ID != 201 || snap.Sites[0].DistanceKM == nil {
		t.Fatalf("incorrect proximity selection: %+v", snap)
	}
}

func TestHaversine(t *testing.T) {
	a := Point{Latitude: 0, Longitude: 0}
	if distanceKM(a, a) != 0 {
		t.Fatal("identical points must be zero")
	}
	b := Point{Latitude: 0, Longitude: 1}
	if got := distanceKM(a, b); math.Abs(got-111.195) > 0.01 {
		t.Fatalf("unexpected distance: %f", got)
	}
}

func TestFiltersAndSummary(t *testing.T) {
	for _, test := range []struct {
		args []string
		want int
	}{
		{[]string{"-religion", "all"}, 9},
		{[]string{"-religion", "jewish"}, 1},
		{[]string{"-religion", "unknown"}, 1},
		{[]string{"-kind", "church"}, 4},
		{[]string{"-denomination", "roman_catholic"}, 3},
		{[]string{"-name", "KATEDRA"}, 1},
		{[]string{"-status", "former-tagged"}, 1},
	} {
		opts := sampleOptions(t, test.args...)
		snap := makeSnapshot(sampleCapture(t), opts, time.Now())
		if snap.MatchedSites != test.want {
			t.Errorf("%v: got %d want %d", test.args, snap.MatchedSites, test.want)
		}
	}
	snap := makeSnapshot(sampleCapture(t), sampleOptions(t, "-summary"), time.Now())
	if snap.MatchedSites != 7 || snap.ReturnedSites != 0 || snap.Summary.Sites != 7 {
		t.Fatal("summary-only changes matched inventory")
	}
}

func TestOutputs(t *testing.T) {
	snap := makeSnapshot(sampleCapture(t), sampleOptions(t), time.Now())
	var output bytes.Buffer
	if err := writeSnapshot(&output, snap, "json", false); err != nil {
		t.Fatal(err)
	}
	var decoded Snapshot
	if err := json.Unmarshal(output.Bytes(), &decoded); err != nil || decoded.Summary.Sites != 7 {
		t.Fatalf("JSON export: %v", err)
	}
	output.Reset()
	if err := writeSnapshot(&output, snap, "csv", false); err != nil {
		t.Fatal(err)
	}
	rows, err := csv.NewReader(&output).ReadAll()
	if err != nil || len(rows) != 8 || len(rows[0]) != len(rows[1]) {
		t.Fatalf("CSV export: %v", err)
	}
	output.Reset()
	if err := writeSnapshot(&output, snap, "geojson", false); err != nil {
		t.Fatal(err)
	}
	var collection FeatureCollection
	if err := json.Unmarshal(output.Bytes(), &collection); err != nil ||
		collection.Type != "FeatureCollection" || len(collection.Features) != 7 {
		t.Fatalf("GeoJSON export: %v", err)
	}
	missing, known := 0, 0
	for _, f := range collection.Features {
		if f.Geometry == nil {
			missing++
		} else {
			known++
			if f.Geometry.Coordinates[0] != f.Properties.Position.Longitude ||
				f.Geometry.Coordinates[1] != f.Properties.Position.Latitude {
				t.Fatal("GeoJSON coordinate order is incorrect")
			}
		}
	}
	if missing != 1 || known != 6 || collection.Source.Attribution != attribution {
		t.Fatal("GeoJSON lost missing coordinates or attribution")
	}
}

func TestTerminalAndCSVText(t *testing.T) {
	if strings.ContainsAny(terminalText("x\x1b[2J\ny\t"), "\x1b\n\t") {
		t.Fatal("unsafe terminal controls")
	}
	for _, raw := range []string{"=1+1", " +1", "@test", "-x", "\ttext"} {
		if csvText(raw, false) != "'"+raw || csvText(raw, true) != raw {
			t.Fatalf("CSV formula mitigation failed for %q", raw)
		}
	}
	if csvText("Šv. Ona", false) != "Šv. Ona" {
		t.Fatal("normal string altered")
	}
}

func TestOptionsValidation(t *testing.T) {
	for _, args := range [][]string{
		{"-scope", "county"}, {"-sort", "distance"}, {"-near", "NaN,25"},
		{"-radius-km", "-1"}, {"-kind", "bad"}, {"-status", "bad"},
		{"-format", "bad"}, {"-format", "csv", "-summary"}, {"-csv-raw"},
		{"-input", "input.json", "-save-raw", "output.json"},
		{"-query", "-input", "input.json"}, {"-limit", "-1"},
		{"-endpoint", "http://example.com/api/interpreter"},
	} {
		if _, err := parseOptions(args, &bytes.Buffer{}); err == nil {
			t.Errorf("accepted invalid option: %v", args)
		}
	}
}

func TestOfflineCLI(t *testing.T) {
	var stdout, stderr bytes.Buffer
	status := run(context.Background(), []string{
		"-input", "testdata/sample.json", "-summary", "-format", "json",
	}, &stdout, &stderr)
	if status != 0 {
		t.Fatalf("CLI failed: %s", stderr.String())
	}
	var snapshot Snapshot
	if err := json.Unmarshal(stdout.Bytes(), &snapshot); err != nil ||
		snapshot.Source.InputKind != "file" || snapshot.Summary.ChristianChurchOrCathedral != 5 ||
		snapshot.ReturnedSites != 0 {
		t.Fatalf("wrong offline summary: %+v %v", snapshot, err)
	}
}

func TestQueryOnlyCLI(t *testing.T) {
	var stdout, stderr bytes.Buffer
	status := run(context.Background(), []string{"-query", "-scope", "municipality"}, &stdout, &stderr)
	if status != 0 || !strings.Contains(stdout.String(), "rel(968952)") {
		t.Fatalf("query only failed: %s %s", stdout.String(), stderr.String())
	}
}

func TestHTTPPostAndErrors(t *testing.T) {
	raw := sampleRaw(t)
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == "/error" {
			w.Header().Set("Retry-After", "90")
			http.Error(w, "try later", http.StatusTooManyRequests)
			return
		}
		if r.Method != http.MethodPost || r.ParseForm() != nil ||
			!strings.Contains(r.Form.Get("data"), "out count") ||
			!strings.Contains(r.UserAgent(), appName+"/"+version) {
			t.Error("unexpected Overpass HTTP request")
			http.Error(w, "bad request", http.StatusBadRequest)
			return
		}
		_, _ = w.Write(raw)
	}))
	defer server.Close()
	client := newHTTPClient(time.Second)
	scope, _ := scopeByKey("city")
	data, err := fetchCapture(context.Background(), client, server.URL, buildQuery(scope))
	if err != nil || !bytes.Equal(data, raw) {
		t.Fatalf("HTTP capture failed: %v", err)
	}
	if _, err := fetchCapture(context.Background(), client, server.URL+"/error", buildQuery(scope)); err == nil ||
		!strings.Contains(err.Error(), "Retry-After: 90") {
		t.Fatalf("HTTP error not handled: %v", err)
	}
}

func TestBoundedRead(t *testing.T) {
	if _, err := readBounded(strings.NewReader(strings.Repeat("x", maxCaptureBytes+1))); err == nil {
		t.Fatal("oversized capture accepted")
	}
}

func TestAtomicRawSave(t *testing.T) {
	path := filepath.Join(t.TempDir(), "capture.json")
	raw := sampleRaw(t)
	if err := saveRaw(path, raw); err != nil {
		t.Fatal(err)
	}
	data, err := os.ReadFile(path)
	if err != nil || !bytes.Equal(raw, data) {
		t.Fatalf("saved raw capture differs: %v", err)
	}
	info, err := os.Stat(path)
	if err != nil || info.Mode().Perm() != 0600 {
		t.Fatalf("capture should be private: %v", err)
	}
}

func TestCanceledContext(t *testing.T) {
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	var stdout, stderr bytes.Buffer
	if status := run(ctx, nil, &stdout, &stderr); status != 0 || stdout.Len() != 0 {
		t.Fatalf("cancelled CLI returned %d", status)
	}
	_, err := fetchCapture(ctx, newHTTPClient(time.Second), "http://127.0.0.1:1", "query")
	if err == nil || !errors.Is(err, context.Canceled) {
		t.Fatalf("cancelled HTTP context: %v", err)
	}
}

func TestLiveLikeCLIWithRawCapture(t *testing.T) {
	raw := sampleRaw(t)
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		_, _ = w.Write(raw)
	}))
	defer server.Close()
	path := filepath.Join(t.TempDir(), "capture.json")
	var stdout, stderr bytes.Buffer
	status := run(context.Background(), []string{
		"-endpoint", server.URL, "-save-raw", path, "-format", "json",
	}, &stdout, &stderr)
	if status != 0 {
		t.Fatalf("mock live CLI failed: %s", stderr.String())
	}
	saved, err := os.ReadFile(path)
	if err != nil || !bytes.Equal(raw, saved) {
		t.Fatalf("raw save failed: %v", err)
	}
	var snapshot Snapshot
	if err := json.Unmarshal(stdout.Bytes(), &snapshot); err != nil ||
		snapshot.Source.InputKind != "overpass" || snapshot.Summary.ChristianChurchOrCathedral != 5 {
		t.Fatalf("mock live snapshot: %+v %v", snapshot, err)
	}
}

func TestAllRejectedCaptureDoesNotPublishZero(t *testing.T) {
	raw := mutateCapture(t, func(r *overpassResponse) {
		last := r.Elements[len(r.Elements)-1]
		last.Tags["total"] = "1"
		invalid := OSMElement{Type: "node", ID: 0, Tags: map[string]string{"building": "church"}}
		r.Elements = []OSMElement{r.Elements[0], r.Elements[1], invalid, last}
	})
	path := filepath.Join(t.TempDir(), "invalid.json")
	if err := os.WriteFile(path, raw, 0600); err != nil {
		t.Fatal(err)
	}
	var stdout, stderr bytes.Buffer
	status := run(context.Background(), []string{"-input", path}, &stdout, &stderr)
	if status != 1 || stdout.Len() != 0 {
		t.Fatalf("invalid capture should not publish a zero count: %d %q", status, stdout.String())
	}
}

func TestUnrelatedLifecycleFlagRejected(t *testing.T) {
	_, err := classifyElement(OSMElement{
		Type: "way", ID: 1, Tags: map[string]string{"building": "industrial", "disused": "yes"},
	})
	if err == nil {
		t.Fatal("an unrelated lifecycle flag is not religious evidence")
	}
}
