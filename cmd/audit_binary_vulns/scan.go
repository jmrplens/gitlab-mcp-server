// Copyright (c) 2026 José M. Requena Plens
// SPDX-License-Identifier: MIT

package main

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"strings"

	"golang.org/x/vuln/scan"
)

// finding is one advisory govulncheck matched against one module of a binary.
type finding struct {
	osv     string
	module  string
	version string
	fixed   string
}

// scanResult is what one govulncheck run said about one binary.
//
// The scanner's version is not kept: govulncheck reports the version of the
// main module of the process it runs in, which here is this repository, so
// the field reads v0.0.0. The version that scanned is the one go.mod pins.
type scanResult struct {
	db         string
	dbModified string
	goVersion  string
	modules    int
	// main is the module the binary was built from, as its build information
	// records it, or the zero value when the scan named none.
	main     module
	findings []finding
	// summaries holds the one-line summary of every advisory the run printed,
	// by id, which is how a finding is described without a second lookup.
	summaries map[string]string
	// ranges holds the SEMVER ranges every advisory the run printed gives for
	// each module it names, by id and then by module path, which is how a
	// finding against the main module is judged again at the version the
	// release stamps.
	ranges map[string]map[string][]osvRange
}

// module is one module a binary's build information names.
type module struct {
	Path    string `json:"path"`
	Version string `json:"version"`
}

// osvAffected is one entry of an advisory's affected list, reduced to the
// module it names and the version ranges it gives.
type osvAffected struct {
	Package struct {
		Name string `json:"name"`
	} `json:"package"`
	Ranges []osvRange `json:"ranges"`
}

// scanMessage is one object of govulncheck's JSON stream, reduced to the
// fields this command reads. The stream's schema is the Message type of
// golang.org/x/vuln/internal/govulncheck, protocol v1.0.0.
type scanMessage struct {
	Config *struct {
		DB             string `json:"db"`
		DBLastModified string `json:"db_last_modified"`
	} `json:"config"`
	SBOM *struct {
		GoVersion string   `json:"go_version"`
		Modules   []module `json:"modules"`
		// Roots is the main module's path when the scan is of a binary.
		Roots []string `json:"roots"`
	} `json:"SBOM"`
	OSV *struct {
		ID       string        `json:"id"`
		Summary  string        `json:"summary"`
		Affected []osvAffected `json:"affected"`
	} `json:"osv"`
	Finding *struct {
		OSV          string `json:"osv"`
		FixedVersion string `json:"fixed_version"`
		Trace        []struct {
			Module  string `json:"module"`
			Version string `json:"version"`
		} `json:"trace"`
	} `json:"finding"`
}

// scanBinary runs govulncheck over one binary at module grain.
//
// It runs in this process rather than as a child, so the version is the one
// go.mod pins and nothing on PATH can stand in for it. Start is joined with
// Wait because Start's only failure is being called twice, which a fresh
// command never is, and both go through the one error the caller sees.
func scanBinary(ctx context.Context, db, path string) (scanResult, error) {
	var stdout, stderr bytes.Buffer
	cmd := scan.Command(ctx, "-mode=binary", "-scan=module", "-format=json", "-db="+db, path)
	cmd.Stdin = strings.NewReader("")
	cmd.Stdout, cmd.Stderr = &stdout, &stderr
	if err := errors.Join(cmd.Start(), cmd.Wait()); err != nil {
		return scanResult{}, fmt.Errorf("govulncheck on %s: %w: %s", path, err, strings.TrimSpace(stderr.String()))
	}
	return parseScan(&stdout)
}

// parseScan reads govulncheck's JSON stream.
//
// A stream without its configuration or without the module list of the binary
// is refused rather than read as a clean scan: empty output and a scan that
// found nothing would otherwise look the same, and only one of them is a
// binary somebody checked.
func parseScan(r io.Reader) (scanResult, error) {
	result := scanResult{summaries: map[string]string{}, ranges: map[string]map[string][]osvRange{}}
	sawConfig, sawSBOM := false, false
	decoder := json.NewDecoder(r)
	for {
		var msg scanMessage
		err := decoder.Decode(&msg)
		if errors.Is(err, io.EOF) {
			break
		}
		if err != nil {
			return scanResult{}, fmt.Errorf("reading govulncheck's output: %w", err)
		}
		if msg.Config != nil {
			sawConfig = true
			result.db = msg.Config.DB
			result.dbModified = msg.Config.DBLastModified
		}
		if msg.SBOM != nil {
			sawSBOM = true
			result.goVersion = msg.SBOM.GoVersion
			result.modules = len(msg.SBOM.Modules)
			result.main = mainModule(msg.SBOM.Roots, msg.SBOM.Modules)
		}
		if msg.OSV != nil {
			result.summaries[msg.OSV.ID] = msg.OSV.Summary
			result.ranges[msg.OSV.ID] = rangesByModule(msg.OSV.Affected)
		}
		if msg.Finding != nil {
			f := finding{osv: msg.Finding.OSV, fixed: msg.Finding.FixedVersion}
			if len(msg.Finding.Trace) > 0 {
				f.module, f.version = msg.Finding.Trace[0].Module, msg.Finding.Trace[0].Version
			}
			result.findings = append(result.findings, f)
		}
	}
	if !sawConfig || !sawSBOM {
		return scanResult{}, errors.New("govulncheck's output carries no configuration or no module list, so it is not a scan of a binary")
	}
	return result, nil
}
