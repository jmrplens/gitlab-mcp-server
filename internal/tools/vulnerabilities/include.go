// Copyright (c) 2026 José M. Requena Plens
// SPDX-License-Identifier: MIT

package vulnerabilities

import (
	"fmt"
	"reflect"
	"slices"
	"strconv"
	"strings"

	"github.com/jmrplens/gitlab-mcp-server/v3/internal/toolutil"
)

// The fields of a vulnerability a caller asks for by name. vulnFields says why
// they are not read for everyone: GitLab marks most of them an experiment it
// may change, some are newer than the oldest GitLab the list answers on, and
// the collections cost a page more than GitLab allows it at its largest. Named
// in include, a field is that caller's choice, and a document that names none
// of them is the one an older GitLab still answers.

// optionalFields are the fields the lists and the get read on request.
var optionalFields = toolutil.GraphQLOptionalFields{
	{Name: "due_date", Cost: 1},
	{Name: "custom_risk_score", Cost: 1},
	{Name: "malware", Cost: 1},
	{Name: "reachability", Cost: 1},
	{Name: "unverified", Cost: 1},
	{Name: "validity_display_state", Cost: 1},
	{Name: "policy_violations", Cost: 1},
	{Name: "policy_auto_dismissed", Cost: 1},
	{Name: "ai_explanation_available", Cost: 1},
	{Name: "ai_resolution", Cost: 2},
	{Name: "archival_information", Cost: 3},
	{Name: "representation_information", Cost: 2},
	{Name: "tracked_ref", Cost: 7},
	{Name: "ascp_component", Cost: 5},
	{Name: "initial_detected_pipeline", Cost: 6},
	{Name: "latest_detected_pipeline", Cost: 6},
	{Name: "state_transitions", Cost: 11},
	{Name: "severity_overrides", Cost: 18},
	{Name: "merge_requests", Cost: 6},
	{Name: "flags", Cost: 9},
	{Name: "ai_workflows", Cost: 7},
}

// getOptionalFields adds what only the get reads: the external issues, each of
// which GitLab fetches from the tracker while it answers, and the
// dependencies.
var getOptionalFields = append(slices.Clip(optionalFields), toolutil.GraphQLOptionalFields{
	{Name: "external_issue_links", Cost: 12},
	{Name: "dependencies", Cost: 18},
}...)

// The complexity of each list document before its optional fields. The
// instance's has no project or group around the connection.
var (
	ownedListCost    = toolutil.GraphQLPageCost{Fixed: 1, PerPage: 118}
	instanceListCost = toolutil.GraphQLPageCost{PerPage: 118}
)

// optionalFlags declares the flag of every optional field, and optionalSelection
// selects each behind its own, which is what [toolutil.TrimGraphQLDocument]
// takes a field out by.
const (
	optionalFlags = `
  $withDueDate: Boolean = false
  $withCustomRiskScore: Boolean = false
  $withMalware: Boolean = false
  $withReachability: Boolean = false
  $withUnverified: Boolean = false
  $withValidityDisplayState: Boolean = false
  $withPolicyViolations: Boolean = false
  $withPolicyAutoDismissed: Boolean = false
  $withAiExplanationAvailable: Boolean = false
  $withAiResolution: Boolean = false
  $withArchivalInformation: Boolean = false
  $withRepresentationInformation: Boolean = false
  $withTrackedRef: Boolean = false
  $withAscpComponent: Boolean = false
  $withInitialDetectedPipeline: Boolean = false
  $withLatestDetectedPipeline: Boolean = false
  $withStateTransitions: Boolean = false
  $withSeverityOverrides: Boolean = false
  $withMergeRequests: Boolean = false
  $withFlags: Boolean = false
  $withAiWorkflows: Boolean = false`

	optionalSelection = `
    dueDate @include(if: $withDueDate)
    customRiskScore @include(if: $withCustomRiskScore)
    malware @include(if: $withMalware)
    reachability @include(if: $withReachability)
    unverified @include(if: $withUnverified)
    validityDisplayState @include(if: $withValidityDisplayState)
    policyViolations @include(if: $withPolicyViolations)
    policyAutoDismissed @include(if: $withPolicyAutoDismissed)
    aiExplanationAvailable @include(if: $withAiExplanationAvailable)
    aiResolutionAvailable @include(if: $withAiResolution)
    aiResolutionEnabled @include(if: $withAiResolution)
    archivalInformation @include(if: $withArchivalInformation) {
      aboutToBeArchived
      expectedToBeArchivedOn
    }
    representationInformation @include(if: $withRepresentationInformation) {
      resolvedInCommitSha
    }
    trackedRef @include(if: $withTrackedRef) {
      id
      name
      refType
      state
      isDefault
      trackedAt
    }
    ascpComponent @include(if: $withAscpComponent) {
      id
      title
      subDirectory
      description
    }
    initialDetectedPipeline @include(if: $withInitialDetectedPipeline) {` + pipelineSelection + `}
    latestDetectedPipeline @include(if: $withLatestDetectedPipeline) {` + pipelineSelection + `}
    stateTransitions @include(if: $withStateTransitions) {
      nodes {
        fromState
        toState
        createdAt
        comment
        dismissalReason
        author {` + toolutil.UserCoreRefSelection + `}
      }
    }
    severityOverrides @include(if: $withSeverityOverrides) {` + toolutil.VulnerabilitySeverityOverridesSelection + `}
    mergeRequests @include(if: $withMergeRequests) {
      nodes {` + toolutil.VulnerabilityReferenceSelection + `}
    }
    flags @include(if: $withFlags) {
      nodes {
        id
        status
        origin
        confidenceScore
        description
        createdAt
        updatedAt
      }
    }
    aiWorkflows @include(if: $withAiWorkflows) {
      nodes {
        workflowName
        workflow {
          id
          humanStatus
          webUrl
        }
      }
    }`

	pipelineSelection = `
      id
      iid
      status
      ref
      sha
    `

	getOptionalFlags = optionalFlags + `
  $withExternalIssueLinks: Boolean = false
  $withDependencies: Boolean = false`

	getOptionalSelection = optionalSelection + `
    externalIssueLinks @include(if: $withExternalIssueLinks) {
      nodes {
        id
        linkType
        externalIssue {
          title
          relativeReference
          status
          externalTracker
          webUrl
          createdAt
          updatedAt
        }
      }
    }
    dependencies @include(if: $withDependencies) {
      nodes {
        id
        name
        version
        packager
        location {
          path
          blobPath
        }
      }
    }`
)

// gqlOptionalFields decodes what optionalSelection selects. A field nobody
// asked for is absent from the answer and stays nil, which is what tells it
// from one GitLab answered false or empty.
type gqlOptionalFields struct {
	DueDate                   string                                            `json:"dueDate"`
	CustomRiskScore           *float64                                          `json:"customRiskScore"`
	Malware                   *bool                                             `json:"malware"`
	Reachability              string                                            `json:"reachability"`
	Unverified                *bool                                             `json:"unverified"`
	ValidityDisplayState      string                                            `json:"validityDisplayState"`
	PolicyViolations          string                                            `json:"policyViolations"`
	PolicyAutoDismissed       *bool                                             `json:"policyAutoDismissed"`
	AIExplanationAvailable    *bool                                             `json:"aiExplanationAvailable"`
	AIResolutionAvailable     *bool                                             `json:"aiResolutionAvailable"`
	AIResolutionEnabled       *bool                                             `json:"aiResolutionEnabled"`
	ArchivalInformation       *gqlArchivalInformation                           `json:"archivalInformation"`
	RepresentationInformation *gqlRepresentationInformation                     `json:"representationInformation"`
	TrackedRef                *gqlTrackedRef                                    `json:"trackedRef"`
	ASCPComponent             *gqlASCPComponent                                 `json:"ascpComponent"`
	InitialDetectedPipeline   *gqlPipeline                                      `json:"initialDetectedPipeline"`
	LatestDetectedPipeline    *gqlPipeline                                      `json:"latestDetectedPipeline"`
	StateTransitions          *gqlNodes[gqlStateTransition]                     `json:"stateTransitions"`
	SeverityOverrides         *toolutil.GraphQLVulnerabilitySeverityOverrides   `json:"severityOverrides"`
	MergeRequests             *gqlNodes[toolutil.GraphQLVulnerabilityReference] `json:"mergeRequests"`
	Flags                     *gqlNodes[gqlFlag]                                `json:"flags"`
	AIWorkflows               *gqlNodes[gqlAIWorkflow]                          `json:"aiWorkflows"`
}

// gqlNodes is a connection read for its first page alone. The nodes are
// pointers because the schema lets each be null, which is how GitLab answers
// one the credential may not read.
type gqlNodes[N any] struct {
	Nodes []*N `json:"nodes"`
}

type gqlArchivalInformation struct {
	AboutToBeArchived      bool   `json:"aboutToBeArchived"`
	ExpectedToBeArchivedOn string `json:"expectedToBeArchivedOn"`
}

type gqlRepresentationInformation struct {
	ResolvedInCommitSHA string `json:"resolvedInCommitSha"`
}

type gqlTrackedRef struct {
	ID        string `json:"id"`
	Name      string `json:"name"`
	RefType   string `json:"refType"`
	State     string `json:"state"`
	IsDefault bool   `json:"isDefault"`
	TrackedAt string `json:"trackedAt"`
}

type gqlASCPComponent struct {
	ID           string `json:"id"`
	Title        string `json:"title"`
	SubDirectory string `json:"subDirectory"`
	Description  string `json:"description"`
}

// gqlPipeline reads a pipeline a vulnerability was detected in. GitLab types
// its iid as String.
type gqlPipeline struct {
	ID     string `json:"id"`
	IID    string `json:"iid"`
	Status string `json:"status"`
	Ref    string `json:"ref"`
	SHA    string `json:"sha"`
}

type gqlStateTransition struct {
	FromState       string                       `json:"fromState"`
	ToState         string                       `json:"toState"`
	CreatedAt       string                       `json:"createdAt"`
	Comment         string                       `json:"comment"`
	DismissalReason string                       `json:"dismissalReason"`
	Author          *toolutil.GraphQLUserCoreRef `json:"author"`
}

type gqlFlag struct {
	ID              string   `json:"id"`
	Status          string   `json:"status"`
	Origin          string   `json:"origin"`
	ConfidenceScore *float64 `json:"confidenceScore"`
	Description     string   `json:"description"`
	CreatedAt       string   `json:"createdAt"`
	UpdatedAt       string   `json:"updatedAt"`
}

type gqlAIWorkflow struct {
	WorkflowName string          `json:"workflowName"`
	Workflow     *gqlDuoWorkflow `json:"workflow"`
}

type gqlDuoWorkflow struct {
	ID          string `json:"id"`
	HumanStatus string `json:"humanStatus"`
	WebURL      string `json:"webUrl"`
}

// gqlListedNode is a vulnerability a list answers, and gqlReadNode the one the
// get does.
type gqlListedNode struct {
	gqlVulnerabilityNode
	gqlOptionalFields
}

type gqlReadNode struct {
	gqlListedNode
	ExternalIssueLinks *gqlNodes[gqlExternalIssueLink] `json:"externalIssueLinks"`
	Dependencies       *gqlNodes[gqlDependency]        `json:"dependencies"`
}

type gqlExternalIssueLink struct {
	ID            string            `json:"id"`
	LinkType      string            `json:"linkType"`
	ExternalIssue *gqlExternalIssue `json:"externalIssue"`
}

type gqlExternalIssue struct {
	Title             string `json:"title"`
	RelativeReference string `json:"relativeReference"`
	Status            string `json:"status"`
	ExternalTracker   string `json:"externalTracker"`
	WebURL            string `json:"webUrl"`
	CreatedAt         string `json:"createdAt"`
	UpdatedAt         string `json:"updatedAt"`
}

type gqlDependency struct {
	ID       string                 `json:"id"`
	Name     string                 `json:"name"`
	Version  string                 `json:"version"`
	Packager string                 `json:"packager"`
	Location *gqlDependencyLocation `json:"location"`
}

type gqlDependencyLocation struct {
	Path     string `json:"path"`
	BlobPath string `json:"blobPath"`
}

// OptionalItem holds the fields a caller asked for in include. Each is absent
// when it was not asked for and when GitLab has no value for it.
type OptionalItem struct {
	DueDate                   string                                         `json:"due_date,omitempty"`
	CustomRiskScore           *float64                                       `json:"custom_risk_score,omitempty"`
	Malware                   *bool                                          `json:"malware,omitempty"`
	Reachability              string                                         `json:"reachability,omitempty"`
	Unverified                *bool                                          `json:"unverified,omitempty"`
	ValidityDisplayState      string                                         `json:"validity_display_state,omitempty"`
	PolicyViolations          string                                         `json:"policy_violations,omitempty"`
	PolicyAutoDismissed       *bool                                          `json:"policy_auto_dismissed,omitempty"`
	AIExplanationAvailable    *bool                                          `json:"ai_explanation_available,omitempty"`
	AIResolution              *toolutil.AIResolutionOutput                   `json:"ai_resolution,omitempty"`
	ArchivalInformation       *ArchivalInformationItem                       `json:"archival_information,omitempty"`
	RepresentationInformation *RepresentationInformationItem                 `json:"representation_information,omitempty"`
	TrackedRef                *TrackedRefItem                                `json:"tracked_ref,omitempty"`
	ASCPComponent             *ASCPComponentItem                             `json:"ascp_component,omitempty"`
	InitialDetectedPipeline   *PipelineItem                                  `json:"initial_detected_pipeline,omitempty"`
	LatestDetectedPipeline    *PipelineItem                                  `json:"latest_detected_pipeline,omitempty"`
	StateTransitions          []StateTransitionItem                          `json:"state_transitions,omitempty"`
	SeverityOverrides         []toolutil.VulnerabilitySeverityOverrideOutput `json:"severity_overrides,omitempty"`
	MergeRequests             []ReferenceItem                                `json:"merge_requests,omitempty"`
	Flags                     []FlagItem                                     `json:"flags,omitempty"`
	AIWorkflows               []AIWorkflowItem                               `json:"ai_workflows,omitempty"`
}

// Item is a vulnerability a list answers: what is always read, and what the
// caller asked for besides.
type Item struct {
	BaseItem
	OptionalItem
}

// DetailItem is the vulnerability the get answers, which can carry two
// collections no list reads.
type DetailItem struct {
	Item
	ExternalIssueLinks []ExternalIssueLinkItem `json:"external_issue_links,omitempty"`
	Dependencies       []DependencyItem        `json:"dependencies,omitempty"`
}

// ArchivalInformationItem says whether GitLab is about to archive the
// vulnerability, and when.
type ArchivalInformationItem struct {
	AboutToBeArchived      bool   `json:"about_to_be_archived"`
	ExpectedToBeArchivedOn string `json:"expected_to_be_archived_on,omitempty"`
}

// RepresentationInformationItem names the commit GitLab found the
// vulnerability resolved in.
type RepresentationInformationItem struct {
	ResolvedInCommitSHA string `json:"resolved_in_commit_sha,omitempty"`
}

// TrackedRefItem is the branch or tag the vulnerability was detected on, for a
// project that tracks more than its default branch.
type TrackedRefItem struct {
	ID        string `json:"id"`
	Name      string `json:"name"`
	RefType   string `json:"ref_type,omitempty"`
	State     string `json:"state,omitempty"`
	IsDefault bool   `json:"is_default"`
	TrackedAt string `json:"tracked_at,omitempty"`
}

// ASCPComponentItem is the component of the project's own architecture GitLab
// places the vulnerability in.
type ASCPComponentItem struct {
	ID           string `json:"id"`
	Title        string `json:"title"`
	SubDirectory string `json:"sub_directory,omitempty"`
	Description  string `json:"description,omitempty"`
}

// PipelineItem names a pipeline that detected the vulnerability.
type PipelineItem struct {
	ID     string `json:"id"`
	IID    int64  `json:"iid"`
	Status string `json:"status,omitempty"`
	Ref    string `json:"ref,omitempty"`
	SHA    string `json:"sha,omitempty"`
}

// StateTransitionItem is one change of state in the vulnerability's history.
type StateTransitionItem struct {
	FromState       string                      `json:"from_state"`
	ToState         string                      `json:"to_state"`
	CreatedAt       string                      `json:"created_at,omitempty"`
	Comment         string                      `json:"comment,omitempty"`
	DismissalReason string                      `json:"dismissal_reason,omitempty"`
	Author          *toolutil.UserCoreRefOutput `json:"author,omitempty"`
}

// FlagItem is one judgment that the vulnerability is or is not a false
// positive, with who or what made it.
type FlagItem struct {
	ID              string   `json:"id"`
	Status          string   `json:"status,omitempty"`
	Origin          string   `json:"origin,omitempty"`
	ConfidenceScore *float64 `json:"confidence_score,omitempty"`
	Description     string   `json:"description,omitempty"`
	CreatedAt       string   `json:"created_at,omitempty"`
	UpdatedAt       string   `json:"updated_at,omitempty"`
}

// AIWorkflowItem is one GitLab Duo workflow started for the vulnerability. The
// name is what it does, and the rest is absent when the workflow is not one
// the caller may read.
type AIWorkflowItem struct {
	Name   string `json:"name"`
	ID     string `json:"id,omitempty"`
	Status string `json:"status,omitempty"`
	WebURL string `json:"web_url,omitempty"`
}

// ExternalIssueLinkItem is one issue in an external tracker linked to the
// vulnerability.
type ExternalIssueLinkItem struct {
	ID       string             `json:"id"`
	LinkType string             `json:"link_type"`
	Issue    *ExternalIssueItem `json:"issue,omitempty"`
}

// ExternalIssueItem names an issue in an external tracker, Jira for one.
type ExternalIssueItem struct {
	Title     string `json:"title,omitempty"`
	Reference string `json:"reference,omitempty"`
	Status    string `json:"status,omitempty"`
	Tracker   string `json:"tracker,omitempty"`
	WebURL    string `json:"web_url,omitempty"`
	CreatedAt string `json:"created_at,omitempty"`
	UpdatedAt string `json:"updated_at,omitempty"`
}

// DependencyItem is a dependency the vulnerability was found in.
type DependencyItem struct {
	ID       string `json:"id"`
	Name     string `json:"name"`
	Version  string `json:"version,omitempty"`
	Packager string `json:"packager,omitempty"`
	Path     string `json:"path,omitempty"`
	BlobPath string `json:"blob_path,omitempty"`
}

// listedToItem converts a vulnerability of a list.
func listedToItem(n gqlListedNode) Item {
	return Item{BaseItem: nodeToItem(n.gqlVulnerabilityNode), OptionalItem: n.item()}
}

// readToItem converts the vulnerability the get answered.
func readToItem(n gqlReadNode) DetailItem {
	return DetailItem{
		Item:               listedToItem(n.gqlListedNode),
		ExternalIssueLinks: convertNodes(n.ExternalIssueLinks, externalIssueLinkToItem),
		Dependencies:       convertNodes(n.Dependencies, dependencyToItem),
	}
}

// item converts the fields the caller asked for.
func (f gqlOptionalFields) item() OptionalItem {
	return OptionalItem{
		DueDate:                   f.DueDate,
		CustomRiskScore:           f.CustomRiskScore,
		Malware:                   f.Malware,
		Reachability:              f.Reachability,
		Unverified:                f.Unverified,
		ValidityDisplayState:      f.ValidityDisplayState,
		PolicyViolations:          f.PolicyViolations,
		PolicyAutoDismissed:       f.PolicyAutoDismissed,
		AIExplanationAvailable:    f.AIExplanationAvailable,
		AIResolution:              toolutil.NewAIResolutionOutput(f.AIResolutionAvailable, f.AIResolutionEnabled),
		ArchivalInformation:       (*ArchivalInformationItem)(f.ArchivalInformation),
		RepresentationInformation: (*RepresentationInformationItem)(f.RepresentationInformation),
		TrackedRef:                (*TrackedRefItem)(f.TrackedRef),
		ASCPComponent:             (*ASCPComponentItem)(f.ASCPComponent),
		InitialDetectedPipeline:   f.InitialDetectedPipeline.item(),
		LatestDetectedPipeline:    f.LatestDetectedPipeline.item(),
		StateTransitions:          convertNodes(f.StateTransitions, stateTransitionToItem),
		SeverityOverrides:         f.SeverityOverrides.Output(),
		MergeRequests: convertNodes(f.MergeRequests, func(r toolutil.GraphQLVulnerabilityReference) ReferenceItem {
			return *r.Output()
		}),
		Flags:       convertNodes(f.Flags, func(flag gqlFlag) FlagItem { return FlagItem(flag) }),
		AIWorkflows: convertNodes(f.AIWorkflows, aiWorkflowToItem),
	}
}

// nestedEntries is what the account of an answer calls the entries nulled
// counts.
const nestedEntries = "the issue links and the included collections' entries"

// partialAccount is the account of one object GitLab answered, under op: what
// it said it could not resolve beside the object, and with nothing said how
// many of the entries nested in it it answered null. GitLab's own errors come
// first because they are the reason for those nulls, which are not nulls with
// no error then. It is empty for an object answered whole.
func partialAccount(op string, responseErrors []toolutil.GraphQLError, entries string, nulled int) string {
	if said := toolutil.GraphQLTopLevelError(op, responseErrors); said != nil {
		return said.Error()
	}
	return toolutil.GraphQLNullEntries(op, entries, nulled)
}

// nulled counts the entries inside a listed vulnerability GitLab answered
// null, which its item leaves out.
func (n gqlListedNode) nulled() int {
	return n.IssueLinks.Nulled() + n.SeverityOverrides.Nulled() + n.StateTransitions.nulled() +
		n.MergeRequests.nulled() + n.Flags.nulled() + n.AIWorkflows.nulled()
}

// nulled counts the same of the vulnerability the get reads.
func (n gqlReadNode) nulled() int {
	return n.gqlListedNode.nulled() + n.ExternalIssueLinks.nulled() + n.Dependencies.nulled()
}

// nulled counts the nodes of a connection GitLab answered null.
func (c *gqlNodes[N]) nulled() int {
	if c == nil {
		return 0
	}
	return toolutil.NullNodes(c.Nodes)
}

// convertNodes converts the nodes of a connection, leaving out a null one, and
// answers nil for none so the field is left out rather than written as an
// empty list. What it left out is counted by [gqlListedNode.nulled] and
// [gqlReadNode.nulled], and named by the answer's account.
func convertNodes[N, I any](connection *gqlNodes[N], convert func(N) I) []I {
	if connection == nil {
		return nil
	}
	return toolutil.NestedNodes(connection.Nodes, convert)
}

// item converts a pipeline, and answers nil for none.
func (p *gqlPipeline) item() *PipelineItem {
	if p == nil {
		return nil
	}
	return &PipelineItem{ID: p.ID, IID: toolutil.GraphQLNumber(p.IID), Status: p.Status, Ref: p.Ref, SHA: p.SHA}
}

func stateTransitionToItem(t gqlStateTransition) StateTransitionItem {
	return StateTransitionItem{
		FromState:       t.FromState,
		ToState:         t.ToState,
		CreatedAt:       t.CreatedAt,
		Comment:         t.Comment,
		DismissalReason: t.DismissalReason,
		Author:          t.Author.Output(),
	}
}

func aiWorkflowToItem(w gqlAIWorkflow) AIWorkflowItem {
	item := AIWorkflowItem{Name: w.WorkflowName}
	if w.Workflow != nil {
		item.ID, item.Status, item.WebURL = w.Workflow.ID, w.Workflow.HumanStatus, w.Workflow.WebURL
	}
	return item
}

func externalIssueLinkToItem(l gqlExternalIssueLink) ExternalIssueLinkItem {
	item := ExternalIssueLinkItem{ID: l.ID, LinkType: l.LinkType}
	if issue := l.ExternalIssue; issue != nil {
		item.Issue = &ExternalIssueItem{
			Title:     issue.Title,
			Reference: issue.RelativeReference,
			Status:    issue.Status,
			Tracker:   issue.ExternalTracker,
			WebURL:    issue.WebURL,
			CreatedAt: issue.CreatedAt,
			UpdatedAt: issue.UpdatedAt,
		}
	}
	return item
}

func dependencyToItem(d gqlDependency) DependencyItem {
	item := DependencyItem{ID: d.ID, Name: d.Name, Version: d.Version, Packager: d.Packager}
	if d.Location != nil {
		item.Path, item.BlobPath = d.Location.Path, d.Location.BlobPath
	}
	return item
}

// writeIncluded writes what a list was asked to include, which its table has
// no columns for: a section for each vulnerability GitLab answered any of it
// for, naming the vulnerability by the title and the ID its row carries.
func writeIncluded(b *strings.Builder, vulnerabilities []Item) {
	page := toolutil.NewCard(b, "")
	for _, v := range vulnerabilities {
		if reflect.ValueOf(v.OptionalItem).IsZero() {
			continue
		}
		section := page.Section(vulnerabilityHeading(v.Title))
		section.Code("ID", v.ID)
		writeOptionalRows(section, v.OptionalItem)
		writeOptionalCollections(section, DetailItem{Item: v})
	}
}

// writeOptionalRows writes the fields the caller asked for that are one value
// or one object.
func writeOptionalRows(c *toolutil.Card, v OptionalItem) {
	c.Time("Due Date", v.DueDate)
	if v.CustomRiskScore != nil {
		c.Field("Custom Risk Score", strconv.FormatFloat(*v.CustomRiskScore, 'f', -1, 64))
	}
	c.BoolPtr("Malware", v.Malware)
	c.Field("Reachability", v.Reachability)
	c.BoolPtr("Unverified", v.Unverified)
	c.Field("Validity", v.ValidityDisplayState)
	c.Field("Policy Violations", v.PolicyViolations)
	c.BoolPtr("Dismissed By A Policy", v.PolicyAutoDismissed)
	c.BoolPtr("AI Explanation Available", v.AIExplanationAvailable)
	if r := v.AIResolution; r != nil {
		c.BoolPtr("AI Resolution Available", r.Available)
		c.BoolPtr("AI Resolution Enabled", r.Enabled)
	}
	if a := v.ArchivalInformation; a != nil {
		c.Bool("About To Be Archived", a.AboutToBeArchived)
		c.Time("Expected To Be Archived On", a.ExpectedToBeArchivedOn)
	}
	if r := v.RepresentationInformation; r != nil {
		c.Code("Resolved In Commit", r.ResolvedInCommitSHA)
	}
	if r := v.TrackedRef; r != nil {
		ref := c.Sub("Tracked Ref")
		ref.Code("Name", r.Name)
		ref.Field("Type", r.RefType)
		ref.Field("State", r.State)
		ref.Bool("Default", r.IsDefault)
	}
	if a := v.ASCPComponent; a != nil {
		component := c.Sub("Component")
		component.Field("Title", a.Title)
		component.Code("Directory", a.SubDirectory)
		component.Field("Description", a.Description)
	}
	writePipelineRow(c, "First Detected In Pipeline", v.InitialDetectedPipeline)
	writePipelineRow(c, "Last Detected In Pipeline", v.LatestDetectedPipeline)
}

// writePipelineRow names a pipeline by the ID a project's pages show it under,
// with its status and ref.
func writePipelineRow(c *toolutil.Card, label string, p *PipelineItem) {
	if p == nil {
		return
	}
	c.Field(label, fmt.Sprintf("#%d %s on %s", p.IID, p.Status, p.Ref))
}

// writeOptionalCollections writes the collections the caller asked for.
func writeOptionalCollections(c *toolutil.Card, v DetailItem) {
	writeHistory(c, v.OptionalItem)
	writeRelated(c, v)
}

// writeHistory writes what happened to the vulnerability: who moved it, who
// changed its severity and what an AI said of it.
func writeHistory(c *toolutil.Card, v OptionalItem) {
	if len(v.StateTransitions) > 0 {
		table := c.Table("State Transitions", "From", "To", labelBy, labelWhen, "Reason", "Comment")
		for _, t := range v.StateTransitions {
			table.Row(toolutil.EscapeMdTableCell(t.FromState), toolutil.EscapeMdTableCell(t.ToState), t.Author.Cell(),
				toolutil.FormatTime(t.CreatedAt), toolutil.EscapeMdTableCell(t.DismissalReason), toolutil.EscapeMdTableCell(t.Comment))
		}
	}
	toolutil.WriteVulnerabilitySeverityOverrides(c, v.SeverityOverrides)
	if len(v.Flags) > 0 {
		table := c.Table("Flags", labelStatus, "Confidence", "Origin", "Description", labelWhen)
		for _, f := range v.Flags {
			confidence := ""
			if f.ConfidenceScore != nil {
				confidence = strconv.FormatFloat(*f.ConfidenceScore, 'f', -1, 64)
			}
			table.Row(toolutil.EscapeMdTableCell(f.Status), confidence, toolutil.EscapeMdTableCell(f.Origin),
				toolutil.EscapeMdTableCell(f.Description), toolutil.FormatTime(f.CreatedAt))
		}
	}
	if len(v.AIWorkflows) > 0 {
		table := c.Table("AI Workflows", "Workflow", labelStatus)
		for _, w := range v.AIWorkflows {
			table.Row(toolutil.MdTitleLink(w.Name, w.WebURL), toolutil.EscapeMdTableCell(w.Status))
		}
	}
}

// writeRelated writes the merge requests, issues and dependencies tied to the
// vulnerability.
func writeRelated(c *toolutil.Card, v DetailItem) {
	if len(v.MergeRequests) > 0 {
		table := c.Table("Merge Requests", "Merge Request", labelState)
		for i := range v.MergeRequests {
			mr := &v.MergeRequests[i]
			table.Row(toolutil.MdTitleLink(mr.Label("!"), mr.WebURL), toolutil.EscapeMdTableCell(mr.State))
		}
	}
	if len(v.ExternalIssueLinks) > 0 {
		table := c.Table("External Issues", "Issue", labelStatus, "Tracker", labelLinkType)
		for _, link := range v.ExternalIssueLinks {
			issue := ExternalIssueItem{}
			if link.Issue != nil {
				issue = *link.Issue
			}
			table.Row(toolutil.MdTitleLink(strings.TrimSpace(issue.Reference+" "+issue.Title), issue.WebURL), toolutil.EscapeMdTableCell(issue.Status),
				toolutil.EscapeMdTableCell(issue.Tracker), toolutil.EscapeMdTableCell(link.LinkType))
		}
	}
	if len(v.Dependencies) > 0 {
		table := c.Table("Dependencies", "Name", "Version", "Packager", "Path")
		for _, d := range v.Dependencies {
			table.Row(toolutil.EscapeMdTableCell(d.Name), toolutil.EscapeMdTableCell(d.Version), toolutil.EscapeMdTableCell(d.Packager),
				toolutil.EscapeMdTableCell(d.Path))
		}
	}
}
