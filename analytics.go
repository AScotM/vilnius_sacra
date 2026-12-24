// SPDX-License-Identifier: GPL-3.0-or-later
package main

import (
	"errors"
	"math"
	"sort"
	"strconv"
	"strings"
	"time"
)

type Count struct {
	Label string `json:"label"`
	Count int    `json:"count"`
}

type Summary struct {
	Sites                       int     `json:"sites"`
	Named                       int     `json:"named"`
	WithCoordinates             int     `json:"with_coordinates"`
	WithoutCoordinates          int     `json:"without_coordinates"`
	ChristianCandidates         int     `json:"christian_candidates"`
	ChristianExplicit           int     `json:"christian_explicit"`
	ChristianInferred           int     `json:"christian_inferred"`
	ChristianChurches           int     `json:"christian_churches"`
	ChristianCathedrals         int     `json:"christian_cathedrals"`
	ChristianChapels            int     `json:"christian_chapels"`
	ChristianOther              int     `json:"christian_other_or_unspecified_kind"`
	ChristianChurchOrCathedral  int     `json:"christian_church_or_cathedral"`
	WorshipTagged               int     `json:"worship_tagged_only"`
	FormerTagged                int     `json:"former_tagged_only"`
	BuildingOnly                int     `json:"building_only"`
	ConflictingTags             int     `json:"conflicting_tags"`
	UnknownDenomination         int     `json:"unknown_denomination"`
	ByReligion                  []Count `json:"by_religion"`
	ByDenomination              []Count `json:"by_denomination"`
	ByKind                      []Count `json:"by_kind"`
	ByStatus                    []Count `json:"by_status"`
}

func countGroups(values map[string]int) []Count {
	result := make([]Count, 0, len(values))
	for label, count := range values {
		result = append(result, Count{Label: label, Count: count})
	}
	sort.Slice(result, func(i, j int) bool {
		if result[i].Count != result[j].Count {
			return result[i].Count > result[j].Count
		}
		return result[i].Label < result[j].Label
	})
	return result
}

// Summaries are computed before row limits. Church counts intentionally exclude
// generic worship sites and chapels unless their mapped kind says otherwise.
func summarize(sites []Site) Summary {
	summary := Summary{Sites: len(sites)}
	religions := make(map[string]int)
	denominations := make(map[string]int)
	kinds := make(map[string]int)
	statuses := make(map[string]int)

	for _, site := range sites {
		religions[site.Religion]++
		denominations[site.Denomination]++
		kinds[site.Kind]++
		statuses[site.Status]++

		if site.Name != "" {
			summary.Named++
		}
		if site.Position == nil {
			summary.WithoutCoordinates++
		} else {
			summary.WithCoordinates++
		}
		if site.Denomination == "unknown" {
			summary.UnknownDenomination++
		}

		if site.Religion == "christian" {
			summary.ChristianCandidates++
			if site.ReligionEvidence == "explicit religion tag" {
				summary.ChristianExplicit++
			} else {
				summary.ChristianInferred++
			}
			switch site.Kind {
			case "church":
				summary.ChristianChurches++
			case "cathedral":
				summary.ChristianCathedrals++
			case "chapel":
				summary.ChristianChapels++
			default:
				summary.ChristianOther++
			}
		}

		switch site.Status {
		case "worship-tagged":
			summary.WorshipTagged++
		case "former-tagged":
			summary.FormerTagged++
		case "building-only":
			summary.BuildingOnly++
		case "conflicting-tags":
			summary.ConflictingTags++
		}
	}
	summary.ChristianChurchOrCathedral = summary.ChristianChurches + summary.ChristianCathedrals
	summary.ByReligion = countGroups(religions)
	summary.ByDenomination = countGroups(denominations)
	summary.ByKind = countGroups(kinds)
	summary.ByStatus = countGroups(statuses)
	return summary
}

type Proximity struct {
	Latitude  float64 `json:"latitude"`
	Longitude float64 `json:"longitude"`
	RadiusKM  float64 `json:"radius_km"`
}

type Filters struct {
	Religion     string     `json:"religion"`
	Kind         string     `json:"kind"`
	Status       string     `json:"status"`
	Denomination string     `json:"denomination"`
	Name         string     `json:"name,omitempty"`
	Proximity    *Proximity `json:"proximity,omitempty"`
}

func parseProximity(text string, radius float64) (*Proximity, error) {
	if math.IsNaN(radius) || math.IsInf(radius, 0) || radius < 0 || radius > 20020 {
		return nil, errors.New("-radius-km must be between 0 and 20020")
	}
	if strings.TrimSpace(text) == "" {
		return nil, nil
	}
	parts := strings.Split(text, ",")
	if len(parts) != 2 {
		return nil, errors.New("-near requires latitude,longitude")
	}
	lat, err := strconv.ParseFloat(strings.TrimSpace(parts[0]), 64)
	if err != nil {
		return nil, errors.New("invalid latitude")
	}
	lon, err := strconv.ParseFloat(strings.TrimSpace(parts[1]), 64)
	if err != nil || !validCoordinates(lat, lon) {
		return nil, errors.New("invalid or out-of-range coordinates")
	}
	return &Proximity{Latitude: lat, Longitude: lon, RadiusKM: radius}, nil
}

func filterSite(site Site, filters Filters) (Site, bool) {
	if filters.Religion != "all" && site.Religion != filters.Religion {
		return site, false
	}
	if filters.Kind != "all" && site.Kind != filters.Kind {
		return site, false
	}
	if filters.Status != "all" && site.Status != filters.Status {
		return site, false
	}
	if filters.Denomination != "all" && site.Denomination != filters.Denomination {
		return site, false
	}
	if filters.Name != "" {
		name := filters.Name
		if !strings.Contains(normalized(site.Name), name) &&
			!strings.Contains(normalized(site.NameLT), name) &&
			!strings.Contains(normalized(site.NameEN), name) {
			return site, false
		}
	}
	if filters.Proximity != nil {
		if site.Position == nil {
			return site, false
		}
		center := Point{
			Latitude: filters.Proximity.Latitude,
			Longitude: filters.Proximity.Longitude,
		}
		distance := distanceKM(center, *site.Position)
		if distance > filters.Proximity.RadiusKM {
			return site, false
		}
		site.DistanceKM = &distance
	}
	return site, true
}

func sortSites(sites []Site, order string) {
	sort.SliceStable(sites, func(i, j int) bool {
		a, b := sites[i], sites[j]
		switch order {
		case "distance":
			if a.DistanceKM == nil && b.DistanceKM != nil {
				return false
			}
			if a.DistanceKM != nil && b.DistanceKM == nil {
				return true
			}
			if a.DistanceKM != nil && b.DistanceKM != nil && *a.DistanceKM != *b.DistanceKM {
				return *a.DistanceKM < *b.DistanceKM
			}
		case "kind":
			if a.Kind != b.Kind {
				return a.Kind < b.Kind
			}
		case "denomination":
			if a.Denomination != b.Denomination {
				return a.Denomination < b.Denomination
			}
		case "id":
			if a.Reference.Type != b.Reference.Type {
				return a.Reference.Type < b.Reference.Type
			}
			return a.Reference.ID < b.Reference.ID
		}
		// Unnamed candidates remain visible but are listed last.
		if a.Name == "" && b.Name != "" {
			return false
		}
		if a.Name != "" && b.Name == "" {
			return true
		}
		if normalized(a.Name) != normalized(b.Name) {
			return normalized(a.Name) < normalized(b.Name)
		}
		if a.Reference.Type != b.Reference.Type {
			return a.Reference.Type < b.Reference.Type
		}
		return a.Reference.ID < b.Reference.ID
	})
}

type Source struct {
	Provider       string      `json:"provider"`
	Attribution    string      `json:"attribution"`
	License        string      `json:"license"`
	AttributionURL string      `json:"attribution_url"`
	Endpoint       string      `json:"endpoint,omitempty"`
	InputKind      string      `json:"input_kind"`
	Generator      string      `json:"generator,omitempty"`
	Metadata       OSMMetadata `json:"metadata"`
}

type Snapshot struct {
	Application       string    `json:"application"`
	Version           string    `json:"version"`
	ReadAt            time.Time `json:"read_at_utc"`
	Scope             Scope     `json:"scope"`
	BoundaryName      string    `json:"boundary_name"`
	Source            Source    `json:"source"`
	Filters           Filters   `json:"filters"`
	Deduplication     bool      `json:"heuristic_deduplication"`
	Quality           Quality   `json:"quality"`
	Inventory         Summary   `json:"inventory"`
	Summary           Summary   `json:"summary"`
	MatchedSites      int       `json:"matched_sites"`
	ReturnedSites     int       `json:"returned_sites"`
	Sites             []Site    `json:"sites"`
	Limitations       []string  `json:"limitations"`
}

func makeSnapshot(capture Capture, options Options, now time.Time) Snapshot {
	candidates, quality := buildCandidates(capture.Records)
	groups := candidates
	if options.Deduplicate {
		groups = deduplicate(candidates, &quality)
	}

	selected := make([]Site, 0, len(groups))
	for _, site := range groups {
		if filtered, matches := filterSite(site, options.Filters); matches {
			selected = append(selected, filtered)
		}
	}
	inventory := summarize(groups)
	summary := summarize(selected)
	matched := len(selected)
	sortSites(selected, options.Order)
	if options.Limit > 0 && len(selected) > options.Limit {
		selected = selected[:options.Limit]
	}
	if options.SummaryOnly {
		selected = selected[:0]
	}

	kind := "overpass"
	endpoint := options.Endpoint
	if options.Input != "" {
		kind = "file"
		endpoint = ""
	}
	return Snapshot{
		Application: appName, Version: version, ReadAt: now.UTC(),
		Scope: capture.Scope, BoundaryName: capture.BoundaryName,
		Source: Source{
			Provider: "OpenStreetMap via Overpass", Attribution: attribution,
			License: dataLicense, AttributionURL: attributionURL, Endpoint: endpoint,
			InputKind: kind, Generator: capture.Generator, Metadata: capture.Metadata,
		},
		Filters: options.Filters, Deduplication: options.Deduplicate,
		Quality: quality, Inventory: inventory, Summary: summary,
		MatchedSites: matched, ReturnedSites: len(selected), Sites: selected,
		Limitations: []string{
			"Counts describe mapped candidates, not an official church census.",
			"A worship tag does not verify active services or public access.",
			"Inferred religion and building type are distinct from explicit tags.",
			"Heuristic identity merging may leave duplicates or incorrectly merge a site.",
			"Overpass area matches may include features crossing the boundary; area centers may lie outside the shape.",
			"Read time and source database timestamp are not dates of physical verification.",
		},
	}
}
