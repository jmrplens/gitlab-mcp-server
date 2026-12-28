// Copyright (c) 2026 José M. Requena Plens
// SPDX-License-Identifier: MIT

// markdown_test.go covers the card of one finding: that every field it holds
// has its place, that one it does not hold leaves no trace, and which changes
// it offers next.
package securityfindings

import (
	"strings"
	"testing"

	"github.com/jmrplens/gitlab-mcp-server/v3/internal/toolutil"
)

// wholeFinding is a finding with every field a card writes.
func wholeFinding() FindingItem {
	yes, no := true, false
	return FindingItem{
		UUID: "u-1", Title: "Leaked | token", Severity: "HIGH", OriginalSeverity: "LOW", ReportType: "DAST",
		Scanner:     &ScannerItem{Name: "ZAP", Vendor: "GitLab"},
		Description: "# not a heading\nsecond line", Solution: "Rotate it",
		Identifiers: []IdentifierItem{{Name: "CWE-79", ExternalType: "cwe", ExternalID: "79", URL: "https://cwe.example.com/79"}, {Name: "Internal"}},
		Location:    &LocationItem{File: "a.js", StartLine: 3, Description: "In the header", StacktraceSnippet: "#0 main"},
		State:       "DISMISSED", StateComment: "Known", DismissedAt: "2026-02-02T00:00:00Z",
		DismissedBy: &toolutil.UserCoreRefOutput{Username: "ana", WebURL: "https://gitlab.example.com/ana"}, DismissalReason: "ACCEPTABLE_RISK",
		FalsePositive: &no,
		Evidence: &EvidenceItem{
			Summary: "Echoed", Source: "assert", SourceID: "resp", SourceURL: "https://zap.example.com",
			Request:  &HTTPRequestItem{Method: "POST", URL: "https://app.example.com/x", Headers: []HTTPHeaderItem{{Name: "Accept", Value: "*/*"}}, Body: "q=1"},
			Response: &HTTPResponseItem{StatusCode: 200, ReasonPhrase: "OK"},
			SupportingMessages: []SupportingMessageItem{
				{Name: "Unmodified", Request: &HTTPRequestItem{Method: "GET", URL: "https://app.example.com/x"}},
				{Name: "Recorded", Response: &HTTPResponseItem{StatusCode: 500}},
			},
		},
		Remediations: []RemediationItem{{Summary: "Escape it", Diff: "+safe"}, {Diff: "+other"}},
		Links:        []toolutil.VulnerabilityLinkOutput{{Name: "Advisory", URL: "https://a.example.com"}},
		Assets:       []AssetItem{{Name: "Recording", Type: "http_session", URL: "https://gitlab.example.com/asset"}},
		TokenStatus:  &toolutil.VulnerabilityTokenStatusOutput{Status: "ACTIVE"},
		VulnID:       "gid://gitlab/Vulnerability/9", VulnState: "DISMISSED",
		Unverified:        &yes,
		SeverityOverrides: []toolutil.VulnerabilitySeverityOverrideOutput{{OriginalSeverity: "LOW", NewSeverity: "HIGH", CreatedAt: "2026-02-02T00:00:00Z"}},
		IssueLinks:        []toolutil.VulnerabilityIssueLinkOutput{{LinkType: "CREATED"}},
	}
}

// TestFormatGetMarkdown_WholeFinding_HasEveryFieldInItsPlace compares the whole
// card, so a value that lands in another row or outside its fence is seen.
func TestFormatGetMarkdown_WholeFinding_HasEveryFieldInItsPlace(t *testing.T) {
	want := "## Security Finding: Leaked | token\n\n" +
		"- **UUID**: `u-1`\n" +
		"- **Severity**: 🟠 HIGH\n" +
		"- **Original Severity**: 🔵 LOW\n" +
		"- **State**: DISMISSED\n" +
		"- **Report Type**: DAST\n" +
		"- **Scanner**: ZAP (GitLab)\n" +
		"- **Location**: `a.js:3`\n" +
		"- **Dismissed**: 2 Feb 2026 00:00 UTC\n" +
		"- **Dismissed By**: [@ana](https://gitlab.example.com/ana)\n" +
		"- **Dismissal Reason**: ACCEPTABLE_RISK\n" +
		"- **False Positive**: ❌\n" +
		"- **Unverified**: ✅\n" +
		"- **Token Status**:\n  - **Status**: ACTIVE\n" +
		"- **Vulnerability**: `gid://gitlab/Vulnerability/9`\n" +
		"- **Vulnerability State**: DISMISSED\n" +
		"- **State Comment**: Known\n" +
		"- **Description**:\n  > # not a heading\n  > second line\n" +
		"- **Solution**: Rotate it\n" +
		"- **Location Description**: In the header\n\n" +
		"### Identifiers\n\n| Name | Type | External ID |\n| --- | --- | --- |\n" +
		"| [CWE-79](https://cwe.example.com/79) | cwe | 79 |\n| Internal |  |  |\n\n" +
		"### Severity Overrides\n\n| From | To | By | When |\n| --- | --- | --- | --- |\n| LOW | HIGH |  | 2 Feb 2026 00:00 UTC |\n\n" +
		"### Linked Issues\n\n| Issue | State | Link Type |\n| --- | --- | --- |\n|  |  | CREATED |\n\n" +
		"### Evidence\n\n- **Summary**: Echoed\n- **Source**: [assert resp](https://zap.example.com)\n\n" +
		"#### Request\n\n```http\nPOST https://app.example.com/x\nAccept: */*\n\nq=1\n```\n\n" +
		"#### Response\n\n```http\n200 OK\n```\n\n" +
		"#### Unmodified: Request\n\n```http\nGET https://app.example.com/x\n```\n\n" +
		"#### Recorded: Response\n\n```http\n500\n```\n\n" +
		"### Remediation 1\n\n- **Summary**: Escape it\n\n```diff\n+safe\n```\n\n" +
		"### Remediation 2\n\n```diff\n+other\n```\n\n" +
		"### Links\n\n| Name | URL |\n| --- | --- |\n| [Advisory](https://a.example.com) | https\\://a.example.com |\n\n" +
		"### Assets\n\n| Asset | Type |\n| --- | --- |\n| [Recording](https://gitlab.example.com/asset) | http_session |\n\n" +
		"### Stack Trace\n\n```\n#0 main\n```\n" +
		"\n---\n💡 **Next steps:**\n" +
		"- Use action 'security_finding.state_confirm' to confirm it as a real vulnerability\n" +
		"- Use action 'security_finding.state_resolve' to mark it resolved\n" +
		"- Use action 'security_finding.state_revert' to take it back to detected\n" +
		"- Use action 'vulnerability.get' to read the vulnerability it became, with the comments of its state changes\n"
	if got := FormatGetMarkdown(GetOutput{Finding: wholeFinding()}); got != want {
		t.Errorf("FormatGetMarkdown() =\n%s\nwant\n%s", got, want)
	}
}

// TestFormatStateChangeMarkdown_BareFinding_WritesOnlyWhatItHolds verifies the
// card of a finding GitLab said little of, whose severity nobody changed.
func TestFormatStateChangeMarkdown_BareFinding_WritesOnlyWhatItHolds(t *testing.T) {
	want := "## Security Finding Updated: T\n\n" +
		"- **UUID**: `u-1`\n- **Severity**: 🔵 LOW\n- **State**: DETECTED\n- **Scanner**: Semgrep\n" +
		"\n---\n💡 **Next steps:**\n" +
		"- Use action 'security_finding.state_dismiss' to dismiss it as an acceptable risk or a false positive\n" +
		"- Use action 'security_finding.state_confirm' to confirm it as a real vulnerability\n" +
		"- Use action 'security_finding.state_resolve' to mark it resolved\n"
	got := FormatStateChangeMarkdown(StateChangeOutput{Finding: FindingItem{
		UUID: "u-1", Title: "T", Severity: "LOW", OriginalSeverity: "LOW", State: "DETECTED", Scanner: &ScannerItem{Name: "Semgrep"},
	}})
	if got != want {
		t.Errorf("FormatStateChangeMarkdown() =\n%s\nwant\n%s", got, want)
	}
}

// inPart is the hint of an object GitLab answered in part, which every write
// tells the same way.
const inPart = "GitLab answered this "

// TestLinkCards_WhatWasOpened_IsLinkedAndReadNext compares the whole card of
// each action that opens something from a finding, and of the token refresh
// and the due dates.
func TestLinkCards_WhatWasOpened_IsLinkedAndReadNext(t *testing.T) {
	opened := toolutil.VulnerabilityReferenceOutput{IID: 7, Title: "A | B", State: "opened", WebURL: "https://gitlab.example.com/g/p/-/issues/7"}
	link := toolutil.VulnerabilityExternalIssueLinkOutput{ID: "gid://gitlab/Vulnerabilities::ExternalIssueLink/5", LinkType: "CREATED"}
	known := link
	known.Issue = &toolutil.VulnerabilityExternalIssueOutput{Title: "XSS", Reference: "SEC-3", Status: "To Do", WebURL: "https://jira.example.com/browse/SEC-3", CreatedAt: "2026-02-02T00:00:00Z"}
	const next = "\n---\n💡 **Next steps:**\n"
	for _, tc := range []struct{ name, got, want string }{
		{
			"an issue", FormatCreateIssueMarkdown(CreateIssueOutput{UUID: "u-1", Issue: opened}),
			"## Issue Opened From a Security Finding\n\n- **Finding**: `u-1`\n- **Issue**: [#7 A &#124; B](https://gitlab.example.com/g/p/-/issues/7)\n- **State**: opened\n" + next +
				"- Use action 'issue.get' to read the issue, which GitLab makes confidential\n",
		},
		{
			"a merge request", FormatCreateMergeRequestMarkdown(CreateMergeRequestOutput{UUID: "u-1", MergeRequest: opened}),
			"## Merge Request Opened From a Security Finding\n\n- **Finding**: `u-1`\n- **Merge Request**: [!7 A &#124; B](https://gitlab.example.com/g/p/-/issues/7)\n- **State**: opened\n" + next +
				"- Use action 'merge_request.get' to read the merge request before anyone merges the proposed patch\n",
		},
		{
			"a Jira issue", FormatCreateExternalIssueMarkdown(CreateExternalIssueOutput{UUID: "u-1", ExternalIssueLink: known}),
			"## Jira Issue Opened From a Security Finding\n\n- **Finding**: `u-1`\n- **Issue**: [SEC-3 XSS](https://jira.example.com/browse/SEC-3)\n- **Status**: To Do\n- **Created**: 2 Feb 2026 00:00 UTC\n- **Link**: `gid://gitlab/Vulnerabilities::ExternalIssueLink/5`\n" + next +
				"- Use action 'security_finding.get' to read the finding, whose state GitLab sets to detected when it opens an issue\n",
		},
		{
			"a Jira issue Jira says nothing of", FormatCreateExternalIssueMarkdown(CreateExternalIssueOutput{UUID: "u-1", ExternalIssueLink: link}),
			"## Jira Issue Opened From a Security Finding\n\n- **Finding**: `u-1`\n- **Link**: `gid://gitlab/Vulnerabilities::ExternalIssueLink/5`\n" + next +
				"- Use action 'security_finding.get' to read the finding, whose state GitLab sets to detected when it opens an issue\n",
		},
		{
			"a token status", FormatRefreshTokenStatusMarkdown(RefreshTokenStatusOutput{UUID: "u-1", TokenStatus: toolutil.VulnerabilityTokenStatusOutput{Status: "ACTIVE", LastVerifiedAt: "2026-02-02T00:00:00Z"}}),
			"## Token Status of a Security Finding\n\n- **Finding**: `u-1`\n- **Token Status**:\n  - **Status**: ACTIVE\n  - **Last Verified**: 2 Feb 2026 00:00 UTC\n" + next +
				"- Use action 'security_finding.get' to read the finding, which says where the token is\n",
		},
		{
			"due dates all set", FormatSetDueDatesMarkdown(SetDueDatesOutput{Assigned: 2}),
			"## Due Dates of Security Findings\n\n- **Set**: 2\n- **Removed**: 0\n- **Skipped**: 0\n" + next +
				"- Use action 'vulnerability.get' to read the due date of a finding's vulnerability, naming due_date in include\n",
		},
		{
			"due dates set in part", FormatSetDueDatesMarkdown(SetDueDatesOutput{Removed: 1, Skipped: 1, Errors: []DueDateError{{FindingUUID: "u-2", Code: "not_found", Message: "Finding | not found."}}}),
			"## Due Dates of Security Findings\n\n- ⚠️ **GitLab did not change every finding**\n- **Set**: 0\n- **Removed**: 1\n- **Skipped**: 1\n\n### Not Changed\n\n| Finding | Code | Message |\n| --- | --- | --- |\n| `u-2` | not_found | Finding &#124; not found. |\n" + next +
				"- Use action 'vulnerability.get' to read the due date of a finding's vulnerability, naming due_date in include\n",
		},
	} {
		t.Run(tc.name, func(t *testing.T) {
			if tc.got != tc.want {
				t.Errorf("card =\n%s\nwant\n%s", tc.got, tc.want)
			}
		})
	}
}

// TestLinkCards_AnswerInPart_SayWhatGitLabSaid verifies that what GitLab could
// not resolve is told on every card, and names the object it belongs to.
func TestLinkCards_AnswerInPart_SayWhatGitLabSaid(t *testing.T) {
	for _, tc := range []struct{ object, card string }{
		{"finding", FormatStateChangeMarkdown(StateChangeOutput{partial: "boom"})},
		{"issue", FormatCreateIssueMarkdown(CreateIssueOutput{partial: "boom"})},
		{"merge request", FormatCreateMergeRequestMarkdown(CreateMergeRequestOutput{partial: "boom"})},
		{"link", FormatCreateExternalIssueMarkdown(CreateExternalIssueOutput{partial: "boom"})},
		{"token status", FormatRefreshTokenStatusMarkdown(RefreshTokenStatusOutput{partial: "boom"})},
		{"answer", FormatSetDueDatesMarkdown(SetDueDatesOutput{partial: "boom"})},
	} {
		t.Run(tc.object, func(t *testing.T) {
			if !strings.Contains(tc.card, "- "+inPart+tc.object+" in part (boom)") {
				t.Errorf("the card does not say what GitLab said:\n%s", tc.card)
			}
		})
	}
}

// TestNextFindingHints_EveryState_OffersTheOthers verifies that a card offers
// the changes that lead to another state, all four for a state this server has
// not heard of, and never the one the finding is in.
func TestNextFindingHints_EveryState_OffersTheOthers(t *testing.T) {
	leads := map[string]string{
		"DISMISSED": actionFindingStateDismiss, "CONFIRMED": actionFindingStateConfirm,
		"RESOLVED": actionFindingStateResolve, "DETECTED": actionFindingStateRevert,
	}
	for _, state := range []string{"DISMISSED", "CONFIRMED", "RESOLVED", "DETECTED", "NEW_STATE"} {
		t.Run(state, func(t *testing.T) {
			hints := strings.Join(nextFindingHints(FindingItem{State: state}), "\n")
			for to, action := range leads {
				if got := strings.Contains(hints, "'"+action+"'"); got != (to != state) {
					t.Errorf("offering %s from %s = %t:\n%s", action, state, got, hints)
				}
			}
			if strings.Contains(hints, actionVulnGet) {
				t.Errorf("the card of a finding with no vulnerability offers to read it:\n%s", hints)
			}
		})
	}
}
