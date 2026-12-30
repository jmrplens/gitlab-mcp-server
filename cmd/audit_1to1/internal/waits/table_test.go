// Copyright (c) 2026 José M. Requena Plens
// SPDX-License-Identifier: MIT

package waits

import (
	"regexp"
	"testing"
)

// siteSpelling is how a site is written: a package name, then a function or
// a method name and its receiver.
var siteSpelling = regexp.MustCompile(`^[a-z]+(\.[A-Za-z][A-Za-z0-9]*)+$`)

// TestEntries_Table_IsWrittenAsTheTableRequires verifies the committed table
// has no entry Problems refuses and spells every site and replaced key the
// way the walk and R-ACTION spell them, so an entry cannot answer nothing
// for a spelling mistake alone.
func TestEntries_Table_IsWrittenAsTheTableRequires(t *testing.T) {
	entries := Entries()
	if problems := Problems(entries); len(problems) != 0 {
		t.Errorf("Problems(Entries()) = %q, want none", problems)
	}
	for _, entry := range entries {
		t.Run(entry.Label(), func(t *testing.T) {
			for _, site := range append(append([]string{}, entry.Sites...), entry.Unseen...) {
				if !siteSpelling.MatchString(site) {
					t.Errorf("site %q is not spelled <package>.<function>", site)
				}
			}
			if entry.Reason == "" {
				t.Error("entry carries no reason")
			}
		})
	}
}

// TestCoveredRaw_Table_ReplacesWhatRActionAndTheServiceRuleDeclaredBefore
// pins what moved into the table: the 72 methods acceptedMissingMethods
// declared COVERED_RAW (22 with a reason of their own and the 50 generic
// integration methods) and the three services declaredServices did, less
// Features.SetFeatureFlag, which features.Set calls again since client-go
// v3.34.0, and the four the v3.40.3 pin answers: the two import status
// reads, PipelineSchedules.GetPipelineSchedule and
// GroupIssueBoards.UpdateIssueBoard, and with Services.SetPackagistService,
// which client-go models since v3.56.0; and with Services.ListServices, which
// project.integration_list replaced by the /integrations spelling GitLab
// documents; and with Projects.AddProjectHook and Projects.EditProjectHook,
// which project.hook_add and project.hook_edit call again and read from the
// captured answer; and plus GroupImportExport.ImportFile, which takes the
// archive as a path it opens again itself (issue 2001). A change here is a
// method or a service that stopped or started being replaced, which the entry
// that changed says why.
func TestCoveredRaw_Table_ReplacesWhatRActionAndTheServiceRuleDeclaredBefore(t *testing.T) {
	entries := Entries()
	if got := len(CoveredRawMethods(entries)); got != 68 {
		t.Errorf("the table replaces %d methods, want 68", got)
	}
	services := CoveredRawServices(entries)
	for _, service := range []string{"ApplicationStatistics", "Epics", "GroupEpicBoards"} {
		t.Run(service, func(t *testing.T) {
			if _, ok := services[service]; !ok {
				t.Errorf("the table does not replace the %s service", service)
			}
		})
	}
	if len(services) != 3 {
		t.Errorf("the table replaces %d services, want 3", len(services))
	}
}

// repeatsSource is a stand-in client-go struct with one list field for each
// way go-querystring writes a list, and one for each way a field is not one.
const repeatsSource = `package gitlab

type Joined []string

func (j Joined) EncodeValues(key string, v *map[string][]string) error { return nil }

type Options struct {
	Bare      *[]string ~url:"bare,omitempty"~
	Slice     []int64   ~url:"slice"~
	Untagged  []string
	Suffixed  *[]string ~url:"suffixed[],omitempty"~
	Comma     []string  ~url:"comma,omitempty,comma"~
	Space     []string  ~url:"space,space"~
	Semicolon []string  ~url:"semicolon,semicolon"~
	Brackets  []string  ~url:"brackets,brackets"~
	Numbered  []string  ~url:"numbered,numbered"~
	Delimited *[]int64  ~url:"delimited,omitempty" del:","~
	Encoded   *Joined   ~url:"encoded,omitempty"~
	Skipped   []string  ~url:"-"~
	Scalar    *string   ~url:"scalar,omitempty"~
}
`

// TestRepeatsKey_StandInFields_HoldWhileTheQueryRepeatsTheBareKey verifies the
// predicate behind every list a handler writes into the query itself: a list
// holds while go-querystring writes it as the bare key once per item, of which
// GitLab reads the last, and stops holding with a [] suffix, any option or del
// tag that joins or numbers the items, an encoder of the type's own, or a
// field the query leaves out. A field that is not a list is an error.
func TestRepeatsKey_StandInFields_HoldWhileTheQueryRepeatsTheBareKey(t *testing.T) {
	runPredicateCases(t, SDK{Types: checkSource(t, "gitlab", repeatsSource, nil)}, []predicateCase{
		{name: "pointer to a list", predicate: RepeatsKey{"Options", "Bare"}, want: true},
		{name: "list", predicate: RepeatsKey{"Options", "Slice"}, want: true},
		{name: "list with no tag", predicate: RepeatsKey{"Options", "Untagged"}, want: true},
		{name: "name with the suffix", predicate: RepeatsKey{"Options", "Suffixed"}},
		{name: "comma", predicate: RepeatsKey{"Options", "Comma"}},
		{name: "space", predicate: RepeatsKey{"Options", "Space"}},
		{name: "semicolon", predicate: RepeatsKey{"Options", "Semicolon"}},
		{name: "brackets", predicate: RepeatsKey{"Options", "Brackets"}},
		{name: "numbered", predicate: RepeatsKey{"Options", "Numbered"}},
		{name: "delimiter tag", predicate: RepeatsKey{"Options", "Delimited"}},
		{name: "encoder of its own", predicate: RepeatsKey{"Options", "Encoded"}},
		{name: "left out", predicate: RepeatsKey{"Options", "Skipped"}},
		{name: "not a list", predicate: RepeatsKey{"Options", "Scalar"}, wantErr: "Options.Scalar is not a list"},
		{name: "unknown field", predicate: RepeatsKey{"Options", "Gone"}, wantErr: "has no field Gone"},
	})
	predicate := RepeatsKey{"Options", "Bare"}
	if got, want := predicate.String(), "RepeatsKey{Options.Bare}"; got != want {
		t.Errorf("String() = %q, want %q", got, want)
	}
	if got := predicate.Subject(); got != "Options" {
		t.Errorf("Subject() = %q, want Options", got)
	}
}
