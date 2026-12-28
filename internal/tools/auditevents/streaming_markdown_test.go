// Copyright (c) 2026 José M. Requena Plens
// SPDX-License-Identifier: MIT

// streaming_markdown_test.go holds the cards of the streaming destinations to
// their exact text, since a field left off one is invisible anywhere else.

package auditevents

import (
	"strings"
	"testing"

	"github.com/jmrplens/gitlab-mcp-server/v3/internal/toolutil"
)

// fullStreamDestination has every field a card can show, hostile where
// somebody else wrote it.
func fullStreamDestination() StreamDestination {
	return StreamDestination{
		ID: 5, GID: "gid://gitlab/" + streamGroupDestinationType + "/5", Name: "SIEM | one", Category: "http", Active: true,
		URL: streamTestShownURL, AccessKeyID: "AKIA", BucketName: "bucket", AWSRegion: "eu-west-1",
		GoogleProjectID: "project", ClientEmail: "a@b", LogID: "log",
		Headers:          []StreamHeader{{Name: "X-A|B", Active: true, ValueSet: true}, {Name: "X-C"}},
		EventTypeFilters: []string{"user_created", "user_removed"},
		NamespaceFilters: []StreamNamespaceFilter{{ID: 9, Namespace: StreamNamespace{FullPath: "acme/app"}}},
		Group:            &StreamNamespace{ID: 3, FullPath: "acme"},
	}
}

// assertMarkdown compares a card with what is wanted of it, line by line.
func assertMarkdown(t *testing.T, got, want string) {
	t.Helper()
	if got != want {
		t.Errorf("card =\n%s\nwant\n%s", got, want)
	}
}

// TestFormatStreamListMarkdown_TellsTheDestinationsApart renders one
// destination of each category, one of them with no filters and one with
// filters GitLab did not answer.
func TestFormatStreamListMarkdown_TellsTheDestinationsApart(t *testing.T) {
	aws := StreamDestination{ID: 6, Name: "S3", Category: "aws", BucketName: "bucket", NamespaceFiltersUnknown: true}
	gcp := StreamDestination{ID: 7, Name: "Log", Category: "gcp", GoogleProjectID: "project"}
	got := FormatStreamListMarkdown(StreamListOutput{Destinations: []StreamDestination{fullStreamDestination(), aws, gcp}, partial: "one is missing"})
	for _, want := range []string{
		"Audit Event Streaming Destinations (3)",
		"| 5 | SIEM &#124; one | http | " + toolutil.BoolEmoji(true) + " | " + toolutil.EscapeMdTableCell(streamTestShownURL) + " | 2 | 1 | 2 |",
		"| 6 | S3 | aws | " + toolutil.BoolEmoji(false) + " | bucket | no allowlist | not answered | 0 |",
		"| 7 | Log | gcp | " + toolutil.BoolEmoji(false) + " | project | no allowlist | 0 | 0 |",
		"one is missing", actionStreamUpdateGroup, actionStreamCreateGroup,
	} {
		t.Run(want, func(t *testing.T) {
			if !strings.Contains(got, want) {
				t.Errorf("the list lacks %q:\n%s", want, got)
			}
		})
	}
	if got = FormatStreamListMarkdown(StreamListOutput{}); got != toolutil.EmptyMessage("audit event streaming destinations") {
		t.Errorf("an empty list = %q", got)
	}
}

// TestFormatStreamDestinationMarkdown_ShowsEverySetting renders the full
// destination and one with nothing but its category.
func TestFormatStreamDestinationMarkdown_ShowsEverySetting(t *testing.T) {
	assertMarkdown(t, FormatStreamDestinationMarkdown(StreamDestinationOutput{Destination: fullStreamDestination()}), `## Audit Event Streaming Destination: SIEM | one

- **ID**: 5
- **Global ID**: `+"`gid://gitlab/AuditEvents::Group::ExternalStreamingDestination/5`"+`
- **Group**: `+"`acme`"+`
- **Category**: http
- **Active**: ✅
- **URL**: `+"`https://REDACTED@old.example/hook?token=REDACTED`"+`
- **Access Key ID**: `+"`AKIA`"+`
- **Bucket**: `+"`bucket`"+`
- **Region**: `+"`eu-west-1`"+`
- **Google Cloud Project**: `+"`project`"+`
- **Client Email**: `+"`a@b`"+`
- **Log ID**: `+"`log`"+`
- **Only These Event Types**: user_created, user_removed

### Custom Headers

| Name | Active | Value Set |
| --- | --- | --- |
| X-A&#124;B | ✅ | ✅ |
| X-C | ❌ | ❌ |

### Only These Namespaces

| Filter ID | Namespace |
| --- | --- |
| 9 | acme/app |

---
💡 **Next steps:**
- Use action 'audit_event.stream_list_group' to read every destination of this scope
`)
	bare := StreamDestination{ID: 6, GID: "gid://gitlab/" + streamInstanceDestinationType + "/6", Name: "S3", Category: "aws", NamespaceFiltersUnknown: true}
	assertMarkdown(t, FormatStreamDestinationMarkdown(StreamDestinationOutput{Destination: bare}), `## Audit Event Streaming Destination: S3

- **ID**: 6
- **Global ID**: `+"`gid://gitlab/AuditEvents::Instance::ExternalStreamingDestination/6`"+`
- **Category**: aws
- **Active**: ❌
- ⚠️ **GitLab did not answer the namespace filters**

---
💡 **Next steps:**
- Use action 'audit_event.stream_list_instance' to read every destination of this scope
`)
}

// TestFormatStreamEventFiltersMarkdown_TellsTheListsApart renders an
// allowlist of a group's destination and a denylist of the instance's.
func TestFormatStreamEventFiltersMarkdown_TellsTheListsApart(t *testing.T) {
	assertMarkdown(t, FormatStreamEventFiltersMarkdown(StreamEventFiltersOutput{
		DestinationID: 5, DestinationGID: "gid://gitlab/" + streamGroupDestinationType + "/5", List: "allow", EventTypeFilters: []string{"group_created", "project_created"},
	}), `## Allowed Event Types of Audit Event Streaming Destination 5

- **Global ID**: `+"`gid://gitlab/AuditEvents::Group::ExternalStreamingDestination/5`"+`
- **Only the events of these types are sent**: group_created, project_created

---
💡 **Next steps:**
- Use action 'audit_event.stream_list_group' to read the destination with its other filters
`)
	assertMarkdown(t, FormatStreamEventFiltersMarkdown(StreamEventFiltersOutput{
		DestinationID: 6, DestinationGID: "gid://gitlab/" + streamInstanceDestinationType + "/6", List: "deny", EventTypeFilters: []string{"group_created"},
	}), `## Denied Event Types of Audit Event Streaming Destination 6

- **Global ID**: `+"`gid://gitlab/AuditEvents::Instance::ExternalStreamingDestination/6`"+`
- **The events of these types are never sent**: group_created

---
💡 **Next steps:**
- Use action 'audit_event.stream_list_instance' to read the destination with its other filters
`)
}

// TestFormatStreamNamespaceFilterMarkdown_ShowsTheIDTheDeleteTakes renders a
// new namespace filter.
func TestFormatStreamNamespaceFilterMarkdown_ShowsTheIDTheDeleteTakes(t *testing.T) {
	assertMarkdown(t, FormatStreamNamespaceFilterMarkdown(StreamNamespaceFilterOutput{
		DestinationID: 5, DestinationGID: "gid://gitlab/" + streamGroupDestinationType + "/5",
		Filter: StreamNamespaceFilter{ID: 9, GID: "gid://gitlab/" + streamGroupNamespaceFilterType + "/9", Namespace: StreamNamespace{FullPath: "acme/app"}},
	}), `## Namespace Filter of Audit Event Streaming Destination 5

- **Filter ID**: 9
- **Filter Global ID**: `+"`gid://gitlab/AuditEvents::Group::NamespaceFilter/9`"+`
- **Namespace**: `+"`acme/app`"+`
- **Destination Global ID**: `+"`gid://gitlab/AuditEvents::Group::ExternalStreamingDestination/5`"+`

---
💡 **Next steps:**
- Use action 'audit_event.stream_list_group' to read the destination with every filter it has
`)
}

// TestFormatStreamCreateMarkdown_ShowsTheTokenOnce renders a create GitLab
// generated a token for and one it did not.
func TestFormatStreamCreateMarkdown_ShowsTheTokenOnce(t *testing.T) {
	destination := StreamDestination{ID: 6, GID: "gid://gitlab/" + streamInstanceDestinationType + "/6", Name: "SIEM", Category: "http", URL: "https://a.example"}
	with := FormatStreamCreateMarkdown(StreamCreateOutput{Destination: destination, SecretToken: streamTestToken})
	without := FormatStreamCreateMarkdown(StreamCreateOutput{Destination: destination})
	assertMarkdown(t, with, `## Audit Event Streaming Destination: SIEM

- **Secret Token**: `+"`generated-token-0123`"+`
- **ID**: 6
- **Global ID**: `+"`gid://gitlab/AuditEvents::Instance::ExternalStreamingDestination/6`"+`
- **Category**: http
- **Active**: ❌
- **URL**: `+"`https://a.example`"+`

---
💡 **Next steps:**
- Store the secret token securely. It cannot be retrieved later
- Use action 'audit_event.stream_update_instance' to change it, or turn it off with active=false
`)
	if strings.Contains(without, "Secret") || !strings.Contains(without, actionStreamUpdateInstance) {
		t.Errorf("a create with no generated token =\n%s\nwant no word of one", without)
	}
}
