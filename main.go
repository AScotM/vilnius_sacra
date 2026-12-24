// SPDX-License-Identifier: GPL-3.0-or-later
package main

import (
	"context"
	"errors"
	"flag"
	"fmt"
	"io"
	"os"
	"os/signal"
	"syscall"
	"time"
)

const (
	appName = "vilnius_sacra"
	version = "1.0.0"
)

type Options struct {
	Scope       Scope
	Endpoint    string
	Input       string
	RawOut      string
	Filters     Filters
	Format      string
	Order       string
	Limit       int
	Timeout     time.Duration
	Deduplicate bool
	SummaryOnly bool
	CSVRaw      bool
	QueryOnly   bool
	ShowVersion bool
}

func parseOptions(args []string, stderr io.Writer) (Options, error) {
	var opts Options
	var scope, near string
	var radius float64

	flags := flag.NewFlagSet(appName, flag.ContinueOnError)
	flags.SetOutput(stderr)
	flags.StringVar(&scope, "scope", "city", "city or municipality")
	flags.StringVar(&opts.Endpoint, "endpoint", defaultEndpoint, "Overpass interpreter URL")
	flags.StringVar(&opts.Input, "input", "", "parse a compatible saved Overpass JSON capture")
	flags.StringVar(&opts.RawOut, "save-raw", "", "save the validated live JSON capture")
	flags.StringVar(&opts.Filters.Religion, "religion", "christian", "religion label, unknown, or all")
	flags.StringVar(&opts.Filters.Kind, "kind", "all", "church, cathedral, chapel, mosque, synagogue, temple, shrine, worship-site, or all")
	flags.StringVar(&opts.Filters.Status, "status", "all", "worship-tagged, former-tagged, building-only, conflicting-tags, or all")
	flags.StringVar(&opts.Filters.Denomination, "denomination", "all", "exact denomination label, unknown, or all")
	flags.StringVar(&opts.Filters.Name, "name", "", "case-insensitive name substring")
	flags.StringVar(&near, "near", "", "proximity center in latitude,longitude")
	flags.Float64Var(&radius, "radius-km", 1, "proximity radius in km")
	flags.StringVar(&opts.Format, "format", "table", "table, json, csv, or geojson")
	flags.StringVar(&opts.Order, "sort", "name", "name, kind, denomination, distance, or id")
	flags.IntVar(&opts.Limit, "limit", 0, "maximum displayed records; zero means all")
	flags.DurationVar(&opts.Timeout, "timeout", 75*time.Second, "HTTP timeout (maximum 3m)")
	flags.BoolVar(&opts.Deduplicate, "dedup", true, "conservative heuristic identity merging")
	flags.BoolVar(&opts.SummaryOnly, "summary", false, "show summary only (table/json)")
	flags.BoolVar(&opts.CSVRaw, "csv-raw", false, "preserve exact CSV text without formula-prefix mitigation")
	flags.BoolVar(&opts.QueryOnly, "query", false, "print the Overpass QL query without network access")
	flags.BoolVar(&opts.ShowVersion, "version", false, "print program version")
	flags.Usage = func() {
		fmt.Fprintln(stderr, "vilnius_sacra — Sacred architecture observatory")
		fmt.Fprintln(stderr, "Usage: vilnius_sacra [options]")
		flags.PrintDefaults()
	}
	if err := flags.Parse(args); err != nil {
		return opts, err
	}
	if flags.NArg() != 0 {
		return opts, errors.New("unexpected positional argument")
	}
	if opts.ShowVersion {
		return opts, nil
	}
	var err error
	opts.Scope, err = scopeByKey(normalized(scope))
	if err != nil {
		return opts, err
	}
	opts.Filters.Religion = normalized(opts.Filters.Religion)
	opts.Filters.Denomination = normalized(opts.Filters.Denomination)
	opts.Filters.Name = normalized(opts.Filters.Name)
	opts.Filters.Kind = normalized(opts.Filters.Kind)
	opts.Filters.Status = normalized(opts.Filters.Status)
	if opts.Filters.Religion == "" || opts.Filters.Denomination == "" {
		return opts, errors.New("religion and denomination filters cannot be empty")
	}
	if opts.Filters.Kind != "all" && opts.Filters.Kind != "worship-site" && !knownKind(opts.Filters.Kind) {
		return opts, errors.New("unknown -kind value")
	}
	switch opts.Filters.Status {
	case "all", "worship-tagged", "former-tagged", "building-only", "conflicting-tags":
	default:
		return opts, errors.New("unknown -status value")
	}
	switch opts.Format {
	case "table", "json", "csv", "geojson":
	default:
		return opts, errors.New("-format must be table, json, csv, or geojson")
	}
	switch opts.Order {
	case "name", "kind", "denomination", "distance", "id":
	default:
		return opts, errors.New("-sort must be name, kind, denomination, distance, or id")
	}
	opts.Filters.Proximity, err = parseProximity(near, radius)
	if err != nil {
		return opts, err
	}
	if opts.Order == "distance" && opts.Filters.Proximity == nil {
		return opts, errors.New("-sort distance requires -near")
	}
	if opts.Limit < 0 {
		return opts, errors.New("-limit must be nonnegative")
	}
	if opts.Timeout <= 0 || opts.Timeout > 3*time.Minute {
		return opts, errors.New("-timeout must be positive and at most 3m")
	}
	if opts.SummaryOnly && opts.Format != "table" && opts.Format != "json" {
		return opts, errors.New("-summary requires table or JSON output")
	}
	if opts.CSVRaw && opts.Format != "csv" {
		return opts, errors.New("-csv-raw requires CSV output")
	}
	if opts.Input != "" && opts.RawOut != "" {
		return opts, errors.New("-save-raw requires a live capture")
	}
	if opts.QueryOnly && (opts.Input != "" || opts.RawOut != "") {
		return opts, errors.New("-query cannot be combined with -input or -save-raw")
	}
	if err := validEndpoint(opts.Endpoint); err != nil {
		return opts, err
	}
	return opts, nil
}

func collect(ctx context.Context, opts Options) ([]byte, error) {
	if opts.Input != "" {
		return readCaptureFile(opts.Input)
	}
	client := newHTTPClient(opts.Timeout)
	defer client.CloseIdleConnections()
	return fetchCapture(ctx, client, opts.Endpoint, buildQuery(opts.Scope))
}

func run(ctx context.Context, args []string, stdout, stderr io.Writer) int {
	opts, err := parseOptions(args, stderr)
	if errors.Is(err, flag.ErrHelp) {
		return 0
	}
	if err != nil {
		fmt.Fprintln(stderr, appName+":", terminalText(err.Error()))
		return 2
	}
	if opts.ShowVersion {
		fmt.Fprintln(stdout, appName, version)
		return 0
	}
	if opts.QueryOnly {
		if _, err := fmt.Fprint(stdout, buildQuery(opts.Scope)); err != nil {
			fmt.Fprintln(stderr, "output:", terminalText(err.Error()))
			return 1
		}
		return 0
	}
	if ctx.Err() != nil {
		return 0
	}

	raw, err := collect(ctx, opts)
	if ctx.Err() != nil {
		return 0
	}
	if err != nil {
		fmt.Fprintln(stderr, "acquisition:", terminalText(err.Error()))
		return 1
	}
	capture, err := parseCapture(raw, opts.Scope)
	if err != nil {
		fmt.Fprintln(stderr, "validation:", terminalText(err.Error()))
		return 1
	}
	snapshot := makeSnapshot(capture, opts, time.Now())
	if len(capture.Records) > 0 && snapshot.Inventory.Sites == 0 {
		fmt.Fprintln(stderr, "validation: nonempty capture has no valid mapped candidates")
		return 1
	}
	if opts.RawOut != "" {
		if err := saveRaw(opts.RawOut, raw); err != nil {
			fmt.Fprintln(stderr, "save capture:", terminalText(err.Error()))
			return 1
		}
	}
	for _, warning := range snapshot.Quality.Warnings {
		fmt.Fprintln(stderr, "warning:", terminalText(warning))
	}
	if err := writeSnapshot(stdout, snapshot, opts.Format, opts.CSVRaw); err != nil {
		fmt.Fprintln(stderr, "output:", terminalText(err.Error()))
		return 1
	}
	return 0
}

func main() {
	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	code := run(ctx, os.Args[1:], os.Stdout, os.Stderr)
	stop()
	os.Exit(code)
}
