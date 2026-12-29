// Copyright (c) 2026 José M. Requena Plens
// SPDX-License-Identifier: MIT

//go:build e2e

// settings.go is what a run asked to be complete (E2E_GATE_SKIPS=true) has to
// be started with so that its skip gate can pass, which scenario such a run
// runs last, in a final pass of its own, and how the statuses of its passes
// and its gate add up to the run's.
//
// The judgement of the skips is cmd/audit_e2e_coverage -check-skips, whose
// table of declared skips is cmd/audit_e2e_coverage/skip_declarations.go;
// gates.go hands the run's streams to it.

package main

import (
	"path/filepath"
	"regexp"

	"github.com/joho/godotenv"
)

// throttleProbeSwitch is the switch that lets the throttle probe of
// test/e2e/gitlab/ce run.
const throttleProbeSwitch = "E2E_AUTH_THROTTLE_PROBE"

// finalPass is the scenario a complete run of a runtime runs last: its
// package under test/e2e/gitlab, its test and the switch that lets it run.
type finalPass struct {
	Package string
	Test    string
	Switch  string
}

// finalPasses are the scenarios complete runs run last, by runtime. On ce and
// on ee-free, the two that run the ce package, that is the throttle probe of
// issue 954, which turns GitLab's unauthenticated API throttle on for the
// whole instance: run beside the other packages, a probe cut short before its
// cleanup would leave the throttle on for every one after it. So the main pass
// skips it with the switch off, and the run makes it alone, with the switch
// on, in a final pass on the stack the main pass ran on and before the one
// teardown: nothing runs after it on the instance it changed, and no second
// stack is booted for it.
//
// Each entry answers a runs-last declaration of
// cmd/audit_e2e_coverage/skip_declarations.go, and that table's test reads
// this literal to hold the two to each other, so it stays a literal of keyed
// fields with string values.
var finalPasses = map[string]finalPass{
	"ce": {
		Package: "ce",
		Test:    "TestAuthThrottle_InvalidTokens_SpendTheAddressUnauthenticatedAllowance",
		Switch:  throttleProbeSwitch,
	},
	"ee-free": {
		Package: "ce",
		Test:    "TestAuthThrottle_InvalidTokens_SpendTheAddressUnauthenticatedAllowance",
		Switch:  throttleProbeSwitch,
	},
}

// completeRunFiles are the dotenv files a complete run's settings are looked
// for in, after the environment and in the harness's order: the file
// E2E_ENV_FILE names, then the repository .env. test/e2e/.env.docker, which
// the harness reads between the two, is not asked: provisioning writes it
// afresh and never with a key a complete run asks about.
func (o *orchestrator) completeRunFiles() []string {
	var files []string
	if named := o.get("E2E_ENV_FILE"); named != "" {
		files = append(files, named)
	}
	return append(files, filepath.Join(o.root, ".env"))
}

// completeRunValue returns the value the caller gave a key, looked for where
// the harness looks and in its order (the process environment, then each
// dotenv file named), read the way the harness reads them, and the empty
// string when none gives one. An empty value gives none.
func (o *orchestrator) completeRunValue(key string, files []string) string {
	if value := o.get(key); value != "" {
		return value
	}
	for _, file := range files {
		if value := readDotenv(file)[key]; value != "" {
			return value
		}
	}
	return ""
}

// completeRunExternalNetwork returns the E2E_EXTERNAL_NETWORK a complete run
// is started with: the value the caller gave, wherever completeRunValue finds
// it, and true when the caller gave none, since the host running a complete
// run has Internet. The run exports it, so the harness reads that value
// whatever the files say, and a false written in .env is honored rather than
// outranked by a default.
func (o *orchestrator) completeRunExternalNetwork(files []string) string {
	if value := o.completeRunValue("E2E_EXTERNAL_NETWORK", files); value != "" {
		return value
	}
	return "true"
}

// trueWord is true in any case, the way the harness and the probe read a
// switch.
var trueWord = regexp.MustCompile(`^(?i:true)$`)

// completeRunRefusal returns why a run asked to be complete cannot be, one
// reason each, and nothing when it can. A complete run is held to the skips
// its runtime declares, and none is declared for a scenario the run chose to
// leave out, so the gate would fail such a run after an hour of tests for a
// reason known before the first. E2E_BITBUCKET is read the way the run reads
// it, on the exact word true.
//
// The throttle probe's switch is refused for a different reason: a complete
// run turns it on for its final pass alone, and a switch a person set would
// have the main pass run the probe beside the other packages, where a probe
// cut short would leave the throttle on for the ones after it.
func completeRunRefusal(externalNetwork, bitbucket, throttleProbe string) []string {
	var reasons []string
	if !trueWord.MatchString(externalNetwork) {
		reasons = append(reasons, "E2E_EXTERNAL_NETWORK is '"+externalNetwork+"', so the GitHub, Gists and Bitbucket Cloud importers, which call a public URL, would skip")
	}
	if bitbucket != "true" {
		reasons = append(reasons, "E2E_BITBUCKET is '"+bitbucket+"', so the Bitbucket fixture would not start and the Bitbucket Server import would skip")
	}
	if trueWord.MatchString(throttleProbe) {
		reasons = append(reasons, "E2E_AUTH_THROTTLE_PROBE is '"+throttleProbe+"', so the main pass would run the throttle probe beside the other packages, "+
			"where a probe cut short would leave GitLab's unauthenticated API throttle on for the ones after it; "+
			"a complete run turns the switch on for its final pass alone, so leave it unset")
	}
	return reasons
}

// runStatusAfterFinalPass is the status a run's tests end with once its final
// pass has run: the main pass's when it failed, so the failure the run
// reports is the one that came first, and the final pass's otherwise. A final
// pass that could not run leaves its status at 0, and the gate fails the run
// for the skip it leaves unproven.
func runStatusAfterFinalPass(mainPass, finalPass int) int {
	if mainPass != 0 {
		return mainPass
	}
	return finalPass
}

// runStatusAfterGate is the status a run ends with once its skips are judged:
// the tests' own when they failed, so a failing run is never reported as a
// skip finding, and the gate's when they passed.
func runStatusAfterGate(tests, gate int) int {
	if tests != 0 {
		return tests
	}
	return gate
}

// readDotenv reads one dotenv file the way the harness does, with godotenv,
// and returns nothing for a file that is not there or does not parse, which
// the harness skips too.
func readDotenv(path string) map[string]string {
	values, err := godotenv.Read(path)
	if err != nil {
		return nil
	}
	return values
}
