// SPDX-License-Identifier: GPL-3.0-or-later
package main

import (
	"fmt"
	"math"
	"sort"
	"strings"
)

// Point is a displayed coordinate, not necessarily an entrance. Overpass
// derives a bounding-box center for ways and relations.
type Point struct {
	Latitude  float64 `json:"latitude"`
	Longitude float64 `json:"longitude"`
	Method    string  `json:"method"`
}

func validCoordinates(lat, lon float64) bool {
	return !math.IsNaN(lat) && !math.IsNaN(lon) &&
		!math.IsInf(lat, 0) && !math.IsInf(lon, 0) &&
		lat >= -90 && lat <= 90 && lon >= -180 && lon <= 180
}

func elementPoint(element OSMElement) *Point {
	lat, lon := element.Lat, element.Lon
	method := "node"
	if element.Type != "node" {
		if element.Center == nil {
			return nil
		}
		lat, lon = element.Center.Lat, element.Center.Lon
		method = "overpass_bbox_center"
	}
	if lat == nil || lon == nil || !validCoordinates(*lat, *lon) {
		return nil
	}
	return &Point{Latitude: *lat, Longitude: *lon, Method: method}
}

func distanceKM(a, b Point) float64 {
	const radius = 6371.0088
	const radians = math.Pi / 180
	latDelta := (b.Latitude - a.Latitude) * radians
	lonDelta := (b.Longitude - a.Longitude) * radians
	latA := a.Latitude * radians
	latB := b.Latitude * radians
	h := math.Pow(math.Sin(latDelta/2), 2) +
		math.Cos(latA)*math.Cos(latB)*math.Pow(math.Sin(lonDelta/2), 2)
	h = math.Min(1, math.Max(0, h))
	return 2 * radius * math.Asin(math.Sqrt(h))
}

func firstNonempty(values ...string) string {
	for _, value := range values {
		if clean := strings.TrimSpace(value); clean != "" {
			return clean
		}
	}
	return ""
}

func normalized(value string) string {
	return strings.ToLower(strings.Join(strings.Fields(value), " "))
}

func knownKind(value string) bool {
	switch value {
	case "church", "cathedral", "chapel", "mosque", "synagogue", "temple", "shrine":
		return true
	default:
		return false
	}
}

func knownIdentity(value string) bool {
	// Wikidata identifiers must have the form Q followed by digits.
	if len(value) < 2 || value[0] != 'Q' || value[1] == '0' {
		return false
	}
	for _, char := range value[1:] {
		if char < '0' || char > '9' {
			return false
		}
	}
	return true
}

type SourceEvidence struct {
	Reference OSMReference      `json:"reference"`
	Tags      map[string]string `json:"tags"`
}

// Site groups one or more mapped candidates, preserving source identity and
// evidence. It does not assert that a church remains open to the public.
type Site struct {
	Reference        OSMReference     `json:"reference"`
	References       []OSMReference   `json:"references"`
	OSMURL           string           `json:"osm_url"`
	Name             string           `json:"name"`
	NameLT           string           `json:"name_lt,omitempty"`
	NameEN           string           `json:"name_en,omitempty"`
	Kind             string           `json:"kind"`
	KindEvidence     string           `json:"kind_evidence"`
	Religion         string           `json:"religion"`
	ReligionEvidence string           `json:"religion_evidence"`
	Denomination     string           `json:"denomination"`
	Status           string           `json:"status"`
	WorshipTagged    bool             `json:"worship_tagged"`
	FormerTagged     bool             `json:"former_tagged"`
	Position         *Point           `json:"position"`
	DistanceKM       *float64         `json:"distance_km,omitempty"`
	Address          string           `json:"address,omitempty"`
	Wikidata         string           `json:"wikidata,omitempty"`
	Historic         string           `json:"historic,omitempty"`
	Heritage         string           `json:"heritage,omitempty"`
	StartDate        string           `json:"start_date,omitempty"`
	Website          string           `json:"website,omitempty"`
	MergeReasons     []string         `json:"merge_reasons"`
	Evidence         []SourceEvidence `json:"evidence"`

	// Only relation outer members are used as structural identity evidence.
	outerMembers map[OSMReference]bool
}

type Quality struct {
	RawCandidates             int      `json:"raw_candidates"`
	RejectedCandidates        int      `json:"rejected_candidates"`
	DuplicateReferences       int      `json:"duplicate_references"`
	MergedCandidates          int      `json:"merged_candidates"`
	AmbiguousMergeCandidates  int      `json:"ambiguous_merge_candidates"`
	NearbyUnmergedNameMatches int      `json:"nearby_unmerged_name_matches"`
	Warnings                  []string `json:"warnings"`
}

func (q *Quality) warn(message string) {
	if len(q.Warnings) < 12 {
		q.Warnings = append(q.Warnings, message)
	}
}

func siteKind(tags map[string]string) (string, string) {
	for _, key := range []string{
		"building", "disused:building", "abandoned:building",
		"place_of_worship", "historic",
	} {
		if value := normalized(tags[key]); knownKind(value) {
			return value, key
		}
	}
	return "worship-site", "amenity"
}

func siteReligion(tags map[string]string, kind string) (string, string) {
	if religion := normalized(tags["religion"]); religion != "" {
		return religion, "explicit religion tag"
	}

	// Architectural inference is deliberately distinct from an explicit tag.
	switch kind {
	case "church", "cathedral", "chapel":
		return "christian", "inferred from church-type architecture"
	case "mosque":
		return "muslim", "inferred from mosque type"
	case "synagogue":
		return "jewish", "inferred from synagogue type"
	}

	switch normalized(tags["denomination"]) {
	case "roman_catholic", "greek_catholic", "lutheran", "anglican",
		"baptist", "methodist", "pentecostal", "presbyterian",
		"adventist", "russian_orthodox", "old_believers":
		return "christian", "inferred from denomination tag"
	}
	return "unknown", "not specified"
}

func formerWorshipTag(tags map[string]string) bool {
	for _, key := range []string{"disused:amenity", "abandoned:amenity", "historic:amenity"} {
		if normalized(tags[key]) == "place_of_worship" {
			return true
		}
	}
	return false
}

func formerEvidence(tags map[string]string) bool {
	if formerWorshipTag(tags) {
		return true
	}
	for _, key := range []string{"disused:building", "abandoned:building"} {
		if knownKind(normalized(tags[key])) {
			return true
		}
	}
	// A lifecycle flag on a mapped religious candidate is evidence only,
	// not a determination that every religious activity has ceased.
	for _, key := range []string{"disused", "abandoned", "ruins"} {
		if normalized(tags[key]) == "yes" {
			return true
		}
	}
	return false
}

func statusLabel(worship, former bool) string {
	switch {
	case worship && former:
		return "conflicting-tags"
	case worship:
		return "worship-tagged"
	case former:
		return "former-tagged"
	default:
		return "building-only"
	}
}

func candidateAddress(tags map[string]string) string {
	street := firstNonempty(tags["addr:street"], tags["addr:place"])
	number := strings.TrimSpace(tags["addr:housenumber"])
	address := strings.TrimSpace(street + " " + number)
	if address == "" {
		address = strings.TrimSpace(tags["addr:full"])
	}
	if city := strings.TrimSpace(tags["addr:city"]); city != "" {
		if address != "" {
			address += ", "
		}
		address += city
	}
	return address
}

func relevantTags(tags map[string]string) map[string]string {
	result := make(map[string]string)
	for _, key := range []string{
		"name", "name:lt", "name:en", "short_name", "religion",
		"denomination", "amenity", "place_of_worship", "building",
		"disused:amenity", "abandoned:amenity", "historic:amenity",
		"disused:building", "abandoned:building", "disused", "abandoned", "ruins",
		"historic", "heritage", "start_date", "wikidata", "website",
		"contact:website", "addr:full", "addr:street", "addr:place",
		"addr:housenumber", "addr:city",
	} {
		if value, ok := tags[key]; ok {
			result[key] = value
		}
	}
	return result
}

// classifyElement refuses unexpected and invalid records while retaining
// candidates without coordinates for the non-geographic inventory.
func classifyElement(element OSMElement) (Site, error) {
	if element.ID <= 0 || (element.Type != "node" && element.Type != "way" && element.Type != "relation") {
		return Site{}, fmt.Errorf("invalid OSM element identity")
	}
	tags := element.Tags
	kind, kindEvidence := siteKind(tags)
	worship := normalized(tags["amenity"]) == "place_of_worship"
	former := formerEvidence(tags)

	if !worship && !formerWorshipTag(tags) && kind == "worship-site" {
		return Site{}, fmt.Errorf("record has no matching worship or architecture evidence")
	}
	religion, religionEvidence := siteReligion(tags, kind)
	denomination := firstNonempty(normalized(tags["denomination"]), "unknown")
	name := firstNonempty(tags["name:lt"], tags["name"], tags["name:en"], tags["short_name"])
	ref := element.Reference()
	outerMembers := make(map[OSMReference]bool)
	for _, member := range element.Members {
		if member.Role == "outer" && member.Ref > 0 {
			outerMembers[OSMReference{Type: member.Type, ID: member.Ref}] = true
		}
	}

	return Site{
		Reference: ref, References: []OSMReference{ref}, OSMURL: ref.URL(),
		Name: name, NameLT: firstNonempty(tags["name:lt"]),
		NameEN: firstNonempty(tags["name:en"]),
		Kind: kind, KindEvidence: kindEvidence,
		Religion: religion, ReligionEvidence: religionEvidence,
		Denomination: denomination, WorshipTagged: worship, FormerTagged: former,
		Status: statusLabel(worship, former), Position: elementPoint(element),
		Address: candidateAddress(tags), Wikidata: firstNonempty(tags["wikidata"]),
		Historic: strings.TrimSpace(tags["historic"]), Heritage: strings.TrimSpace(tags["heritage"]),
		StartDate: strings.TrimSpace(tags["start_date"]),
		Website: firstNonempty(tags["website"], tags["contact:website"]),
		MergeReasons: make([]string, 0),
		Evidence: []SourceEvidence{{Reference: ref, Tags: relevantTags(tags)}},
		outerMembers: outerMembers,
	}, nil
}

func buildCandidates(records []OSMElement) ([]Site, Quality) {
	quality := Quality{RawCandidates: len(records), Warnings: make([]string, 0)}
	candidates := make([]Site, 0, len(records))
	seen := make(map[OSMReference]bool)

	for _, record := range records {
		site, err := classifyElement(record)
		if err != nil {
			quality.RejectedCandidates++
			quality.warn(record.Reference().String() + ": " + err.Error())
			continue
		}
		if seen[site.Reference] {
			quality.DuplicateReferences++
			continue
		}
		seen[site.Reference] = true
		candidates = append(candidates, site)
	}
	return candidates, quality
}

// Deterministic canonical selection prefers an explicitly typed building with
// a usable location and name over a nearby, less informative worship node.
func siteRank(site Site) int {
	score := 0
	if site.Kind != "worship-site" {
		score += 16
	}
	if site.Reference.Type == "way" || site.Reference.Type == "relation" {
		score += 8
	}
	if site.Position != nil {
		score += 4
	}
	if site.Name != "" {
		score += 2
	}
	if site.WorshipTagged {
		score++
	}
	return score
}

func orderCandidates(candidates []Site) {
	sort.SliceStable(candidates, func(i, j int) bool {
		a, b := candidates[i], candidates[j]
		rankA, rankB := siteRank(a), siteRank(b)
		if rankA != rankB {
			return rankA > rankB
		}
		if a.Reference.Type != b.Reference.Type {
			return a.Reference.Type < b.Reference.Type
		}
		return a.Reference.ID < b.Reference.ID
	})
}
