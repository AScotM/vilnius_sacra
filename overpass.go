// SPDX-License-Identifier: GPL-3.0-or-later
package main

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"time"
)

const (
	defaultEndpoint = "https://overpass-api.de/api/interpreter"
	maxCaptureBytes = 16 * 1024 * 1024
	maxElements     = 10000
	attribution     = "© OpenStreetMap contributors"
	dataLicense     = "ODbL 1.0"
	attributionURL  = "https://www.openstreetmap.org/copyright"
)

type Scope struct {
	Key        string `json:"key"`
	Label      string `json:"label"`
	RelationID int64  `json:"osm_relation_id"`
}

func scopeByKey(key string) (Scope, error) {
	switch key {
	case "city":
		return Scope{Key: "city", Label: "Vilnius city", RelationID: 1529146}, nil
	case "municipality":
		return Scope{Key: "municipality", Label: "Vilnius City Municipality", RelationID: 968952}, nil
	default:
		return Scope{}, errors.New("-scope must be city or municipality")
	}
}

// Use a fixed, documented boundary relation rather than a name-only search.
// The area count and trailing candidate count guard against incomplete output.
func buildQuery(scope Scope) string {
	return fmt.Sprintf(`[out:json][timeout:45];
rel(%d)["boundary"="administrative"]->.boundary;
.boundary out tags;
.boundary map_to_area -> .searchArea;
.searchArea out count;
(
  nwr["amenity"="place_of_worship"](area.searchArea);
  nwr["disused:amenity"="place_of_worship"](area.searchArea);
  nwr["abandoned:amenity"="place_of_worship"](area.searchArea);
  nwr["historic:amenity"="place_of_worship"](area.searchArea);
  nwr["building"~"^(church|cathedral|chapel|mosque|synagogue|temple|shrine)$"](area.searchArea);
  nwr["historic"~"^(church|cathedral|chapel)$"](area.searchArea);
  nwr["disused:building"~"^(church|cathedral|chapel|mosque|synagogue|temple|shrine)$"](area.searchArea);
  nwr["abandoned:building"~"^(church|cathedral|chapel|mosque|synagogue|temple|shrine)$"](area.searchArea);
);
out body center;
out count;
`, scope.RelationID)
}

type OSMReference struct {
	Type string `json:"type"`
	ID   int64  `json:"id"`
}

func (r OSMReference) String() string {
	return fmt.Sprintf("%s/%d", r.Type, r.ID)
}

func (r OSMReference) URL() string {
	return "https://www.openstreetmap.org/" + r.String()
}

type OSMCoordinate struct {
	Lat *float64 `json:"lat"`
	Lon *float64 `json:"lon"`
}

type Member struct {
	Type string `json:"type"`
	Ref  int64  `json:"ref"`
	Role string `json:"role"`
}

type OSMElement struct {
	Type    string            `json:"type"`
	ID      int64             `json:"id"`
	Lat     *float64          `json:"lat"`
	Lon     *float64          `json:"lon"`
	Center  *OSMCoordinate    `json:"center"`
	Tags    map[string]string `json:"tags"`
	Members []Member          `json:"members"`
}

func (e OSMElement) Reference() OSMReference {
	return OSMReference{Type: e.Type, ID: e.ID}
}

type OSMMetadata struct {
	TimestampOSMBase   string `json:"timestamp_osm_base"`
	TimestampAreasBase string `json:"timestamp_areas_base,omitempty"`
	Copyright          string `json:"copyright,omitempty"`
}

type overpassResponse struct {
	Version   float64      `json:"version"`
	Generator string       `json:"generator"`
	Metadata  OSMMetadata  `json:"osm3s"`
	Remark    string       `json:"remark"`
	Elements  []OSMElement `json:"elements"`
}

type Capture struct {
	Scope        Scope
	BoundaryName string
	Metadata     OSMMetadata
	Generator    string
	Records      []OSMElement
}

func parseCount(element OSMElement, key string) (int, error) {
	if element.Type != "count" {
		return 0, errors.New("expected an Overpass count marker")
	}
	total := element.Tags[key]
	number, err := strconv.Atoi(total)
	if err != nil || number < 0 {
		return 0, fmt.Errorf("invalid Overpass count marker %q", key)
	}
	return number, nil
}

// parseCapture rejects incomplete queries, including an apparently successful
// empty response when the requested administrative area was not generated.
func parseCapture(raw []byte, scope Scope) (Capture, error) {
	if len(raw) > maxCaptureBytes {
		return Capture{}, errors.New("Overpass capture exceeds 16 MiB")
	}
	var response overpassResponse
	if err := json.Unmarshal(raw, &response); err != nil {
		return Capture{}, fmt.Errorf("decode Overpass JSON: %w", err)
	}
	if strings.TrimSpace(response.Remark) != "" {
		return Capture{}, fmt.Errorf("Overpass reported a query problem: %s", response.Remark)
	}
	if len(response.Elements) < 3 {
		return Capture{}, errors.New("response lacks the boundary and completion markers; use -query to generate a compatible capture")
	}
	if len(response.Elements)-3 > maxElements {
		return Capture{}, errors.New("response exceeds the candidate element limit")
	}

	boundary := response.Elements[0]
	if boundary.Type != "relation" || boundary.ID != scope.RelationID ||
		boundary.Tags["boundary"] != "administrative" {
		return Capture{}, fmt.Errorf("capture does not contain the requested %s boundary", scope.Label)
	}

	areaCount, err := parseCount(response.Elements[1], "total")
	if err != nil || areaCount != 1 {
		return Capture{}, errors.New("Overpass could not verify exactly one search area")
	}
	// Some versions omit the per-type area field. If present, require one.
	if _, ok := response.Elements[1].Tags["areas"]; ok {
		areas, err := parseCount(response.Elements[1], "areas")
		if err != nil || areas != 1 {
			return Capture{}, errors.New("invalid search area count")
		}
	}

	records := response.Elements[2 : len(response.Elements)-1]
	count, err := parseCount(response.Elements[len(response.Elements)-1], "total")
	if err != nil || count != len(records) {
		return Capture{}, errors.New("Overpass completion count does not match the candidate records")
	}
	for _, element := range records {
		if element.Type == "count" || element.Type == "area" {
			return Capture{}, errors.New("unexpected marker inside candidate records")
		}
	}

	name := firstNonempty(boundary.Tags["name:lt"], boundary.Tags["name"], scope.Label)
	return Capture{
		Scope: scope, BoundaryName: name, Metadata: response.Metadata,
		Generator: response.Generator, Records: records,
	}, nil
}

func readBounded(reader io.Reader) ([]byte, error) {
	data, err := io.ReadAll(io.LimitReader(reader, maxCaptureBytes+1))
	if err != nil {
		return nil, fmt.Errorf("read capture: %w", err)
	}
	if len(data) > maxCaptureBytes {
		return nil, errors.New("capture exceeds 16 MiB")
	}
	return data, nil
}

func readCaptureFile(path string) ([]byte, error) {
	info, err := os.Stat(path)
	if err != nil {
		return nil, err
	}
	if !info.Mode().IsRegular() {
		return nil, errors.New("input must be a regular file")
	}
	if info.Size() > maxCaptureBytes {
		return nil, errors.New("capture exceeds 16 MiB")
	}
	f, err := os.Open(path)
	if err != nil {
		return nil, err
	}
	defer f.Close()
	return readBounded(f)
}

func validEndpoint(raw string) error {
	parsed, err := url.Parse(raw)
	if err != nil || parsed.Hostname() == "" || parsed.User != nil ||
		parsed.RawQuery != "" || parsed.Fragment != "" {
		return errors.New("endpoint must be a URL without credentials, query, or fragment")
	}
	if parsed.Scheme == "https" {
		return nil
	}
	// Loopback HTTP is useful for a local Overpass installation and tests.
	host := parsed.Hostname()
	if parsed.Scheme == "http" && (host == "localhost" || host == "127.0.0.1" || host == "::1") {
		return nil
	}
	return errors.New("endpoint must use HTTPS (HTTP is permitted only on loopback)")
}

func newHTTPClient(timeout time.Duration) *http.Client {
	return &http.Client{
		Timeout: timeout,
		CheckRedirect: func(_ *http.Request, _ []*http.Request) error {
			return http.ErrUseLastResponse
		},
	}
}

// A single POST is deliberate. Buildings do not require rapid live polling.
func fetchCapture(ctx context.Context, client *http.Client, endpoint, query string) ([]byte, error) {
	if err := validEndpoint(endpoint); err != nil {
		return nil, err
	}
	form := url.Values{}
	form.Set("data", query)
	request, err := http.NewRequestWithContext(ctx, http.MethodPost, endpoint, strings.NewReader(form.Encode()))
	if err != nil {
		return nil, err
	}
	request.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	request.Header.Set("Accept", "application/json")
	request.Header.Set("User-Agent", appName+"/"+version+" (Vilnius sacred architecture observatory)")
	response, err := client.Do(request)
	if err != nil {
		return nil, fmt.Errorf("Overpass request failed: %w", err)
	}
	defer response.Body.Close()
	if response.StatusCode != http.StatusOK {
		retry := response.Header.Get("Retry-After")
		if retry != "" {
			return nil, fmt.Errorf("Overpass returned HTTP %d; Retry-After: %s", response.StatusCode, retry)
		}
		return nil, fmt.Errorf("Overpass returned HTTP %d; retry later or select an alternative endpoint", response.StatusCode)
	}
	if response.ContentLength > maxCaptureBytes {
		return nil, errors.New("Overpass response exceeds 16 MiB")
	}
	return readBounded(response.Body)
}

// saveRaw atomically replaces a specifically requested destination after the
// complete response has passed boundary and count validation.
func saveRaw(path string, data []byte) error {
	dir := filepath.Dir(path)
	temp, err := os.CreateTemp(dir, ".vilnius-sacra-*.tmp")
	if err != nil {
		return err
	}
	tempPath := temp.Name()
	defer os.Remove(tempPath)
	defer temp.Close()
	if _, err := temp.Write(data); err != nil {
		return err
	}
	if err := temp.Sync(); err != nil {
		return err
	}
	if err := temp.Close(); err != nil {
		return err
	}
	return os.Rename(tempPath, path)
}
