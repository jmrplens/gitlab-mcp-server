// Copyright (c) 2026 José M. Requena Plens
// SPDX-License-Identifier: MIT

package toolutil

import (
	"errors"
	"reflect"
	"strings"
	"testing"
	"time"

	gl "gitlab.com/gitlab-org/api/client-go/v3"

	gitlabclient "github.com/jmrplens/gitlab-mcp-server/v3/internal/gitlab"
)

// TestCapturedReaders_ReadWhatTheSDKDoesNotModel verifies each single-object
// reader decodes the fields its entity sends, on the key GitLab spells, and
// reports a capture nothing ran under.
func TestCapturedReaders_ReadWhatTheSDKDoesNotModel(t *testing.T) {
	_, untouched := gitlabclient.WithResponseCapture(t.Context())
	cases := []struct {
		name string
		read func(*gitlabclient.ResponseCapture) (any, error)
		body string
		want func(any) bool
	}{
		{
			name: "runner",
			read: func(c *gitlabclient.ResponseCapture) (any, error) { return CapturedRunner(c) },
			body: `{"id":1,"created_at":"2025-05-03T00:00:00.000Z","created_by":{"id":2,"username":"owner","locked":true},"job_execution_status":"idle"}`,
			want: func(v any) bool {
				r, _ := v.(RunnerExtra)
				return r.CreatedAt != nil && r.CreatedBy != nil && r.CreatedBy.Username == "owner" && r.CreatedBy.Locked && r.JobExecutionStatus == "idle"
			},
		},
		{
			name: "lint",
			read: func(c *gitlabclient.ResponseCapture) (any, error) { return CapturedLint(c) },
			body: `{"valid":true,"jobs":[{"name":"job","stage":"test","before_script":[],"script":["echo"],"after_script":[],"tag_list":[],"only":{"refs":["branches"]},"except":null,"environment":null,"when":"on_success","allow_failure":false,"needs":null}]}`,
			want: func(v any) bool {
				l, _ := v.(LintExtra)
				return len(l.Jobs) == 1 && l.Jobs[0].TagList != nil && l.Jobs[0].Only != nil && l.Jobs[0].Except == nil && l.Jobs[0].When == "on_success"
			},
		},
		{
			name: "label",
			read: func(c *gitlabclient.ResponseCapture) (any, error) { return CapturedLabel(c) },
			body: `{"id":1,"description_html":"<p>Bug</p>"}`,
			want: func(v any) bool { l, _ := v.(LabelExtra); return l.DescriptionHTML == "<p>Bug</p>" },
		},
		{
			name: "pipeline",
			read: func(c *gitlabclient.ResponseCapture) (any, error) { return CapturedPipeline(c) },
			body: `{"id":1,"archived":true,"duration":60}`,
			want: func(v any) bool { p, _ := v.(PipelineExtra); return p.Duration != nil && *p.Duration == 60 },
		},
	}
	for _, testCase := range cases {
		t.Run(testCase.name, func(t *testing.T) {
			got, err := testCase.read(gitlabclient.CapturedBody([]byte(testCase.body)))
			if err != nil || !testCase.want(got) {
				t.Errorf("read = %+v, %v; want the captured fields", got, err)
			}
			_, err = testCase.read(untouched)
			if !errors.Is(err, gitlabclient.ErrNoResponseCaptured) {
				t.Errorf("read on a capture nothing ran under = %v, want ErrNoResponseCaptured", err)
			}
		})
	}
}

// TestLintJobs_JoinsEachJobByPosition verifies a lint job is published with
// the name, stage and scripts client-go decoded and the rest the capture
// read, that no jobs stay no jobs, and that a count the two decodes do not
// share is reported rather than joined.
func TestLintJobs_JoinsEachJobByPosition(t *testing.T) {
	jobs := []gl.ProjectLintJob{
		{Name: "build", Stage: "test", Script: []string{"make"}},
		{Name: "deploy", Stage: "deploy", Script: []string{"ship"}},
	}
	extra := LintExtra{Jobs: []LintJobExtra{
		{TagList: []string{"docker"}, When: "manual", AllowFailure: true},
		{TagList: []string{"linux"}, When: "on_success"},
	}}
	got, err := LintJobs(jobs, extra)
	if err != nil || len(got) != 2 ||
		got[0].Name != "build" || got[0].Script[0] != "make" || got[0].TagList[0] != "docker" || got[0].When != "manual" || !got[0].AllowFailure ||
		got[1].Name != "deploy" || got[1].Script[0] != "ship" || got[1].TagList[0] != "linux" || got[1].When != "on_success" || got[1].AllowFailure {
		t.Errorf("LintJobs() = %+v, %v; want each job joined to the captured rest at its own position", got, err)
	}
	if none, noneErr := LintJobs(nil, LintExtra{}); noneErr != nil || none != nil {
		t.Errorf("LintJobs(no jobs) = %+v, %v; want nil, nil", none, noneErr)
	}
	if short, shortErr := LintJobs(jobs, LintExtra{}); shortErr == nil || !strings.Contains(shortErr.Error(), "0 lint jobs and the SDK decoded 2") {
		t.Errorf("LintJobs(count mismatch) = %+v, %v; want the counts named", short, shortErr)
	}
}

// TestNamespaceBasicFrom_CopiesTheGroupAndKeepsNoneAsNil verifies the group
// of a to-do raised in a group is copied key for key, and that a to-do raised
// in a project, which carries no group, stays without one.
func TestNamespaceBasicFrom_CopiesTheGroupAndKeepsNoneAsNil(t *testing.T) {
	got := NamespaceBasicFrom(&gl.ProjectNamespace{
		ID: 9, Name: "Group", Path: "group", Kind: "group", FullPath: "my/group", ParentID: 8,
		AvatarURL: "https://gitlab.example.com/a.png", WebURL: "https://gitlab.example.com/groups/my/group",
	})
	want := &NamespaceBasicOutput{
		ID: 9, Name: "Group", Path: "group", Kind: "group", FullPath: "my/group", ParentID: 8,
		AvatarURL: "https://gitlab.example.com/a.png", WebURL: "https://gitlab.example.com/groups/my/group",
	}
	if !reflect.DeepEqual(got, want) {
		t.Errorf("NamespaceBasicFrom() = %+v, want %+v", got, want)
	}
	if none := NamespaceBasicFrom(nil); none != nil {
		t.Errorf("NamespaceBasicFrom(nil) = %+v, want nil", none)
	}
}

// TestCapturedMeasureReaders_KeepNullApartFromZero verifies the readers of a
// pipeline's and a job's measures keep the null GitLab sends for something it
// did not measure apart from a measured 0, which client-go's numbers cannot,
// and report a capture nothing ran under.
func TestCapturedMeasureReaders_KeepNullApartFromZero(t *testing.T) {
	const body = `{"id":1,"duration":null,"queued_duration":0,"coverage":12.5}`
	pipeline, err := CapturedPipeline(gitlabclient.CapturedBody([]byte(body)))
	if err != nil || pipeline.Duration != nil || pipeline.QueuedDuration == nil || *pipeline.QueuedDuration != 0 {
		t.Errorf("CapturedPipeline() = %+v, %v; want no duration and a queued duration of 0", pipeline.PipelineMeasures, err)
	}
	job, err := CapturedJob(gitlabclient.CapturedBody([]byte(body)))
	if err != nil || job.Duration != nil || job.QueuedDuration == nil || *job.QueuedDuration != 0 {
		t.Errorf("CapturedJob() = %+v, %v; want no duration and a queued duration of 0", job, err)
	}
	if job.Coverage == nil || *job.Coverage != 12.5 {
		t.Errorf("CapturedJob() coverage = %v, want 12.5", job.Coverage)
	}
	_, untouched := gitlabclient.WithResponseCapture(t.Context())
	if _, err = CapturedJob(untouched); !errors.Is(err, gitlabclient.ErrNoResponseCaptured) {
		t.Errorf("CapturedJob() on a capture nothing ran under = %v, want ErrNoResponseCaptured", err)
	}
}

// TestCapturedTokenReaders_ReadEachTokenEntity verifies the two token readers:
// the impersonation token's own two fields and the resource token's three,
// each read off the key GitLab spells.
func TestCapturedTokenReaders_ReadEachTokenEntity(t *testing.T) {
	body := `{"id":1,"role":"Maintainer",` +
		`"impersonation":true,"user_id":9,"resource_type":"project","resource_id":77}`

	impersonation, err := CapturedImpersonationToken(gitlabclient.CapturedBody([]byte(body)))
	if err != nil || !impersonation.Impersonation || impersonation.UserID != 9 {
		t.Errorf("CapturedImpersonationToken() = %+v, %v; want its own two", impersonation, err)
	}

	resource, err := CapturedResourceToken(gitlabclient.CapturedBody([]byte(body)))
	if err != nil || resource.ResourceType != "project" || resource.ResourceID != 77 || resource.Role != "Maintainer" {
		t.Errorf("CapturedResourceToken() = %+v, %v; want its role and resource", resource, err)
	}
}

// TestCapturedTokenReaders_ACaptureNothingRanUnder verifies each of the two
// token readers reports the empty capture rather than answering with a zero
// token.
func TestCapturedTokenReaders_ACaptureNothingRanUnder(t *testing.T) {
	_, untouched := gitlabclient.WithResponseCapture(t.Context())
	reads := []struct {
		name string
		call func() error
	}{
		{name: "impersonation token", call: func() error { _, readErr := CapturedImpersonationToken(untouched); return readErr }},
		{name: "resource access token", call: func() error { _, readErr := CapturedResourceToken(untouched); return readErr }},
	}
	for _, read := range reads {
		t.Run(read.name, func(t *testing.T) {
			if err := read.call(); !errors.Is(err, gitlabclient.ErrNoResponseCaptured) {
				t.Errorf("read = %v, want ErrNoResponseCaptured", err)
			}
		})
	}
}

// TestCapturedTokenListReaders_HoldTheCountToTheSDKs verifies the three token
// list readers pair by position and refuse a count other than the SDK's with
// both numbers.
func TestCapturedTokenListReaders_HoldTheCountToTheSDKs(t *testing.T) {
	cases := []struct {
		name string
		read func(*gitlabclient.ResponseCapture, int) (int, error)
		want string
	}{
		{
			name: "group tokens",
			read: func(c *gitlabclient.ResponseCapture, n int) (int, error) {
				got, err := CapturedGroupTokens(c, n)
				return len(got), err
			},
			want: "holds 2 tokens and the SDK decoded 1",
		},
		{
			name: "impersonation tokens",
			read: func(c *gitlabclient.ResponseCapture, n int) (int, error) {
				got, err := CapturedImpersonationTokens(c, n)
				return len(got), err
			},
			want: "holds 2 impersonation tokens and the SDK decoded 1",
		},
		{
			name: "resource access tokens",
			read: func(c *gitlabclient.ResponseCapture, n int) (int, error) {
				got, err := CapturedResourceTokens(c, n)
				return len(got), err
			},
			want: "holds 2 resource access tokens and the SDK decoded 1",
		},
		{
			name: "jobs",
			read: func(c *gitlabclient.ResponseCapture, n int) (int, error) {
				got, err := CapturedJobs(c, n)
				return len(got), err
			},
			want: "holds 2 jobs and the SDK decoded 1",
		},
	}
	body := []byte(`[{"id":1},{"id":2}]`)
	for _, testCase := range cases {
		t.Run(testCase.name, func(t *testing.T) {
			count, err := testCase.read(gitlabclient.CapturedBody(body), 2)
			if err != nil || count != 2 {
				t.Errorf("read of two = %d, %v; want two extras", count, err)
			}
			_, err = testCase.read(gitlabclient.CapturedBody(body), 1)
			if err == nil || !strings.Contains(err.Error(), testCase.want) {
				t.Errorf("read with another count = %v, want %q", err, testCase.want)
			}
		})
	}
}

// capturedReaderCase is one reader in the table below: the body GitLab answers
// with, and what the reader has to have taken out of it.
type capturedReaderCase struct {
	name string
	read func(*gitlabclient.ResponseCapture) (any, error)
	body string
	want func(any) bool
}

// readTheSentPackage reports whether the package reader decoded the keys
// client-go does not model on each of the two pipelines a package carries: the
// one that last built it and the one that built its other version, each with
// its own values so a key read at the other's position is visible. It sits out
// here because a predicate reaching three objects deep is the one shape the
// table cannot hold as a literal and stay readable.
func readTheSentPackage(v any) bool {
	e, _ := v.(PackageExtra)
	if len(e.Versions) != 1 {
		return false
	}
	return readThePipeline(e.Pipeline, 2, 41, "web", "bob@example.com", false) &&
		readThePipeline(e.Versions[0].Pipeline, 4, 42, "push", "alice@example.com", true)
}

// readThePipeline reports whether one pipeline's captured keys, its user's
// included, are the ones given.
func readThePipeline(pipeline *PackagePipelineExtra, iid, projectID int64, source, email string, locked bool) bool {
	return pipeline != nil && pipeline.IID == iid && pipeline.ProjectID == projectID && pipeline.Source == source &&
		pipeline.User.PublicEmail == email && pipeline.User.Locked == locked
}

// tailReaderCases is the table itself, out here rather than inside the test, so
// that the test is the loop it runs and nothing else.
//
// Measured rather than assumed, because the obvious question is whether moving
// the table anywhere helps at all. Inline, the test scored 26 on gocognit, 37
// on gocyclo and 13 on maintidx, and needed three suppressions to build. Out
// here gocognit is genuinely gone, since the nesting it counts was the test's;
// the other two follow the closures and land on this function at 33 and 14. So
// the trade is two suppressions on a function that is nothing but data, against
// three on the function that does the work, and the test now reads as the loop
// it is.
//
// The score is the number of readers. A reader hiding a branch would be a
// finding rather than a rounding error, and none of them has one.
//
//nolint:gocyclo,maintidx // one predicate per entity in a table, so the score is the entity count.
func tailReaderCases() []capturedReaderCase {
	// first reads one element out of a list reader, so a shape with no
	// single-object reader is still held to its fields here.
	first := func(read func(*gitlabclient.ResponseCapture, int) (any, error)) func(*gitlabclient.ResponseCapture) (any, error) {
		return func(c *gitlabclient.ResponseCapture) (any, error) { return read(c, 1) }
	}
	return []capturedReaderCase{
		{
			name: "pipeline trigger",
			read: func(c *gitlabclient.ResponseCapture) (any, error) { return CapturedPipelineTrigger(c) },
			body: `{"id":1,"expires_at":"2026-05-05T00:00:00.000Z"}`,
			want: func(v any) bool {
				e, _ := v.(PipelineTriggerExtra)
				return e.ExpiresAt != nil && e.ExpiresAt.Year() == 2026
			},
		},
		{
			name: "protected branch",
			read: func(c *gitlabclient.ResponseCapture) (any, error) { return CapturedProtectedBranch(c) },
			body: `{"id":1,"inherited":true,"merge_access_levels":[{"id":2},{"id":3,"member_role_id":8,"member_role_name":"Lead"}]}`,
			want: func(v any) bool {
				e, _ := v.(ProtectedBranchExtra)
				return e.Inherited && len(e.MergeAccessLevels) == 2 && e.MergeAccessLevels[1].MemberRoleName == "Lead"
			},
		},
		{
			name: "group protected branch",
			read: func(c *gitlabclient.ResponseCapture) (any, error) { return CapturedGroupProtectedBranch(c) },
			body: `{"id":1,"push_access_levels":[{"id":2,"member_role_id":8,"member_role_name":"Lead"}],"unprotect_access_levels":[{"id":3,"member_role_name":"Auditor"}]}`,
			want: func(v any) bool {
				e, _ := v.(GroupProtectedBranchExtra)
				return len(e.PushAccessLevels) == 1 && e.PushAccessLevels[0].MemberRoleName == "Lead" &&
					len(e.UnprotectAccessLevels) == 1 && e.UnprotectAccessLevels[0].MemberRoleName == "Auditor"
			},
		},
		{
			name: "merge request version",
			read: func(c *gitlabclient.ResponseCapture) (any, error) { return CapturedMergeRequestDiff(c, 1) },
			body: `{"id":1,"patch_id_sha":"abc123","diffs":[{"generated_file":true}]}`,
			want: func(v any) bool {
				e, _ := v.(MergeRequestDiffExtra)
				return e.PatchIDSHA == "abc123" && len(e.Diffs) == 1 && e.Diffs[0].GeneratedFile
			},
		},
		{
			name: "feature",
			read: func(c *gitlabclient.ResponseCapture) (any, error) { return CapturedFeature(c) },
			body: `{"name":"flag","definition":{"feature_issue_url":"https://example/1","intended_to_rollout_by":"17.0"}}`,
			want: func(v any) bool {
				e, _ := v.(FeatureExtra)
				return e.Definition.FeatureIssueURL == "https://example/1" && e.Definition.IntendedToRolloutBy == "17.0"
			},
		},
		{
			name: "feature flag user list",
			read: func(c *gitlabclient.ResponseCapture) (any, error) { return CapturedFeatureFlagUserList(c) },
			body: `{"id":1,"path":"/p","edit_path":"/e"}`,
			want: func(v any) bool {
				e, _ := v.(FeatureFlagUserListExtra)
				return e.Path == "/p" && e.EditPath == "/e"
			},
		},
		{
			name: "commit comment",
			read: func(c *gitlabclient.ResponseCapture) (any, error) { return CapturedCommitComment(c) },
			body: `{"note":"hi","created_at":"2026-04-07T00:00:00.000Z"}`,
			want: func(v any) bool {
				e, _ := v.(CommitCommentExtra)
				return e.CreatedAt != nil && e.CreatedAt.Month() == 4
			},
		},
		{
			name: "deployment",
			read: func(c *gitlabclient.ResponseCapture) (any, error) { return CapturedDeployment(c) },
			body: `{"id":1,"pending_approval_count":2,"approvals":[{"status":"approved","comment":"ship it","user":{"id":3,"username":"rev"}}],` +
				`"approval_summary":{"rules":[{"id":5,"required_approvals":2,"access_level":40}]}}`,
			want: func(v any) bool {
				e, _ := v.(DeploymentExtra)
				return len(e.Approvals) == 1 && e.Approvals[0].Status == "approved" &&
					e.Approvals[0].User != nil && e.Approvals[0].User.Username == "rev" &&
					e.ApprovalSummary != nil && len(e.ApprovalSummary.Rules) == 1 && e.ApprovalSummary.Rules[0].RequiredApprovals == 2
			},
		},
		{
			name: "pages domain",
			read: func(c *gitlabclient.ResponseCapture) (any, error) { return CapturedPagesDomain(c) },
			body: `{"domain":"example.com","certificate_expiration":{"expired":false,"expiration":"2026-09-01T00:00:00.000Z"}}`,
			want: func(v any) bool {
				e, _ := v.(PagesDomainExtra)
				return e.CertificateExpiration != nil && !e.CertificateExpiration.Expired &&
					e.CertificateExpiration.Expiration != nil && e.CertificateExpiration.Expiration.Year() == 2026
			},
		},
		{
			name: "resource state event",
			read: func(c *gitlabclient.ResponseCapture) (any, error) { return CapturedResourceStateEvent(c) },
			body: `{"id":1,"source_commit":"abc123","source_merge_request_id":7}`,
			want: func(v any) bool {
				e, _ := v.(ResourceStateEventExtra)
				return e.SourceCommit == "abc123" && e.SourceMergeRequestID == 7
			},
		},
		{
			name: "resource milestone event",
			read: func(c *gitlabclient.ResponseCapture) (any, error) { return CapturedResourceMilestoneEvent(c) },
			body: `{"id":1,"state":"opened"}`,
			want: func(v any) bool { e, _ := v.(ResourceMilestoneEventExtra); return e.State == "opened" },
		},
		{
			name: "todo",
			read: func(c *gitlabclient.ResponseCapture) (any, error) { return CapturedTodo(c) },
			body: `{"id":1,"author":{"id":2,"username":"ada","locked":true,"public_email":"ada@example.com"}}`,
			want: func(v any) bool {
				e, _ := v.(TodoExtra)
				return e.Author.Locked && e.Author.PublicEmail == "ada@example.com"
			},
		},
		{
			name: "board",
			read: func(c *gitlabclient.ResponseCapture) (any, error) { return CapturedBoard(c) },
			body: `{"id":1,"group":{"id":4,"name":"Acme","web_url":"https://example/groups/acme"}}`,
			want: func(v any) bool {
				e, _ := v.(BoardExtra)
				return e.Group != nil && e.Group.ID == 4 && e.Group.WebURL == "https://example/groups/acme"
			},
		},
		{
			// The board is scoped to weight 0, which is a scope of its own and
			// has to stay apart from null.
			name: "group board",
			read: func(c *gitlabclient.ResponseCapture) (any, error) { return CapturedGroupBoard(c) },
			body: `{"id":1,"weight":0}`,
			want: func(v any) bool {
				e, _ := v.(GroupBoardExtra)
				return reflect.DeepEqual(e, GroupBoardExtra{Weight: new(int64(0))})
			},
		},
		{
			// A board with no weight scope, which GitLab sends as null, reads as
			// none.
			name: "group board with no scope",
			read: func(c *gitlabclient.ResponseCapture) (any, error) { return CapturedGroupBoard(c) },
			body: `{"id":1,"weight":null}`,
			want: func(v any) bool {
				e, _ := v.(GroupBoardExtra)
				return e.Weight == nil
			},
		},
		{
			name: "CI variable",
			read: func(c *gitlabclient.ResponseCapture) (any, error) { return CapturedCIVariable(c) },
			body: `{"key":"TOKEN","environment_scope":"production","hidden":true}`,
			want: func(v any) bool {
				e, _ := v.(CIVariableExtra)
				return e.EnvironmentScope == "production" && e.Hidden
			},
		},
		{
			name: "wiki page",
			read: func(c *gitlabclient.ResponseCapture) (any, error) { return CapturedWiki(c) },
			body: `{"slug":"home","wiki_page_meta_id":11,"front_matter":{"title":"Home"}}`,
			want: func(v any) bool {
				e, _ := v.(WikiExtra)
				return e.WikiPageMetaID == 11 && e.FrontMatter["title"] == "Home"
			},
		},
		{
			name: "service account",
			read: func(c *gitlabclient.ResponseCapture) (any, error) { return CapturedServiceAccount(c) },
			body: `{"id":1,"public_email":"svc@example","external":true}`,
			want: func(v any) bool {
				e, _ := v.(ServiceAccountExtra)
				return e.PublicEmail == "svc@example" && e.External != nil && *e.External
			},
		},
		{
			name: "SSH certificate",
			read: func(c *gitlabclient.ResponseCapture) (any, error) { return CapturedSSHCertificate(c) },
			body: `{"id":1,"fingerprint":"SHA256:abc"}`,
			want: func(v any) bool { e, _ := v.(SSHCertificateExtra); return e.Fingerprint == "SHA256:abc" },
		},
		{
			name: "runner manager",
			read: first(func(c *gitlabclient.ResponseCapture, n int) (any, error) { return CapturedRunnerManagers(c, n) }),
			body: `[{"id":1,"job_execution_status":"idle"}]`,
			want: func(v any) bool {
				e, _ := v.([]RunnerManagerExtra)
				return len(e) == 1 && e[0].JobExecutionStatus == "idle"
			},
		},
		{
			name: "feature definition",
			read: first(func(c *gitlabclient.ResponseCapture, n int) (any, error) { return CapturedFeatureDefinitions(c, n) }),
			body: `[{"name":"flag","feature_issue_url":"https://example/2","intended_to_rollout_by":"17.1"}]`,
			want: func(v any) bool {
				e, _ := v.([]FeatureDefinitionExtra)
				return len(e) == 1 && e[0].FeatureIssueURL == "https://example/2" && e[0].IntendedToRolloutBy == "17.1"
			},
		},
		{
			name: "dependency",
			read: first(func(c *gitlabclient.ResponseCapture, n int) (any, error) { return CapturedDependencies(c, n) }),
			body: `[{"name":"rails","malware":true}]`,
			want: func(v any) bool {
				e, _ := v.([]DependencyExtra)
				return len(e) == 1 && e[0].Malware != nil && *e[0].Malware
			},
		},
		{
			name: "bridge",
			read: first(func(c *gitlabclient.ResponseCapture, n int) (any, error) { return CapturedBridges(c, n) }),
			body: `[{"id":1,"project":{"ci_job_token_scope_enabled":true}}]`,
			want: func(v any) bool {
				e, _ := v.([]BridgeExtra)
				return len(e) == 1 && e[0].Project != nil && e[0].Project.CIJobTokenScopeEnabled
			},
		},
		{
			name: "deploy key",
			read: func(c *gitlabclient.ResponseCapture) (any, error) { return CapturedDeployKey(c) },
			body: `{"id":1,` +
				`"projects_with_write_access":[{"id":11,"path_with_namespace":"group/writer","created_at":"2026-01-02T03:04:05Z"}],` +
				`"projects_with_readonly_access":[{"id":12,"path_with_namespace":"group/reader"}]}`,
			want: func(v any) bool {
				e, _ := v.(DeployKeyExtra)
				return len(e.ProjectsWithWriteAccess) == 1 && e.ProjectsWithWriteAccess[0].ID == 11 &&
					e.ProjectsWithWriteAccess[0].CreatedAt != nil &&
					len(e.ProjectsWithReadonlyAccess) == 1 && e.ProjectsWithReadonlyAccess[0].ID == 12
			},
		},
		{
			name: "namespace",
			read: func(c *gitlabclient.ResponseCapture) (any, error) { return CapturedNamespace(c) },
			body: `{"id":1,"shared_runners_minutes_limit":400,` +
				`"extra_shared_runners_minutes_limit":50,"additional_purchased_storage_size":10240}`,
			want: func(v any) bool {
				e, _ := v.(NamespaceExtra)
				return e.SharedRunnersMinutesLimit != nil && *e.SharedRunnersMinutesLimit == 400 &&
					e.ExtraSharedRunnersMinutesLimit != nil && e.AdditionalPurchasedStorageSize != nil
			},
		},
		{
			name: "package",
			read: func(c *gitlabclient.ResponseCapture) (any, error) {
				return CapturedPackage(c, 1)
			},
			// pipelines is what GitLab sends for it since 16.1: the constant
			// empty list, with nothing on it for the reader to take.
			body: `{"id":10,"creator_id":57,` +
				`"pipeline":{"id":70,"iid":2,"project_id":41,"source":"web",` +
				`"user":{"id":6,"username":"bob","public_email":"bob@example.com","locked":false}},` +
				`"pipelines":[],` +
				`"versions":[{"id":9,"version":"0.9.0",` +
				`"pipeline":{"id":77,"iid":4,"project_id":42,"source":"push",` +
				`"user":{"id":5,"username":"alice","public_email":"alice@example.com","locked":true}}}]}`,
			want: readTheSentPackage,
		},
		{
			// The pending request is the shape that carries nothing of the
			// membership, so the body offers membership keys and the check is
			// that the four UserBasic ones arrived. A shape that embedded
			// MemberExtra again would pass the first half of this and publish
			// ten keys GitLab never sends on these routes.
			name: "access requester",
			read: func(c *gitlabclient.ResponseCapture) (any, error) { return CapturedAccessRequester(c) },
			body: `{"id":1,"public_email":"pub@example.com","locked":true,` +
				`"avatar_url":"https://example/a.png","web_url":"https://example/u",` +
				`"access_level":30,"membership_state":"active"}`,
			want: func(v any) bool {
				e, _ := v.(AccessRequesterExtra)
				return e.Locked && e.PublicEmail == "pub@example.com" &&
					e.AvatarURL == "https://example/a.png" && e.WebURL == "https://example/u"
			},
		},
		{
			name: "approved member",
			read: func(c *gitlabclient.ResponseCapture) (any, error) { return CapturedApprovedMember(c) },
			body: `{"id":1,"public_email":"pub@example.com","locked":true,"avatar_url":"https://example/a.png",` +
				`"avatar_path":"/uploads/a.png","custom_attributes":[{"key":"team","value":"core"}],` +
				`"web_url":"https://example/u","created_by":{"id":9,"username":"owner"},` +
				`"expires_at":"2027-01-31","group_saml_identity":{"extern_uid":"saml-1","provider":"group_saml"},` +
				`"group_scim_identity":{"extern_uid":"scim-1","group_id":4,"active":true},` +
				`"email":"member@example.com","override":true,` +
				`"membership_state":"active","member_role":{"id":3,"name":"Auditor"}}`,
			want: readTheSentApprovedMember,
		},
		{
			name: "billable member",
			read: first(func(c *gitlabclient.ResponseCapture, n int) (any, error) { return CapturedBillableMembers(c, n) }),
			body: `[{"id":1,"locked":true,"public_email":"pub@example.com"}]`,
			want: func(v any) bool {
				e, _ := v.([]BillableMemberExtra)
				return len(e) == 1 && e[0].Locked && e[0].PublicEmail == "pub@example.com"
			},
		},
		{
			name: "group token",
			read: first(func(c *gitlabclient.ResponseCapture, n int) (any, error) { return CapturedGroupTokens(c, n) }),
			body: `[{"id":1,"granular":true,"granular_scopes":[{"access":"user"}]}]`,
			want: func(v any) bool {
				e, _ := v.([]GroupTokenExtra)
				return len(e) == 1 && len(e[0].GranularScopes) == 1
			},
		},
		{
			name: "integration",
			read: func(c *gitlabclient.ResponseCapture) (any, error) { return CapturedIntegration(c) },
			body: `{"id":1,"filter":{"branch":"main"}}`,
			want: func(v any) bool {
				e, _ := v.(IntegrationExtra)
				return e.Filter["branch"] == "main"
			},
		},
		{
			name: "pages settings",
			read: func(c *gitlabclient.ResponseCapture) (any, error) { return CapturedPagesSettings(c) },
			body: `{"url":"https://example/p","pages_primary_domain":"https://pages.example"}`,
			want: func(v any) bool {
				e, _ := v.(PagesSettingsExtra)
				return e.PagesPrimaryDomain == "https://pages.example"
			},
		},
	}
}

// readTheSentApprovedMember reports whether the reader for the membership an
// approved request became filled every key of the entity. The two halves are
// split so each stays inside the complexity bound, and they are the entity's
// own split: what Member and the UserBasic merged into it contribute, and what
// the embed does not reach.
func readTheSentApprovedMember(v any) bool {
	e, _ := v.(ApprovedMemberExtra)
	return readTheEmbeddedMember(e.MemberExtra) && readTheApprovedMembersOwnKeys(e)
}

// readTheEmbeddedMember reports whether the keys [MemberExtra] contributes
// through the embed arrived.
func readTheEmbeddedMember(e MemberExtra) bool {
	return e.Locked && e.PublicEmail == "pub@example.com" && e.AvatarPath == "/uploads/a.png" &&
		len(e.CustomAttributes) == 1 && e.CustomAttributes[0].Value == "core" &&
		e.GroupSAMLIdentity != nil && e.GroupSAMLIdentity.ExternUID == "saml-1" &&
		e.GroupSCIMIdentity != nil && e.GroupSCIMIdentity.Active &&
		e.Override != nil && *e.Override && e.MembershipState == "active"
}

// readTheApprovedMembersOwnKeys reports whether the six keys the shape names
// beside the embed arrived.
func readTheApprovedMembersOwnKeys(e ApprovedMemberExtra) bool {
	return e.AvatarURL == "https://example/a.png" && e.WebURL == "https://example/u" &&
		e.CreatedBy != nil && e.CreatedBy.Username == "owner" &&
		e.ExpiresAt == "2027-01-31" && e.Email == "member@example.com" &&
		e.MemberRole != nil && e.MemberRole.Name == "Auditor"
}

// TestCapturedReaders_ReadEachTailEntity verifies every reader added for the
// fields GitLab sends on the entities client-go models incompletely: each one
// decodes its shape off the keys GitLab spells, and each reports a capture
// nothing ran under. A reader whose shape is only ever read as a list is
// exercised through its list reader, since the two share the shape.
func TestCapturedReaders_ReadEachTailEntity(t *testing.T) {
	_, untouched := gitlabclient.WithResponseCapture(t.Context())
	for _, testCase := range tailReaderCases() {
		t.Run(testCase.name, func(t *testing.T) {
			got, err := testCase.read(gitlabclient.CapturedBody([]byte(testCase.body)))
			if err != nil || !testCase.want(got) {
				t.Errorf("read = %+v, %v; want the captured fields", got, err)
			}
			_, err = testCase.read(untouched)
			if !errors.Is(err, gitlabclient.ErrNoResponseCaptured) {
				t.Errorf("read on a capture nothing ran under = %v, want ErrNoResponseCaptured", err)
			}
		})
	}
}

// TestCapturedTailListReaders_HoldTheCountToTheSDKs verifies every list reader
// added for those entities refuses a count other than the SDK's, naming both
// numbers and the entity, so a capture that fell out of step with the decode
// cannot pair an extra with the wrong object.
func TestCapturedTailListReaders_HoldTheCountToTheSDKs(t *testing.T) {
	for _, testCase := range []struct {
		name string
		read func(*gitlabclient.ResponseCapture, int) (int, error)
	}{
		{"pipeline triggers", func(c *gitlabclient.ResponseCapture, n int) (int, error) {
			x, e := CapturedPipelineTriggers(c, n)
			return len(x), e
		}},
		{"protected branches", func(c *gitlabclient.ResponseCapture, n int) (int, error) {
			x, e := CapturedProtectedBranches(c, n)
			return len(x), e
		}},
		{"group protected branches", func(c *gitlabclient.ResponseCapture, n int) (int, error) {
			x, e := CapturedGroupProtectedBranches(c, n)
			return len(x), e
		}},
		{"merge request versions", func(c *gitlabclient.ResponseCapture, n int) (int, error) {
			x, e := CapturedMergeRequestDiffs(c, n)
			return len(x), e
		}},
		{"runner managers", func(c *gitlabclient.ResponseCapture, n int) (int, error) {
			x, e := CapturedRunnerManagers(c, n)
			return len(x), e
		}},
		{"feature definitions", func(c *gitlabclient.ResponseCapture, n int) (int, error) {
			x, e := CapturedFeatureDefinitions(c, n)
			return len(x), e
		}},
		{"integrations", func(c *gitlabclient.ResponseCapture, n int) (int, error) {
			x, e := CapturedIntegrations(c, n)
			return len(x), e
		}},
		{"features", func(c *gitlabclient.ResponseCapture, n int) (int, error) {
			x, e := CapturedFeatures(c, n)
			return len(x), e
		}},
		{"feature flag user lists", func(c *gitlabclient.ResponseCapture, n int) (int, error) {
			x, e := CapturedFeatureFlagUserLists(c, n)
			return len(x), e
		}},
		{"commit comments", func(c *gitlabclient.ResponseCapture, n int) (int, error) {
			x, e := CapturedCommitComments(c, n)
			return len(x), e
		}},
		{"dependencies", func(c *gitlabclient.ResponseCapture, n int) (int, error) {
			x, e := CapturedDependencies(c, n)
			return len(x), e
		}},
		{"deployments", func(c *gitlabclient.ResponseCapture, n int) (int, error) {
			x, e := CapturedDeployments(c, n)
			return len(x), e
		}},
		{"pages domains", func(c *gitlabclient.ResponseCapture, n int) (int, error) {
			x, e := CapturedPagesDomains(c, n)
			return len(x), e
		}},
		{"resource state events", func(c *gitlabclient.ResponseCapture, n int) (int, error) {
			x, e := CapturedResourceStateEvents(c, n)
			return len(x), e
		}},
		{"resource milestone events", func(c *gitlabclient.ResponseCapture, n int) (int, error) {
			x, e := CapturedResourceMilestoneEvents(c, n)
			return len(x), e
		}},
		{"boards", func(c *gitlabclient.ResponseCapture, n int) (int, error) {
			x, e := CapturedBoards(c, n)
			return len(x), e
		}},
		{"group boards", func(c *gitlabclient.ResponseCapture, n int) (int, error) {
			x, e := CapturedGroupBoards(c, n)
			return len(x), e
		}},
		{"bridges", func(c *gitlabclient.ResponseCapture, n int) (int, error) {
			x, e := CapturedBridges(c, n)
			return len(x), e
		}},
		{"CI variables", func(c *gitlabclient.ResponseCapture, n int) (int, error) {
			x, e := CapturedCIVariables(c, n)
			return len(x), e
		}},
		{"wiki pages", func(c *gitlabclient.ResponseCapture, n int) (int, error) {
			x, e := CapturedWikis(c, n)
			return len(x), e
		}},
		{"service accounts", func(c *gitlabclient.ResponseCapture, n int) (int, error) {
			x, e := CapturedServiceAccounts(c, n)
			return len(x), e
		}},
		{"SSH certificates", func(c *gitlabclient.ResponseCapture, n int) (int, error) {
			x, e := CapturedSSHCertificates(c, n)
			return len(x), e
		}},
		{"deploy keys", func(c *gitlabclient.ResponseCapture, n int) (int, error) {
			x, e := CapturedDeployKeys(c, n)
			return len(x), e
		}},
		{"namespaces", func(c *gitlabclient.ResponseCapture, n int) (int, error) {
			x, e := CapturedNamespaces(c, n)
			return len(x), e
		}},
		{"access requests", func(c *gitlabclient.ResponseCapture, n int) (int, error) {
			x, e := CapturedAccessRequesters(c, n)
			return len(x), e
		}},
		{"billable members", func(c *gitlabclient.ResponseCapture, n int) (int, error) {
			x, e := CapturedBillableMembers(c, n)
			return len(x), e
		}},
	} {
		t.Run(testCase.name, func(t *testing.T) {
			body := []byte(`[{},{}]`)
			count, err := testCase.read(gitlabclient.CapturedBody(body), 2)
			if err != nil || count != 2 {
				t.Errorf("read of two = %d, %v; want two extras", count, err)
			}
			_, err = testCase.read(gitlabclient.CapturedBody(body), 1)
			want := "holds 2 " + testCase.name + " and the SDK decoded 1"
			if err == nil || !strings.Contains(err.Error(), want) {
				t.Errorf("read with another count = %v, want %q", err, want)
			}
		})
	}
}

// TestCapturedListReaders_HoldTheCountToTheSDKs verifies the two list
// readers here pair extras by position and refuse a count other than the
// SDK's with both numbers.
func TestCapturedListReaders_HoldTheCountToTheSDKs(t *testing.T) {
	runners, err := CapturedRunners(gitlabclient.CapturedBody([]byte(`[{"id":1,"job_execution_status":"idle"},{"id":2}]`)), 2)
	if err != nil || len(runners) != 2 || runners[0].JobExecutionStatus != "idle" || runners[1].JobExecutionStatus != "" {
		t.Errorf("CapturedRunners() = %+v, %v; want two extras in order", runners, err)
	}
	labels, err := CapturedLabels(gitlabclient.CapturedBody([]byte(`[{"id":1,"description_html":"<p>a</p>"}]`)), 1)
	if err != nil || len(labels) != 1 || labels[0].DescriptionHTML != "<p>a</p>" {
		t.Errorf("CapturedLabels() = %+v, %v; want one extra", labels, err)
	}
	_, err = CapturedRunners(gitlabclient.CapturedBody([]byte(`[{"id":1}]`)), 2)
	if err == nil || !strings.Contains(err.Error(), "holds 1 runners and the SDK decoded 2") {
		t.Errorf("CapturedRunners() with another count = %v, want the two numbers", err)
	}
	_, err = CapturedLabels(gitlabclient.CapturedBody([]byte(`[{"id":1}]`)), 3)
	if err == nil || !strings.Contains(err.Error(), "holds 1 labels and the SDK decoded 3") {
		t.Errorf("CapturedLabels() with another count = %v, want the two numbers", err)
	}
}

// TestCapturedMergeRequest_ReadsWhatTheSDKDoesNotModel verifies the merge
// request reader decodes the six keys GitLab's merge request entity sends that
// no client-go merge request struct declares, keeps an absent approval count
// distinct from a zero one, and reports a capture nothing ran under.
func TestCapturedMergeRequest_ReadsWhatTheSDKDoesNotModel(t *testing.T) {
	extra, err := CapturedMergeRequest(gitlabclient.CapturedBody([]byte(`{
		"id":1,"approvals_before_merge":3,"merge_status":"can_be_merged","reference":"!1",
		"work_in_progress":true,"title_html":"<h1>t</h1>","description_html":"<p>d</p>"
	}`)))
	if err != nil {
		t.Fatalf("CapturedMergeRequest() unexpected error: %v", err)
	}
	if extra.ApprovalsBeforeMerge == nil || *extra.ApprovalsBeforeMerge != 3 {
		t.Errorf("ApprovalsBeforeMerge = %v, want 3", extra.ApprovalsBeforeMerge)
	}
	if extra.MergeStatus != "can_be_merged" || extra.Reference != "!1" || !extra.WorkInProgress {
		t.Errorf("extra = %+v, want the merge status, reference and draft flag", extra)
	}
	if extra.TitleHTML != "<h1>t</h1>" || extra.DescriptionHTML != "<p>d</p>" {
		t.Errorf("rendered pair = %q/%q, want the response's own values", extra.TitleHTML, extra.DescriptionHTML)
	}

	// A null approval count must stay absent rather than arrive as zero, which
	// is a number that means something else.
	absent, err := CapturedMergeRequest(gitlabclient.CapturedBody([]byte(`{"id":1,"approvals_before_merge":null}`)))
	if err != nil || absent.ApprovalsBeforeMerge != nil {
		t.Errorf("CapturedMergeRequest() with a null count = %+v, %v; want the pointer left nil", absent, err)
	}

	_, untouched := gitlabclient.WithResponseCapture(t.Context())
	if _, err = CapturedMergeRequest(untouched); !errors.Is(err, gitlabclient.ErrNoResponseCaptured) {
		t.Errorf("read on a capture nothing ran under = %v, want ErrNoResponseCaptured", err)
	}
}

// TestCapturedMergeRequests_HoldsTheCountToTheSDKs verifies the list reader
// pairs extras by position and refuses a count other than the SDK's, naming
// both numbers.
func TestCapturedMergeRequests_HoldsTheCountToTheSDKs(t *testing.T) {
	extras, err := CapturedMergeRequests(gitlabclient.CapturedBody([]byte(`[{"id":1,"reference":"!1"},{"id":2}]`)), 2)
	if err != nil || len(extras) != 2 || extras[0].Reference != "!1" || extras[1].Reference != "" {
		t.Errorf("CapturedMergeRequests() = %+v, %v; want two extras in order", extras, err)
	}
	_, err = CapturedMergeRequests(gitlabclient.CapturedBody([]byte(`[{"id":1}]`)), 2)
	if err == nil || !strings.Contains(err.Error(), "holds 1 merge requests and the SDK decoded 2") {
		t.Errorf("CapturedMergeRequests() with another count = %v, want the two numbers", err)
	}
}

// TestCapturedPackage_HoldsTheVersionCountToTheSDKs verifies the package
// reader pairs the other versions by position only when the capture holds as
// many of them as the SDK decoded, and refuses any other count with both
// numbers, fewer and more alike, so one version's pipeline keys cannot land on
// its neighbor. The package's pipelines key is GitLab's constant empty list and
// holds nothing to count.
func TestCapturedPackage_HoldsTheVersionCountToTheSDKs(t *testing.T) {
	body := []byte(`{"pipeline":{"iid":2},"pipelines":[],"versions":[{"pipeline":{"iid":4}},{}]}`)
	extra, err := CapturedPackage(gitlabclient.CapturedBody(body), 2)
	if err != nil || extra.Pipeline == nil || extra.Pipeline.IID != 2 ||
		len(extra.Versions) != 2 || extra.Versions[0].Pipeline.IID != 4 || extra.Versions[1].Pipeline != nil {
		t.Errorf("CapturedPackage() = %+v, %v; want the package's pipeline and two versions in order", extra, err)
	}
	for _, tt := range []struct {
		decoded int
		want    string
	}{
		{decoded: 1, want: "holds 2 package versions and the SDK decoded 1"},
		{decoded: 3, want: "holds 2 package versions and the SDK decoded 3"},
	} {
		t.Run(tt.want, func(t *testing.T) {
			_, countErr := CapturedPackage(gitlabclient.CapturedBody(body), tt.decoded)
			if countErr == nil || !strings.Contains(countErr.Error(), tt.want) {
				t.Errorf("CapturedPackage() = %v, want %q", countErr, tt.want)
			}
		})
	}
}

// TestCapturedPackages_HoldsThePageToTheSDKs verifies the page reader pairs
// one extra per package in order, a null package included, and refuses a page
// whose length differs from the SDK's, naming both numbers.
func TestCapturedPackages_HoldsThePageToTheSDKs(t *testing.T) {
	body := []byte(`[null,{"pipeline":{"iid":2},"pipelines":[]}]`)
	extras, err := CapturedPackages(gitlabclient.CapturedBody(body), 2)
	if err != nil || len(extras) != 2 || extras[0].Pipeline != nil ||
		extras[1].Pipeline == nil || extras[1].Pipeline.IID != 2 {
		t.Errorf("CapturedPackages() = %+v, %v; want the null and then the package, in order", extras, err)
	}
	if _, countErr := CapturedPackages(gitlabclient.CapturedBody(body), 1); countErr == nil ||
		!strings.Contains(countErr.Error(), "holds 2 packages and the SDK decoded 1") {
		t.Errorf("CapturedPackages() with another page length = %v, want both numbers", countErr)
	}
}

// userPublicBody is what a route presenting API::Entities::UserPublic answers
// to a caller allowed to read the profile: the seven unconditional keys and the
// three follow counts.
const userPublicBody = `{
	"id":7,"username":"jdoe","commit_email":"c@example.com","discord":"jdoe#1","github":"jdoe",
	"local_time":"2:30 PM","preferred_language":"en","pronouns":"she/her","work_information":"Org",
	"followers":12,"following":34,"is_followed":true
}`

// TestCapturedUser_ReadsWhatTheSDKDoesNotModel verifies the user reader decodes
// the three keys UserPublic sends that client-go's User declares on no field,
// out of an answer that also carries the seven profile keys User models since
// v3.47.0, and reports a capture nothing ran under.
func TestCapturedUser_ReadsWhatTheSDKDoesNotModel(t *testing.T) {
	extra, err := CapturedUser(gitlabclient.CapturedBody([]byte(userPublicBody)))
	if err != nil {
		t.Fatalf("CapturedUser() unexpected error: %v", err)
	}
	if extra.Followers == nil || *extra.Followers != 12 || extra.Following == nil || *extra.Following != 34 {
		t.Errorf("counts = %v/%v, want 12 and 34", extra.Followers, extra.Following)
	}
	if extra.IsFollowed == nil || !*extra.IsFollowed {
		t.Errorf("IsFollowed = %v, want true", extra.IsFollowed)
	}

	_, untouched := gitlabclient.WithResponseCapture(t.Context())
	if _, err = CapturedUser(untouched); !errors.Is(err, gitlabclient.ErrNoResponseCaptured) {
		t.Errorf("read on a capture nothing ran under = %v, want ErrNoResponseCaptured", err)
	}
}

// TestCapturedUser_KeepsAHiddenProfileApartFromAnUnfollowedUser verifies the
// two sides of the read_user_profile condition stay distinguishable. GitLab
// sends no count at all to a caller who may not read the profile, and a zero
// count is a user nobody follows: a bare number would flatten the first into
// the second.
func TestCapturedUser_KeepsAHiddenProfileApartFromAnUnfollowedUser(t *testing.T) {
	hidden, err := CapturedUser(gitlabclient.CapturedBody([]byte(`{"id":7,"username":"jdoe"}`)))
	if err != nil || hidden.Followers != nil || hidden.Following != nil || hidden.IsFollowed != nil {
		t.Errorf("CapturedUser() on a hidden profile = %+v, %v; want the three pointers left nil", hidden, err)
	}
	none, err := CapturedUser(gitlabclient.CapturedBody([]byte(`{"id":7,"followers":0,"following":0,"is_followed":false}`)))
	if err != nil || none.Followers == nil || *none.Followers != 0 || none.IsFollowed == nil || *none.IsFollowed {
		t.Errorf("CapturedUser() on a user nobody follows = %+v, %v; want zero read as zero", none, err)
	}
}

// TestCapturedInstanceUser_ReadsTheKeysBesideThem verifies the wider reader
// carries everything CapturedUser reads and the keys only an instance-wide
// route sends, and that each condition leaves its key absent rather than zero
// when GitLab does not send it.
func TestCapturedInstanceUser_ReadsTheKeysBesideThem(t *testing.T) {
	extra, err := CapturedInstanceUser(gitlabclient.CapturedBody([]byte(`{
		"id":7,"commit_email":"c@example.com","followers":12,"bio_html":"<p>bio</p>",
		"enterprise_group_id":33,"enterprise_group_associated_at":"2026-01-02T03:04:05Z",
		"provisioned_by_group_id":44,"unconfirmed_email":"new@example.com",
		"highest_role":0,"sign_in_count":9,"plan":"premium","trial":false
	}`)))
	if err != nil {
		t.Fatalf("CapturedInstanceUser() unexpected error: %v", err)
	}
	if extra.HighestRole == nil || *extra.HighestRole != 0 || extra.SignInCount == nil || *extra.SignInCount != 9 {
		t.Errorf("role and sign-ins = %v/%v, want 0 and 9", extra.HighestRole, extra.SignInCount)
	}
	if extra.Plan != "premium" || extra.Trial == nil || *extra.Trial {
		t.Errorf("plan and trial = %q/%v, want premium and false", extra.Plan, extra.Trial)
	}
	// The embedded shape is read through the same decode.
	if extra.Followers == nil || *extra.Followers != 12 {
		t.Errorf("embedded UserExtra = %+v, want the count", extra.UserExtra)
	}
	if extra.BioHTML != "<p>bio</p>" || extra.UnconfirmedEmail != "new@example.com" {
		t.Errorf("extra = %+v, want the rendered bio and the pending address", extra)
	}
	if extra.EnterpriseGroupID == nil || *extra.EnterpriseGroupID != 33 ||
		extra.ProvisionedByGroupID == nil || *extra.ProvisionedByGroupID != 44 {
		t.Errorf("group ids = %v/%v, want 33 and 44", extra.EnterpriseGroupID, extra.ProvisionedByGroupID)
	}
	if extra.EnterpriseGroupAssociatedAt == nil || extra.EnterpriseGroupAssociatedAt.Year() != 2026 {
		t.Errorf("EnterpriseGroupAssociatedAt = %v, want the 2026 timestamp", extra.EnterpriseGroupAssociatedAt)
	}

	// An instance without the license sends neither enterprise key nor the
	// provisioning group, and an account with no address change pending sends
	// no unconfirmed_email. Group 0 is not "no group", which is why the two
	// identifiers are pointers.
	unlicensed, err := CapturedInstanceUser(gitlabclient.CapturedBody([]byte(`{"id":7}`)))
	if err != nil {
		t.Fatalf("CapturedInstanceUser() unexpected error: %v", err)
	}
	if unlicensed.EnterpriseGroupID != nil || unlicensed.EnterpriseGroupAssociatedAt != nil ||
		unlicensed.ProvisionedByGroupID != nil || unlicensed.UnconfirmedEmail != "" || unlicensed.BioHTML != "" ||
		unlicensed.HighestRole != nil || unlicensed.SignInCount != nil || unlicensed.Plan != "" || unlicensed.Trial != nil {
		t.Errorf("CapturedInstanceUser() on an unlicensed answer = %+v, want every key left absent", unlicensed)
	}
}

// TestCapturedUserListReaders_HoldTheCountToTheSDKs verifies both list readers
// pair extras by position and refuse a count other than the SDK's, naming both
// numbers.
func TestCapturedUserListReaders_HoldTheCountToTheSDKs(t *testing.T) {
	extras, err := CapturedUsers(gitlabclient.CapturedBody([]byte(`[{"id":1,"followers":5},{"id":2}]`)), 2)
	if err != nil || len(extras) != 2 || extras[0].Followers == nil || *extras[0].Followers != 5 || extras[1].Followers != nil {
		t.Errorf("CapturedUsers() = %+v, %v; want two extras in order", extras, err)
	}
	if _, err = CapturedUsers(gitlabclient.CapturedBody([]byte(`[{"id":1}]`)), 2); err == nil ||
		!strings.Contains(err.Error(), "holds 1 users and the SDK decoded 2") {
		t.Errorf("CapturedUsers() with another count = %v, want the two numbers", err)
	}

	wide, err := CapturedInstanceUsers(gitlabclient.CapturedBody([]byte(`[{"id":1,"bio_html":"<p>b</p>"},{"id":2}]`)), 2)
	if err != nil || len(wide) != 2 || wide[0].BioHTML != "<p>b</p>" || wide[1].BioHTML != "" {
		t.Errorf("CapturedInstanceUsers() = %+v, %v; want two extras in order", wide, err)
	}
	if _, err = CapturedInstanceUsers(gitlabclient.CapturedBody([]byte(`[{"id":1}]`)), 2); err == nil ||
		!strings.Contains(err.Error(), "holds 1 users and the SDK decoded 2") {
		t.Errorf("CapturedInstanceUsers() with another count = %v, want the two numbers", err)
	}
}

// TestUserBasicFrom_CompletesTheDecodedUserWithTheCapturedKeys verifies the
// one conversion of a BasicUser to the whole UserBasic entity: the six keys
// client-go decodes land on their own fields, the two the capture read beside
// them come from the extra and from nowhere else, created_at is not published,
// and a user the answer did not carry is nil whatever the extra holds. Every
// value is distinct, so a key read from its neighbor is visible.
func TestUserBasicFrom_CompletesTheDecodedUserWithTheCapturedKeys(t *testing.T) {
	created := time.Date(2026, 1, 2, 3, 4, 5, 0, time.UTC)
	decoded := &gl.BasicUser{
		ID: 7, Username: "ada", Name: "Ada Lovelace", State: "blocked", CreatedAt: &created,
		AvatarURL: "https://gitlab.example.com/a/7.png", WebURL: "https://gitlab.example.com/ada",
	}
	extra := UserBasicExtra{Locked: true, PublicEmail: "ada@example.com"}
	for _, testCase := range []struct {
		name  string
		user  *gl.BasicUser
		extra UserBasicExtra
		want  *UserBasicOutput
	}{
		{name: "no user carried", user: nil, extra: extra, want: nil},
		{name: "decoded and captured keys", user: decoded, extra: extra, want: &UserBasicOutput{
			ID: 7, Username: "ada", PublicEmail: "ada@example.com", Name: "Ada Lovelace", State: "blocked",
			Locked: true, AvatarURL: "https://gitlab.example.com/a/7.png", WebURL: "https://gitlab.example.com/ada",
		}},
		{name: "nothing captured beside the user", user: decoded, extra: UserBasicExtra{}, want: &UserBasicOutput{
			ID: 7, Username: "ada", Name: "Ada Lovelace", State: "blocked",
			AvatarURL: "https://gitlab.example.com/a/7.png", WebURL: "https://gitlab.example.com/ada",
		}},
	} {
		t.Run(testCase.name, func(t *testing.T) {
			if got := UserBasicFrom(testCase.user, testCase.extra); !reflect.DeepEqual(got, testCase.want) {
				t.Errorf("UserBasicFrom() = %+v, want %+v", got, testCase.want)
			}
		})
	}
}

// TestMergeRequestOutput_ApplyExtra_FillsEveryCapturedKey verifies ApplyExtra
// writes all six keys onto the shared output shape. It is the one place the
// four packages aliasing that shape rely on, so a key added to
// MergeRequestExtra and forgotten here would be a schema field nothing fills.
func TestMergeRequestOutput_ApplyExtra_FillsEveryCapturedKey(t *testing.T) {
	approvals := int64(4)
	var out MergeRequestOutput
	out.ApplyExtra(MergeRequestExtra{
		ApprovalsBeforeMerge: &approvals,
		MergeStatus:          "cannot_be_merged",
		Reference:            "!9",
		WorkInProgress:       true,
		TitleHTML:            "<h1>t</h1>",
		DescriptionHTML:      "<p>d</p>",
	})
	if out.ApprovalsBeforeMerge == nil || *out.ApprovalsBeforeMerge != 4 {
		t.Errorf("ApprovalsBeforeMerge = %v, want 4", out.ApprovalsBeforeMerge)
	}
	if out.MergeStatus != "cannot_be_merged" || out.Reference != "!9" || !out.WorkInProgress {
		t.Errorf("out = %+v, want the merge status, reference and draft flag", out)
	}
	if out.TitleHTML != "<h1>t</h1>" || out.DescriptionHTML != "<p>d</p>" {
		t.Errorf("rendered pair = %q/%q, want the extra's own values", out.TitleHTML, out.DescriptionHTML)
	}
}

// TestCapturedSplitReaders_ReadOneObjectEach verifies the single-object readers
// the one-type-per-entity split added (a group, a basic and a full issue, a
// project, a group hook, a project approval rule): each decodes the keys its
// entity sends on the spelling GitLab uses, a key inherited from the narrower
// entity included, and each reports a capture nothing ran under.
func TestCapturedSplitReaders_ReadOneObjectEach(t *testing.T) {
	_, untouched := gitlabclient.WithResponseCapture(t.Context())
	for _, testCase := range []struct {
		name string
		body string
		read func(*gitlabclient.ResponseCapture) (bool, error)
	}{
		{"group", `{"allow_personal_snippets":true}`, func(c *gitlabclient.ResponseCapture) (bool, error) {
			x, e := CapturedGroup(c)
			return x.AllowPersonalSnippets != nil && *x.AllowPersonalSnippets, e
		}},
		{"basic issue", `{"blocking_issues_count":3,"type":"ISSUE"}`, func(c *gitlabclient.ResponseCapture) (bool, error) {
			x, e := CapturedIssueBasic(c)
			return x.BlockingIssuesCount != nil && *x.BlockingIssuesCount == 3 && x.Type == "ISSUE", e
		}},
		{"issue", `{"epic_iid":5,"severity":"HIGH","start_date":"2026-01-02"}`, func(c *gitlabclient.ResponseCapture) (bool, error) {
			x, e := CapturedIssue(c)
			return x.EpicIID != nil && *x.EpicIID == 5 && x.Severity == "HIGH" && x.StartDate == "2026-01-02", e
		}},
		{"project", `{"max_pipelines_per_merge_train":4,"description_html":"<p>d</p>"}`, func(c *gitlabclient.ResponseCapture) (bool, error) {
			x, e := CapturedProject(c)
			return x.MaxPipelinesPerMergeTrain != nil && *x.MaxPipelinesPerMergeTrain == 4 &&
				x.DescriptionHTML != nil && *x.DescriptionHTML == "<p>d</p>", e
		}},
		{"group hook", `{"repository_update_events":true}`, func(c *gitlabclient.ResponseCapture) (bool, error) {
			x, e := CapturedGroupHook(c)
			return x.RepositoryUpdateEvents, e
		}},
		{"group hook delivery logging", `{"log_successful_deliveries":true}`, func(c *gitlabclient.ResponseCapture) (bool, error) {
			x, e := CapturedGroupHook(c)
			return x.LogSuccessfulDeliveries != nil && *x.LogSuccessfulDeliveries && x.LogFailedDeliveries == nil, e
		}},
		{"hook delivery logging", `{"log_successful_deliveries":false,"log_failed_deliveries":true}`, func(c *gitlabclient.ResponseCapture) (bool, error) {
			x, e := CapturedHookDeliveryLogging(c)
			return x.LogSuccessfulDeliveries != nil && !*x.LogSuccessfulDeliveries && x.LogFailedDeliveries != nil && *x.LogFailedDeliveries, e
		}},
		{"project approval rule", `{"coverage_minimum_threshold":80.5}`, func(c *gitlabclient.ResponseCapture) (bool, error) {
			x, e := CapturedProjectApprovalRule(c)
			return x.CoverageMinimumThreshold != nil && *x.CoverageMinimumThreshold == 80.5, e
		}},
	} {
		t.Run(testCase.name, func(t *testing.T) {
			if ok, err := testCase.read(gitlabclient.CapturedBody([]byte(testCase.body))); err != nil || !ok {
				t.Errorf("read = %v, %v; want the captured keys", ok, err)
			}
			if _, err := testCase.read(untouched); !errors.Is(err, gitlabclient.ErrNoResponseCaptured) {
				t.Errorf("read on a capture nothing ran under = %v, want ErrNoResponseCaptured", err)
			}
		})
	}
}

// logsOnlyFailedDeliveries reports whether a hook said it records failed
// deliveries and left out the key for the successful ones.
func logsOnlyFailedDeliveries(hook HookDeliveryLogging) bool {
	return hook.LogFailedDeliveries != nil && *hook.LogFailedDeliveries && hook.LogSuccessfulDeliveries == nil
}

// TestCapturedSplitListReaders_ReadAndHoldTheCount verifies the list readers
// the same split added, the one that reads the user out of a starrer row
// included: each reads its keys off a page, refuses a page whose length is
// not the count the SDK decoded, and reports a capture nothing ran under.
func TestCapturedSplitListReaders_ReadAndHoldTheCount(t *testing.T) {
	_, untouched := gitlabclient.WithResponseCapture(t.Context())
	for _, testCase := range []struct {
		name string
		body string
		read func(*gitlabclient.ResponseCapture, int) (bool, error)
	}{
		{"groups", `[{"show_diff_preview_in_email":true}]`, func(c *gitlabclient.ResponseCapture, n int) (bool, error) {
			x, e := CapturedGroups(c, n)
			return len(x) == 1 && x[0].ShowDiffPreviewInEmail, e
		}},
		{"basic issues", `[{"type":"INCIDENT"}]`, func(c *gitlabclient.ResponseCapture, n int) (bool, error) {
			x, e := CapturedIssueBasics(c, n)
			return len(x) == 1 && x[0].Type == "INCIDENT", e
		}},
		{"issues", `[{"task_status":"1 of 2 checklist items completed"}]`, func(c *gitlabclient.ResponseCapture, n int) (bool, error) {
			x, e := CapturedIssues(c, n)
			return len(x) == 1 && x[0].TaskStatus == "1 of 2 checklist items completed", e
		}},
		{"projects", `[{"repository_object_format":"sha256"}]`, func(c *gitlabclient.ResponseCapture, n int) (bool, error) {
			x, e := CapturedProjects(c, n)
			return len(x) == 1 && x[0].RepositoryObjectFormat != nil && *x[0].RepositoryObjectFormat == "sha256", e
		}},
		{"project users", `[{"locked":true,"public_email":"dev@example.com"}]`, func(c *gitlabclient.ResponseCapture, n int) (bool, error) {
			x, e := CapturedUserBasics(c, n)
			return len(x) == 1 && x[0].Locked && x[0].PublicEmail == "dev@example.com", e
		}},
		{"starrers", `[{"starred_since":"2026-01-02T00:00:00Z","user":{"locked":true,"public_email":"s@example.com"}}]`, func(c *gitlabclient.ResponseCapture, n int) (bool, error) {
			x, e := CapturedNestedUserBasics(c, n)
			return len(x) == 1 && x[0].Locked && x[0].PublicEmail == "s@example.com", e
		}},
		{"group hooks", `[{"repository_update_events":true}]`, func(c *gitlabclient.ResponseCapture, n int) (bool, error) {
			x, e := CapturedGroupHooks(c, n)
			return len(x) == 1 && x[0].RepositoryUpdateEvents, e
		}},
		{"hooks delivery logging", `[{"log_failed_deliveries":true}]`, func(c *gitlabclient.ResponseCapture, n int) (bool, error) {
			x, e := CapturedHooksDeliveryLogging(c, n)
			return len(x) == 1 && logsOnlyFailedDeliveries(x[0]), e
		}},
		{"project approval rules", `[{"coverage_minimum_threshold":90.25}]`, func(c *gitlabclient.ResponseCapture, n int) (bool, error) {
			x, e := CapturedProjectApprovalRules(c, n)
			return len(x) == 1 && x[0].CoverageMinimumThreshold != nil && *x[0].CoverageMinimumThreshold == 90.25, e
		}},
	} {
		t.Run(testCase.name, func(t *testing.T) {
			page := gitlabclient.CapturedBody([]byte(testCase.body))
			if ok, err := testCase.read(page, 1); err != nil || !ok {
				t.Errorf("read of a one-row page = %v, %v; want the captured keys", ok, err)
			}
			if _, err := testCase.read(page, 2); err == nil || !strings.Contains(err.Error(), "holds 1") {
				t.Errorf("read with a count the page does not hold = %v, want the two numbers", err)
			}
			if _, err := testCase.read(untouched, 0); !errors.Is(err, gitlabclient.ErrNoResponseCaptured) {
				t.Errorf("read on a capture nothing ran under = %v, want ErrNoResponseCaptured", err)
			}
		})
	}
}

// TestMemberRoleNameAt_InAndOutOfRange_ReturnsTheNameOrNothing pins the bound
// the access level converters lean on: an index the capture holds answers its
// name, and one before or past the array answers "" rather than panicking.
// The first level carries a name, since index 0 is where the lower bound sits:
// a bound that refused it too would answer "" for the first access level of
// every protected branch, and a nameless first level could not show that.
func TestMemberRoleNameAt_InAndOutOfRange_ReturnsTheNameOrNothing(t *testing.T) {
	extras := []ProtectedRefAccessExtra{{MemberRoleName: "Auditor"}, {}, {MemberRoleName: "Lead"}}
	for _, testCase := range []struct {
		name  string
		index int
		want  string
	}{
		{"the first level", 0, "Auditor"},
		{"a level with no name", 1, ""},
		{"a level with a name", 2, "Lead"},
		{"past the array", 3, ""},
		{"before the array", -1, ""},
	} {
		t.Run(testCase.name, func(t *testing.T) {
			if got := MemberRoleNameAt(extras, testCase.index); got != testCase.want {
				t.Errorf("MemberRoleNameAt(%d) = %q, want %q", testCase.index, got, testCase.want)
			}
		})
	}
}

// TestIdentitySAMLProviderID_ReadsTheIdentityAtItsPosition verifies a user's
// identities are read off the capture in the order GitLab sent them: a
// group_saml identity names its provider, any other sends null and names
// none, and an index outside the array names none either. The first identity
// names a provider, since index 0 is where the lower bound sits.
func TestIdentitySAMLProviderID_ReadsTheIdentityAtItsPosition(t *testing.T) {
	extra, err := CapturedUser(gitlabclient.CapturedBody([]byte(`{"id":7,"identities":[
		{"provider":"group_saml","extern_uid":"u2","saml_provider_id":5},
		{"provider":"ldap","extern_uid":"u1","saml_provider_id":null}
	]}`)))
	if err != nil {
		t.Fatalf("CapturedUser() unexpected error: %v", err)
	}
	for _, testCase := range []struct {
		name  string
		index int
		want  *int64
	}{
		{"a group_saml identity", 0, new(int64(5))},
		{"an identity naming none", 1, nil},
		{"past the array", 2, nil},
		{"before the array", -1, nil},
	} {
		t.Run(testCase.name, func(t *testing.T) {
			if got := extra.IdentitySAMLProviderID(testCase.index); !reflect.DeepEqual(got, testCase.want) {
				t.Errorf("IdentitySAMLProviderID(%d) = %v, want %v", testCase.index, got, testCase.want)
			}
		})
	}
}

// TestCapturedEvents_ReadThePushRefCount verifies the list reader pairs each
// event with its push's ref_count by position, keeps GitLab's null apart from
// a count, reads no count off an event that is not a push, and refuses a
// count of events other than the SDK's.
func TestCapturedEvents_ReadThePushRefCount(t *testing.T) {
	extras, err := CapturedEvents(gitlabclient.CapturedBody([]byte(`[
		{"id":1,"push_data":{"ref_count":3}},
		{"id":2,"push_data":{"ref_count":null}},
		{"id":3}
	]`)), 3)
	if err != nil || len(extras) != 3 {
		t.Fatalf("CapturedEvents() = %+v, %v; want three extras", extras, err)
	}
	want := []*int64{new(int64(3)), nil, nil}
	for i, extra := range extras {
		if got := extra.PushRefCount(); !reflect.DeepEqual(got, want[i]) {
			t.Errorf("event %d PushRefCount() = %v, want %v", i, got, want[i])
		}
	}
	if _, err = CapturedEvents(gitlabclient.CapturedBody([]byte(`[{"id":1}]`)), 2); err == nil ||
		!strings.Contains(err.Error(), "holds 1 events and the SDK decoded 2") {
		t.Errorf("CapturedEvents() with another count = %v, want the two numbers", err)
	}
}
