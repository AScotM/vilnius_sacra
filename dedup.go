// SPDX-License-Identifier: GPL-3.0-or-later
package main

import (
	"sort"
	"strings"
)

const (
	nameMergeDistanceKM = 0.050
	wikidataDistanceKM  = 0.200
)

func identityNames(site Site) []string {
	var keys []string
	seen := make(map[string]bool)
	for _, name := range []string{site.Name, site.NameLT, site.NameEN} {
		key := normalized(name)
		// Avoid using a non-distinct generic label as evidence of identity.
		switch key {
		case "", "church", "chapel", "cathedral", "bažnyčia", "koplyčia", "katedra", "place of worship":
			continue
		}
		if !seen[key] {
			keys = append(keys, key)
			seen[key] = true
		}
	}
	return keys
}

func matchingName(a, b Site) bool {
	for _, nameA := range identityNames(a) {
		for _, nameB := range identityNames(b) {
			if nameA == nameB {
				return true
			}
		}
	}
	return false
}

func compatibleIdentity(a, b Site) bool {
	if a.Religion != "unknown" && b.Religion != "unknown" &&
		a.Religion != b.Religion {
		return false
	}
	if a.Denomination != "unknown" && b.Denomination != "unknown" &&
		a.Denomination != b.Denomination {
		return false
	}
	// A cathedral is also a church. Distinct chapels and churches should
	// remain separate even when they share an address or site name.
	if a.Kind != b.Kind && a.Kind != "worship-site" && b.Kind != "worship-site" {
		if !((a.Kind == "church" && b.Kind == "cathedral") ||
			(a.Kind == "cathedral" && b.Kind == "church")) {
			return false
		}
	}
	if knownIdentity(a.Wikidata) && knownIdentity(b.Wikidata) && a.Wikidata != b.Wikidata {
		return false
	}
	return true
}

func structurallyRelated(a, b Site) bool {
	for _, ref := range a.References {
		if b.outerMembers[ref] {
			return true
		}
	}
	for _, ref := range b.References {
		if a.outerMembers[ref] {
			return true
		}
	}
	return false
}

// Only shared identity evidence can trigger a merge. Distance by itself never
// merges churches, as nearby chapels and buildings can be independent sites.
func mergeReason(a, b Site) string {
	if !compatibleIdentity(a, b) {
		return ""
	}

	sameName := matchingName(a, b)
	sameWikidata := knownIdentity(a.Wikidata) && a.Wikidata == b.Wikidata

	if structurallyRelated(a, b) && (sameName || sameWikidata) {
		return "matching identity and relation outer member"
	}
	if a.Position == nil || b.Position == nil {
		return ""
	}
	distance := distanceKM(*a.Position, *b.Position)
	if sameWikidata && distance <= wikidataDistanceKM {
		return "same Wikidata identifier within 200 m"
	}
	// For approximate name matching, require a point versus an area. Two
	// different building polygons are not automatically the same church.
	pointAndArea := (a.Reference.Type == "node") != (b.Reference.Type == "node")
	if sameName && pointAndArea && distance <= nameMergeDistanceKM {
		return "same normalized name, node/area pair within 50 m"
	}
	return ""
}

func fillMissing(target *string, value string) {
	if strings.TrimSpace(*target) == "" {
		*target = value
	}
}

func mergeSite(target *Site, source Site, reason string) {
	fillMissing(&target.Name, source.Name)
	fillMissing(&target.NameLT, source.NameLT)
	fillMissing(&target.NameEN, source.NameEN)
	fillMissing(&target.Address, source.Address)
	fillMissing(&target.StartDate, source.StartDate)
	fillMissing(&target.Wikidata, source.Wikidata)
	fillMissing(&target.Historic, source.Historic)
	fillMissing(&target.Heritage, source.Heritage)
	fillMissing(&target.Website, source.Website)

	if target.Kind == "worship-site" ||
		(target.Kind == "church" && source.Kind == "cathedral") {
		target.Kind = source.Kind
		target.KindEvidence = source.KindEvidence
	}
	if target.Religion == "unknown" ||
		(source.ReligionEvidence == "explicit religion tag" &&
			target.ReligionEvidence != "explicit religion tag") {
		target.Religion = source.Religion
		target.ReligionEvidence = source.ReligionEvidence
	}
	if target.Denomination == "unknown" {
		target.Denomination = source.Denomination
	}
	if target.Position == nil && source.Position != nil {
		target.Position = source.Position
	}
	target.WorshipTagged = target.WorshipTagged || source.WorshipTagged
	target.FormerTagged = target.FormerTagged || source.FormerTagged
	target.Status = statusLabel(target.WorshipTagged, target.FormerTagged)
	target.References = append(target.References, source.References...)
	target.Evidence = append(target.Evidence, source.Evidence...)
	target.MergeReasons = append(target.MergeReasons, reason)
	for member := range source.outerMembers {
		target.outerMembers[member] = true
	}
}

func identityKeys(site Site) []string {
	keys := make([]string, 0, 4)
	for _, name := range identityNames(site) {
		keys = append(keys, "name:"+name)
	}
	if knownIdentity(site.Wikidata) {
		keys = append(keys, "wikidata:"+site.Wikidata)
	}
	return keys
}

// Group candidates deterministically, using an identity index to avoid
// comparing every unrelated OSM object. Multiple plausible matches are
// deliberately left unresolved.
func deduplicate(candidates []Site, quality *Quality) []Site {
	orderCandidates(candidates)
	groups := make([]Site, 0, len(candidates))
	index := make(map[string]map[int]bool)

	addIndex := func(site Site, position int) {
		for _, key := range identityKeys(site) {
			if index[key] == nil {
				index[key] = make(map[int]bool)
			}
			index[key][position] = true
		}
	}

	for _, candidate := range candidates {
		possible := make(map[int]bool)
		for _, key := range identityKeys(candidate) {
			for position := range index[key] {
				possible[position] = true
			}
		}
		positions := make([]int, 0, len(possible))
		for position := range possible {
			positions = append(positions, position)
		}
		sort.Ints(positions)

		matches := make(map[int]string)
		for _, position := range positions {
			target := groups[position]
			if reason := mergeReason(target, candidate); reason != "" {
				matches[position] = reason
			} else if target.Position != nil && candidate.Position != nil &&
				matchingName(target, candidate) &&
				distanceKM(*target.Position, *candidate.Position) <= nameMergeDistanceKM {
				quality.NearbyUnmergedNameMatches++
			}
		}
		if len(matches) == 1 {
			for position, reason := range matches {
				mergeSite(&groups[position], candidate, reason)
				addIndex(groups[position], position)
			}
			quality.MergedCandidates++
			continue
		}
		if len(matches) > 1 {
			quality.AmbiguousMergeCandidates++
			quality.warn(candidate.Reference.String() + ": multiple possible identity matches; kept separate")
		}
		groups = append(groups, candidate)
		addIndex(candidate, len(groups)-1)
	}
	return groups
}
