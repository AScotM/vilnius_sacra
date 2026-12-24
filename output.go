// SPDX-License-Identifier: GPL-3.0-or-later
package main

import (
	"encoding/csv"
	"encoding/json"
	"fmt"
	"io"
	"strconv"
	"strings"
	"text/tabwriter"
	"unicode"
)

// Terminal output must never interpret control sequences from source tags.
func terminalText(value string) string {
	value = strings.Map(func(r rune) rune {
		if unicode.IsControl(r) || unicode.Is(unicode.Cf, r) {
			return ' '
		}
		return r
	}, value)
	if strings.TrimSpace(value) == "" {
		return "-"
	}
	return value
}

// Mitigate common spreadsheet formula prefixes in untrusted text columns.
// Raw CSV and JSON retain original strings for machine processing.
func csvText(value string, raw bool) string {
	if raw || value == "" {
		return value
	}
	trimmed := strings.TrimLeftFunc(value, func(r rune) bool {
		return unicode.IsSpace(r) || unicode.IsControl(r) || unicode.Is(unicode.Cf, r)
	})
	prefix := value[:len(value)-len(trimmed)]
	if strings.ContainsAny(prefix, "\t\r\n") ||
		(trimmed != "" && strings.ContainsRune("=+-@", rune(trimmed[0]))) {
		return "'" + value
	}
	return value
}

func coordinates(site Site) (string, string) {
	if site.Position == nil {
		return "", ""
	}
	return strconv.FormatFloat(site.Position.Latitude, 'f', 6, 64),
		strconv.FormatFloat(site.Position.Longitude, 'f', 6, 64)
}

func distanceText(site Site) string {
	if site.DistanceKM == nil {
		return ""
	}
	return strconv.FormatFloat(*site.DistanceKM, 'f', 3, 64)
}

func referenceList(refs []OSMReference) string {
	values := make([]string, 0, len(refs))
	for _, ref := range refs {
		values = append(values, ref.String())
	}
	return strings.Join(values, ";")
}

func countsText(groups []Count) string {
	values := make([]string, 0, len(groups))
	for _, group := range groups {
		values = append(values, fmt.Sprintf("%s=%d", terminalText(group.Label), group.Count))
	}
	if len(values) == 0 {
		return "-"
	}
	return strings.Join(values, " | ")
}

func renderTable(w io.Writer, snapshot Snapshot) error {
	s, inventory, q := snapshot.Summary, snapshot.Inventory, snapshot.Quality
	if _, err := fmt.Fprintf(w,
		"VILNIUS SACRA %s\n"+
			"Sacred architecture observatory\n"+
			"Scope: %s (%s; relation/%d)\n"+
			"Source: %s (%s)\n"+
			"%s — %s | %s\n"+
			"Read at: %s\n"+
			"OSM database: %s\n"+
			"Inventory: %d mapped groups | %d matched | %d displayed\n"+
			"Raw records: %d | rejected: %d | duplicate IDs: %d | merged: %d\n"+
			"Identity merging: %t | ambiguous candidates: %d | nearby unmerged same-name pairs: %d\n"+
			"Filters: religion=%s | kind=%s | status=%s | denomination=%s\n",
		snapshot.Version, snapshot.Scope.Label, terminalText(snapshot.BoundaryName),
		snapshot.Scope.RelationID, snapshot.Source.Provider, snapshot.Source.InputKind,
		snapshot.Source.Attribution, snapshot.Source.License, snapshot.Source.AttributionURL,
		snapshot.ReadAt.Format("2006-01-02 15:04:05 UTC"),
		terminalText(snapshot.Source.Metadata.TimestampOSMBase),
		inventory.Sites, snapshot.MatchedSites, snapshot.ReturnedSites,
		q.RawCandidates, q.RejectedCandidates, q.DuplicateReferences, q.MergedCandidates,
		snapshot.Deduplication, q.AmbiguousMergeCandidates, q.NearbyUnmergedNameMatches,
		terminalText(snapshot.Filters.Religion), terminalText(snapshot.Filters.Kind),
		terminalText(snapshot.Filters.Status), terminalText(snapshot.Filters.Denomination)); err != nil {
		return err
	}
	if snapshot.Filters.Name != "" {
		if _, err := fmt.Fprintf(w, "Name search: %s\n", terminalText(snapshot.Filters.Name)); err != nil {
			return err
		}
	}
	if snapshot.Filters.Proximity != nil {
		p := snapshot.Filters.Proximity
		if _, err := fmt.Fprintf(w, "Distance filter: %.6f, %.6f | %.3f km radius\n",
			p.Latitude, p.Longitude, p.RadiusKM); err != nil {
			return err
		}
	}
	if _, err := fmt.Fprintf(w,
		"\nCHRISTIAN INVENTORY (matched selection; before display limit)\n"+
			"Christian candidates: %d (explicit: %d | inferred: %d)\n"+
			"Churches: %d | cathedrals: %d | church + cathedral: %d\n"+
			"Chapels: %d | other/unspecified kind: %d\n"+
			"\nTAG STATUS (all matched candidates)\n"+
			"Worship-tagged: %d | former-tagged: %d | building-only: %d | conflicting: %d\n"+
			"Coordinates: %d present | %d unavailable | unnamed: %d\n"+
			"By religion: %s\nBy denomination: %s\nBy kind: %s\n"+
			"\nCounts describe mapped candidates, not an official census or verified opening status.\n",
		s.ChristianCandidates, s.ChristianExplicit, s.ChristianInferred,
		s.ChristianChurches, s.ChristianCathedrals, s.ChristianChurchOrCathedral,
		s.ChristianChapels, s.ChristianOther, s.WorshipTagged, s.FormerTagged,
		s.BuildingOnly, s.ConflictingTags, s.WithCoordinates, s.WithoutCoordinates,
		s.Sites-s.Named, countsText(s.ByReligion), countsText(s.ByDenomination),
		countsText(s.ByKind)); err != nil {
		return err
	}

	if len(snapshot.Sites) == 0 {
		return nil
	}
	if _, err := fmt.Fprintln(w, "\nMAPPED SITE INVENTORY"); err != nil {
		return err
	}
	table := tabwriter.NewWriter(w, 0, 4, 2, ' ', 0)
	if _, err := fmt.Fprintln(table,
		"NAME\tKIND\tDENOMINATION\tSTATUS\tLATITUDE\tLONGITUDE\tDIST(km)\tOSM REF\tADDRESS"); err != nil {
		return err
	}
	for _, site := range snapshot.Sites {
		lat, lon := coordinates(site)
		if _, err := fmt.Fprintf(table, "%s\t%s\t%s\t%s\t%s\t%s\t%s\t%s\t%s\n",
			terminalText(site.Name), terminalText(site.Kind),
			terminalText(site.Denomination), terminalText(site.Status),
			terminalText(lat), terminalText(lon), terminalText(distanceText(site)),
			site.Reference.String(), terminalText(site.Address)); err != nil {
			return err
		}
	}
	return table.Flush()
}

func renderJSON(w io.Writer, snapshot Snapshot) error {
	encoder := json.NewEncoder(w)
	encoder.SetIndent("", "  ")
	return encoder.Encode(snapshot)
}

func renderCSV(w io.Writer, snapshot Snapshot, raw bool) error {
	writer := csv.NewWriter(w)
	header := []string{
		"read_at_utc", "osm_base_timestamp", "scope", "osm_reference",
		"osm_references", "osm_url", "name", "name_lt", "name_en",
		"kind", "kind_evidence", "religion", "religion_evidence",
		"denomination", "status", "worship_tagged", "former_tagged",
		"latitude", "longitude", "coordinate_method", "distance_km",
		"address", "wikidata", "historic", "heritage", "start_date",
		"website", "attribution", "data_license", "attribution_url",
	}
	if err := writer.Write(header); err != nil {
		return err
	}
	for _, site := range snapshot.Sites {
		text := func(value string) string { return csvText(value, raw) }
		lat, lon := coordinates(site)
		method := ""
		if site.Position != nil {
			method = site.Position.Method
		}
		row := []string{
			snapshot.ReadAt.Format("2006-01-02T15:04:05Z"),
			text(snapshot.Source.Metadata.TimestampOSMBase),
			snapshot.Scope.Key, site.Reference.String(), referenceList(site.References),
			site.OSMURL, text(site.Name), text(site.NameLT), text(site.NameEN),
			text(site.Kind), text(site.KindEvidence), text(site.Religion), text(site.ReligionEvidence),
			text(site.Denomination), text(site.Status), strconv.FormatBool(site.WorshipTagged),
			strconv.FormatBool(site.FormerTagged), lat, lon, method, distanceText(site),
			text(site.Address), text(site.Wikidata), text(site.Historic),
			text(site.Heritage), text(site.StartDate), text(site.Website),
			snapshot.Source.Attribution, snapshot.Source.License, snapshot.Source.AttributionURL,
		}
		if err := writer.Write(row); err != nil {
			return err
		}
	}
	writer.Flush()
	return writer.Error()
}

type Geometry struct {
	Type        string     `json:"type"`
	Coordinates [2]float64 `json:"coordinates"`
}

type Feature struct {
	Type       string    `json:"type"`
	ID         string    `json:"id"`
	Geometry   *Geometry `json:"geometry"`
	Properties Site      `json:"properties"`
}

type FeatureCollection struct {
	Type            string    `json:"type"`
	Version         string    `json:"version"`
	Scope           Scope     `json:"scope"`
	Source          Source    `json:"source"`
	ReadAt          string    `json:"read_at_utc"`
	Filters         Filters   `json:"filters"`
	Deduplication   bool      `json:"heuristic_deduplication"`
	Inventory       Summary   `json:"inventory"`
	Summary         Summary   `json:"summary"`
	Quality         Quality   `json:"quality"`
	ReturnedSites   int       `json:"returned_sites"`
	Limitations     []string  `json:"limitations"`
	Features        []Feature `json:"features"`
}

func renderGeoJSON(w io.Writer, snapshot Snapshot) error {
	collection := FeatureCollection{
		Type: "FeatureCollection", Version: snapshot.Version,
		Scope: snapshot.Scope, Source: snapshot.Source,
		ReadAt: snapshot.ReadAt.Format("2006-01-02T15:04:05Z"),
		Filters: snapshot.Filters, Deduplication: snapshot.Deduplication,
		Inventory: snapshot.Inventory, Summary: snapshot.Summary,
		Quality: snapshot.Quality, ReturnedSites: snapshot.ReturnedSites,
		Limitations: snapshot.Limitations, Features: make([]Feature, 0, len(snapshot.Sites)),
	}
	for _, site := range snapshot.Sites {
		var geometry *Geometry
		if site.Position != nil {
			geometry = &Geometry{
				Type: "Point",
				Coordinates: [2]float64{site.Position.Longitude, site.Position.Latitude},
			}
		}
		collection.Features = append(collection.Features, Feature{
			Type: "Feature", ID: site.Reference.String(), Geometry: geometry, Properties: site,
		})
	}
	encoder := json.NewEncoder(w)
	encoder.SetIndent("", "  ")
	return encoder.Encode(collection)
}

func writeSnapshot(w io.Writer, snapshot Snapshot, format string, rawCSV bool) error {
	switch format {
	case "table":
		return renderTable(w, snapshot)
	case "json":
		return renderJSON(w, snapshot)
	case "csv":
		return renderCSV(w, snapshot, rawCSV)
	case "geojson":
		return renderGeoJSON(w, snapshot)
	default:
		return fmt.Errorf("unsupported output format %q", format)
	}
}
