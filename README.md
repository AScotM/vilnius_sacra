# vilnius_sacra

**Vilnius Sacred Architecture Observatory — v1.0.0**

Vilnius's churches, cathedrals, chapels and places of worship are part of its
architectural and cultural identity. This open-source, terminal-first
observatory explores their mapped geographic inventory using OpenStreetMap
data and the Overpass API.

It is a companion to `vilnius_transit`: a dependency-free Go application built
for Linux, focused on carefully interpreting public geospatial data.

## Features

- Vilnius city boundary and wider Vilnius City Municipality as separate scopes.
- Counts of Christian churches, cathedrals, chapels and other worship candidates.
- Explicit versus inferred religious classification.
- Denomination, architecture type, and mapped worship/lifecycle tag statistics.
- Conservative deduplication of points, ways and relations with traceable evidence.
- Name, denomination, religion, architectural kind, status and radius filters.
- Haversine-based coordinate distance and nearest-first sorting.
- OSM IDs, site names, addresses, public websites, Wikidata IDs and available heritage tags.
- Provider timestamps, raw-record quality counters and query-completion validation.
- Table, JSON, CSV and GeoJSON exports with OpenStreetMap attribution.
- Saved raw capture analysis, mock HTTP tests and a synthetic fixture.
- GPLv3-or-later code, Go 1.27, standard library only.

## Build

Target **Go 1.27**. No external dependencies.

```bash
go version
make build
./vilnius_sacra -version
./vilnius_sacra -help
```

Fedora:

```bash
sudo dnf install golang
make build
```

Use the configured Go 1.27 toolchain if your distribution package is older.

## Quick start

```bash
# Overall Christian inventory and churches
./vilnius_sacra

# Counts without listing every mapped candidate
./vilnius_sacra -summary

# Wider administrative municipality (not Vilnius County or Vilnius District)
./vilnius_sacra -scope municipality -summary

# Explicit church kind (cathedrals and chapels are reported separately)
./vilnius_sacra -kind church

# Roman Catholic candidates
./vilnius_sacra -denomination roman_catholic -summary

# All religions and unknown-religion worship candidates
./vilnius_sacra -religion all -summary

# Search names case-insensitively
./vilnius_sacra -name "Šv."
```

The default is `-scope city -religion christian`. The table shows both:

- The size of the **entire queried and deduplicated** candidate inventory.
- Statistics for the **matched selection**, before the output limit.

The Christian count includes explicitly Christian and conservatively inferred
Christian candidates, which are always reported separately. The church +
cathedral total does not include chapels or generic worship sites.

### Vilnius scopes

| Scope | OSM boundary relation | Meaning |
|---|---:|---|
| `city` | 1529146 | Vilnius city boundary |
| `municipality` | 968952 | Vilnius City Municipality |

The relation IDs are documented in the Wikidata records for Vilnius (Q216)
and Vilnius City Municipality (Q923117). The query selects the specific
administrative relation, derives its Overpass area and validates the returned
boundary and area-completion markers. If a boundary disappears, changes its
tags or no longer has a derived area on the server, the program fails explicitly
rather than reporting zero churches. These are OSM-mapped boundaries; they are
not a substitute for official surveyed administrative geometry.

Inspect the query without contacting the provider:

```bash
./vilnius_sacra -query
./vilnius_sacra -scope municipality -query
```

Copy the resulting QL into Overpass Turbo or use a compatible Overpass endpoint
to inspect the actual source query. Do not remove its boundary and count
markers if you intend to import the resulting raw response.

## Classification

The query collects current and lifecycle-tagged worship sites and mapped
religious structures, including churches, cathedrals, chapels, mosques,
synagogues, temples and shrines. It also collects historic tags identifying
church-type buildings. Only tags returned by the query are used.

### Religion and architecture

- `religion=christian` is explicit Christian evidence.
- If the religion tag is missing, a mapped church, cathedral or chapel is
  classified as inferred Christian; an unambiguous supported denomination can
  also provide inference.
- Mosque and synagogue architecture can provide inferred Muslim or Jewish
  classification respectively. Unspecified temple or generic worship-site
  records remain unknown when no stronger evidence exists.
- An explicit religion tag takes precedence over architectural inference.
- Denominations are retained as normalized source labels, not guessed from
  names, architecture, country or address. Empty denominations are `unknown`.
- Multi-valued or unusual explicit tag strings remain as source labels;
  the default Christian filter matches the normalized exact value
  `christian`, not every possible semicolon-delimited value.

The mapped architecture categories include `church`, `cathedral`, `chapel`,
`mosque`, `synagogue`, `temple`, `shrine` and `worship-site` (unspecified
type). Category evidence identifies the relevant source tag.

### Worship/lifecycle status

| Status | Meaning |
|---|---|
| `worship-tagged` | Current-style `amenity=place_of_worship` tag without lifecycle conflict |
| `former-tagged` | Former-use or lifecycle evidence, without a current-style worship tag |
| `building-only` | Architecture/historic evidence but no current-style or former-use worship evidence |
| `conflicting-tags` | Current-style worship and former-use/lifecycle evidence both present |

**A worship tag is not proof of active services, opening hours or public access.**
A building-only record is not proof that the church is abandoned. Historic tags
are retained but do not by themselves establish current worship status.

```bash
./vilnius_sacra -status worship-tagged -summary
./vilnius_sacra -status former-tagged
./vilnius_sacra -status building-only
```

## Deduplication

The same real-world place can be represented by an OSM node, building way
and multipolygon relation. Summing these objects directly can overcount.

The application first deduplicates exact OSM type/ID pairs. Optional
heuristic grouping (enabled by default) then considers:

1. Compatible identity evidence: religion, denomination, architecture and
   Wikidata identifiers must not directly conflict.
2. Matching identity plus a relation's recorded outer membership.
3. A shared, valid Wikidata identifier with positions within 200 metres.
4. An exact normalized non-generic name, one point and one area, and a
   separation of at most 50 metres.

Distance alone is never sufficient. Different church and chapel categories
remain separate; a church and cathedral can be compatible. Nearby distinct
building polygons are not automatically merged by their name alone. If a
candidate could merge with multiple groups, it stays separate and the
ambiguity is reported.

A canonical record is chosen deterministically using building type, mapped
primitive type, location, name and worship tags. All merged OSM references,
selected original tags and merge reasons are retained in JSON/GeoJSON.
Information from a merged record can fill a field absent on the canonical record.

Disable heuristic grouping to inspect the distinct OSM object inventory:

```bash
./vilnius_sacra -dedup=false -summary
./vilnius_sacra -dedup=false -format json
```

Heuristic groups remain candidates, not an adjudicated church census.
Duplicates may remain; inappropriate merges are possible. Use the evidence
and OSM references to review individual results. The quality counters describe
exact duplicate IDs, merged candidates, ambiguous candidates and observed
nearby same-name pairs that did not match the merge policy.

## Geographic proximity

Provide coordinates explicitly as latitude,longitude in decimal degrees.
The example coordinate is an illustrative test-fixture center:

```bash
./vilnius_sacra -near 54.690000,25.280000 -radius-km 2 -sort distance -limit 10
```

Distance is computed locally using the haversine formula; the coordinates
are not added to the Overpass query. It is an approximate straight-line
distance, not route length or walking time. The radius defaults to 1 km when
a center is provided; it has no effect without `-near`.

OSM nodes use their mapped coordinates. Ways and relations use Overpass
bounding-box centers, not true centroids or verified entrances. Such centers
may even lie outside a building polygon. Overpass area membership may include
objects crossing the boundary. Records without usable coordinates remain
in non-spatial inventories but are excluded by proximity filtering.

Review your export before publishing if you used a private coordinate as
its center: JSON and GeoJSON include that proximity metadata.

## Raw capture and offline workflows

A single query per run is intentional. Church inventories do not need rapid
polling. Do not launch many concurrent instances across a fleet.

```bash
# Fetch and retain the validated provider response
./vilnius_sacra -summary -save-raw capture.json

# Analyze the same capture repeatedly, without network access
./vilnius_sacra -input capture.json -summary
./vilnius_sacra -input capture.json -kind chapel
./vilnius_sacra -input capture.json -religion all -format geojson > sacra.geojson
```

For a municipality capture, use `-scope municipality` in both the acquisition
and replay commands. A capture from the other scope is refused. Replaying a raw
capture intentionally recomputes classifications and groups. The input must be
the native JSON response from this program's query, with its boundary and
completion markers; ordinary exported GeoJSON/JSON inventory files are not raw
captures.

Raw captures are written using a private temporary file and atomic rename,
after query and basic inventory validation. An explicit `-save-raw` destination
can replace an existing file; the parent directory must already exist.

### Synthetic fixture

Test without contacting any external service:

```bash
./vilnius_sacra -input testdata/sample.json -summary
./vilnius_sacra -input testdata/sample.json -religion all
./vilnius_sacra -input testdata/sample.json -near 54.69,25.28 -radius-km 0.1 -sort distance
```

The fixture contains **invented sites**, OSM-like IDs and sample coordinates,
not actual Vilnius churches. Its expected result is 9 all-religion groups,
7 Christian candidates, 4 church-type groups and 1 cathedral-type group.
These numbers apply only to the fixture and are not estimates of the real city.

## Exports

```bash
./vilnius_sacra -format json > sacra.json
./vilnius_sacra -format csv > sacra.csv
./vilnius_sacra -format geojson > sacra.geojson
```

- **JSON**: source metadata, scope, filters, quality counters, inventory and
  matched summaries, returned records, identity evidence and limitations.
- **CSV**: selected site records with canonical/merged references, fields,
  coordinates, source attribution and ODbL license. Common formula prefixes
  in text columns receive a leading apostrophe as a mitigation; this is not
  a guarantee for every spreadsheet import. Treat external text as text.
- **GeoJSON**: point features in `[longitude, latitude]` order, with
  `geometry: null` for missing coordinates, source attribution and summaries.
  Useful for QGIS and other mapping tools. This is not a building footprint map.

For exact raw CSV strings in machine pipelines:

```bash
./vilnius_sacra -format csv -csv-raw
```

## CLI options

| Option | Default | Description |
|---|---|---|
| `-scope` | city | city or municipality |
| `-religion` | christian | normalized exact religion, unknown, or all |
| `-kind` | all | architecture kind, worship-site, or all |
| `-status` | all | mapped tag-status label or all |
| `-denomination` | all | normalized exact source denomination or unknown |
| `-name` | none | case-insensitive substring |
| `-near` | none | decimal latitude,longitude |
| `-radius-km` | 1 | proximity radius, 0 to 20,020 km |
| `-sort` | name | name, kind, denomination, distance, or id |
| `-limit` | 0 | maximum returned rows; 0 means all |
| `-summary` | false | suppress rows, table/JSON only |
| `-format` | table | table, json, csv, geojson |
| `-dedup` | true | conservative heuristic grouping |
| `-input` | none | compatible offline raw Overpass JSON |
| `-save-raw` | none | save a validated live capture |
| `-endpoint` | public Overpass interpreter | HTTPS endpoint; HTTP only on loopback |
| `-timeout` | 75s | HTTP timeout, maximum 3m |
| `-query` | false | print the QL query without network access |
| `-csv-raw` | false | disable CSV formula-prefix mitigation |
| `-version` | false | print version |

## Acquisition and limitations

The Overpass request is a single form-encoded POST with an application user
agent, a 45-second server query timeout and an adjustable HTTP timeout. It
rejects redirects, non-200 HTTP responses, oversized input (16 MiB), query
remarks, boundary mismatches and inconsistent completion counts. It refuses
captures with more than 10,000 candidates. No automatic retry or aggressive
polling is performed. If rate-limited, follow Retry-After or wait before
trying again. The standard library client supports context cancellation.

Raw OSM tags are crowdsourced and may be absent, incorrect or outdated.
The query uses the provider's mapped area and object tags; it does not
perform an official ecclesiastical census, identify worshippers, infer
service times, or verify churches in person. The OSM database timestamp is
distinct from the time the application reads the response, and neither is
a last physical inspection date.

### Data references

- OpenStreetMap copyright and ODbL: https://www.openstreetmap.org/copyright
- Overpass API: https://wiki.openstreetmap.org/wiki/Overpass_API
- Overpass QL: https://wiki.openstreetmap.org/wiki/Overpass_API/Overpass_QL
- Worship tagging: https://wiki.openstreetmap.org/wiki/Tag:amenity%3Dplace_of_worship
- Religion tagging: https://wiki.openstreetmap.org/wiki/Key:religion
- City relation: https://www.wikidata.org/wiki/Q216
- Municipality relation: https://www.wikidata.org/wiki/Q923117

The application code is licensed GPLv3-or-later. OpenStreetMap data is
separately licensed under the Open Database License (ODbL). Preserve
**© OpenStreetMap contributors** attribution and review the data license
and any endpoint conditions before redistributing snapshots or providing
a public service. The included fixture is entirely synthetic.

## Tests

```bash
make fmt
go test -v ./...
go test -race ./...
go vet ./...
```

The 29 regression tests cover query construction, response markers, scope
validation, malformed and empty responses, classification, conservative
deduplication, relation membership, proximity, filters, summaries, export
formats, CSV mitigation, HTTP status, raw saving and context cancellation.
Tests use synthetic data and local HTTP mocks, not the public provider.

## Source layout

```text
vilnius_sacra/
├── main.go         CLI and acquisition workflow
├── overpass.go     Boundary query, bounded HTTP and capture validation
├── sites.go        OSM model and evidence-based site classification
├── dedup.go        Conservative identity reconciliation
├── analytics.go    Radius filtering, statistics and snapshots
├── output.go       Table, JSON, CSV and GeoJSON rendering
├── main_test.go    Offline unit and integration tests
├── testdata/
│   └── sample.json Synthetic Overpass-style response
├── go.mod
├── Makefile
├── .gitignore
├── CHANGELOG.md
├── README.md
└── LICENSE
```

## Exit codes

- 0: success or user cancellation.
- 1: acquisition, validation, save or output failure.
- 2: invalid arguments.

## License

GNU General Public License, version 3 or (at your option) any later version.
