// Copyright (c) 2026 José M. Requena Plens
// SPDX-License-Identifier: MIT

package dynamic

import (
	"slices"
	"strings"
	"unicode"
)

// ownWordTypoLen is the length from which an own word is also read with one
// letter wrong. A shorter one, such as "type", is one letter away from words
// that say something else.
const ownWordTypoLen = 6

// ownNameAlone starts an entry of [ownWords] that a query says only when it
// says nothing else.
const ownNameAlone = "="

// findingWords are the own words of the actions that take a security finding.
var findingWords = []string{"finding", "vulnerability", "leaked", "remediation"}

// validityWords are the names of the check of a leaked secret. Each counts only
// when the query says nothing else, because the secret or the token of another
// object has a validity too: "registration token validity" is about a runner,
// and "CI secret validity" about a CI/CD variable.
var validityWords = []string{
	ownNameAlone + "secret validity", ownNameAlone + "secret validity check",
	ownNameAlone + "token validity", ownNameAlone + "token validity check",
	ownNameAlone + "validity check",
}

// complianceWords are the own words of the compliance actions. The names of
// the standards GitLab ships a template for are among them.
var complianceWords = []string{
	"compliance", "framework", "requirement", "control",
	"standard", "soc", "soc2", "iso", "iso27001", "27001", "nist",
}

// violationWords are the own words of the actions on a compliance violation.
// They hold no word of the other compliance actions, because the notes, the
// issues and the statuses a violation has are asked of those as well.
var violationWords = []string{"violation", "broke", "broken"}

// streamWords are the own words of the actions on a streaming destination of
// the audit events. The words audit and event are not among them, because they
// ask for the events themselves.
var streamWords = []string{"stream", "streaming", "destination", "allowlist", "denylist", "s3", "send"}

// kindWords are the own words of the list of the audit event types. The
// singular "type" is not among them, because "audit log by event type" asks
// for the events of one type, and "catalog" stands only beside "audit event",
// because any other catalog is the CI/CD catalog.
var kindWords = []string{"types", "kind", "names", "definition", "audit event catalog"}

// ownWords names, by the start of their ID, the actions a query finds only
// when it says one of their own words: the object they act on, or what only
// they do. The aliases, the parameters and the descriptions of these actions
// spell everyday words too, such as "dismiss", "schedule" or "severity", and a
// query of those words alone is about something else. A query may write a
// singular word in the plural ([spellsOwnWord]), and a word given in the plural
// is read in the plural alone.
//
// An entry of several words, such as "external issue create", is said by a
// query that says all of them, in any order. It is for a name made of everyday
// words: "external" alone would put an action that creates an issue before the
// lists of issues, and "namespace" alone a namespace filter before the actions
// on a namespace.
//
// An entry that starts with [ownNameAlone] is said only by a query that says
// its words and nothing else. It is for a name whose words, all of them, are
// also said of older objects: "resolve discussion state" says both words of
// "state resolve", and asks for a discussion.
var ownWords = map[string][]string{
	"audit_event.kind_catalog_":                  kindWords,
	"audit_event.stream_create_":                 streamWords,
	"audit_event.stream_delete_":                 streamWords,
	"audit_event.stream_event_":                  streamWords,
	"audit_event.stream_list_":                   streamWords,
	"audit_event.stream_namespace_filter_":       slices.Concat(streamWords, []string{"namespace filter"}),
	"audit_event.stream_update_":                 streamWords,
	"compliance.compliance_status_":              complianceWords,
	"compliance.control_":                        complianceWords,
	"compliance.framework_":                      complianceWords,
	"compliance.project_framework_":              complianceWords,
	"compliance.requirement_":                    complianceWords,
	"compliance.violation_":                      violationWords,
	"security_finding.detected_severity_replace": slices.Concat(findingWords, []string{"detected severity replace"}),
	"security_finding.external_issue_create":     slices.Concat(findingWords, []string{"external issue create"}),
	"security_finding.get":                       findingWords,
	"security_finding.issue_create":              findingWords,
	"security_finding.merge_request_create":      findingWords,
	"security_finding.remediation_schedule":      findingWords,
	"security_finding.secret_validity_check":     slices.Concat(findingWords, validityWords),
	"security_finding.state_confirm":             slices.Concat(findingWords, []string{ownNameAlone + "state confirm"}),
	"security_finding.state_dismiss":             slices.Concat(findingWords, []string{ownNameAlone + "state dismiss"}),
	"security_finding.state_resolve":             slices.Concat(findingWords, []string{ownNameAlone + "state resolve"}),
	"security_finding.state_revert":              slices.Concat(findingWords, []string{ownNameAlone + "state revert"}),
}

// ownWordsOf returns the own words [ownWords] gives the action id, or nil for
// an action any query may find.
func ownWordsOf(id string) []string {
	for prefix, words := range ownWords {
		if strings.HasPrefix(id, prefix) {
			return words
		}
	}
	return nil
}

// askedForBy reports whether terms may find entry: it has no own words, or
// terms say one of them. The words are read as the query wrote them and not
// through their synonyms, which lead to other actions as well.
func (entry actionEntry) askedForBy(terms []searchTerm) bool {
	if len(entry.OwnWords) == 0 {
		return true
	}
	return slices.ContainsFunc(entry.OwnWords, func(own string) bool { return saysOwnWords(terms, own) })
}

// saysOwnWords reports whether terms say every word of own, an entry of
// [ownWords], and no other word when the entry starts with [ownNameAlone].
func saysOwnWords(terms []searchTerm, own string) bool {
	own, alone := strings.CutPrefix(own, ownNameAlone)
	words := strings.Fields(own)
	for _, word := range words {
		if !slices.ContainsFunc(terms, func(term searchTerm) bool { return spellsOwnWord(term.Raw, word) }) {
			return false
		}
	}
	return !alone || !slices.ContainsFunc(terms, func(term searchTerm) bool {
		return !slices.ContainsFunc(words, func(word string) bool { return spellsOwnWord(term.Raw, word) })
	})
}

// spellsOwnWord reports whether raw is word, its plural, its possessive or,
// when word is long enough, the word or its plural with one letter wrong. The
// search splits a query at its spaces alone, so the punctuation of a sentence
// is still around raw and is not read as part of it.
func spellsOwnWord(raw, word string) bool {
	raw = strings.TrimFunc(raw, func(r rune) bool { return !unicode.IsLetter(r) && !unicode.IsDigit(r) })
	raw = strings.TrimSuffix(strings.TrimSuffix(raw, "'s"), "\u2019s")
	return slices.ContainsFunc(append(singularCandidates(raw), raw), func(spelled string) bool {
		if spelled == word || len(word) < ownWordTypoLen {
			return spelled == word
		}
		_, near := boundedLevenshtein(spelled, word, 1)
		return near
	})
}
