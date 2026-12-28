// Copyright (c) 2026 José M. Requena Plens
// SPDX-License-Identifier: MIT

package sdk

import (
	"sort"
	"strings"

	"github.com/vektah/gqlparser/v2/ast"
)

// Service declaration categories. The first two mirror the vocabulary
// acceptedMissingMethods already uses one level up, so a reader who knows the
// method table can read this one; the others are service-level only. There
// is no category for a service whose methods are handed on as values: the
// scanner records a method value as reached, so such a service is called.
const (
	// coveredRaw: reached through client.GL().NewRequest + Do rather than the
	// wrapper, for the reason the waits entry that replaces it gives.
	coveredRaw = "COVERED_RAW"
	// coveredGraphQL: the domain is reached over GraphQL (ADR-0006). The
	// decision about whether that is still right lives in graphqlDecisions,
	// per operation.
	coveredGraphQL = "COVERED_GRAPHQL"
	// supersededUpstream: the service wraps an API GitLab has replaced, and we
	// call the replacement's service instead.
	supersededUpstream = "SUPERSEDED_UPSTREAM"
	// unwrappedTracked: genuinely not exposed, with an issue that says so.
	unwrappedTracked = "UNWRAPPED_TRACKED"
	// awaitingSchemaPin: the service reads a GraphQL field the pinned
	// gitlab.com schema does not serve, so a handler over it could not pass
	// the test transport, which validates every document against that pin.
	// awaitingPinFields names the field, and the declaration goes stale the
	// day a re-pin brings it.
	awaitingSchemaPin = "AWAITING_SCHEMA_PIN"
)

// awaitingPinFields names, for each service declared AWAITING_SCHEMA_PIN,
// the GraphQL field as "Type.field" that the pinned gitlab.com schema has to
// serve before an action can be built over the service. Every such
// declaration has an entry here, and no other does. None waits since the pin
// of 2026-12-19, which serves Organization.artifactCentral.
var awaitingPinFields = map[string]string{}

// certificateClusters is the shared reason behind the three cluster services.
// GitLab deprecated the certificate-based Kubernetes integration for the agent
// for Kubernetes and still mounts its three APIs, so the group, instance and
// project wrappers over it are superseded by the same replacement and carry
// the same evidence.
const certificateClusters = "certificate-based cluster integration, marked in client-go 'Deprecated: in GitLab 14.5, to be removed in 19.0'; GitLab 19.5 still mounts the instance, group and project APIs and answers them with 404 unless the certificate_based_clusters ops flag, off by default, is on, or for a group or a project whose namespace was granted the integration (lib/api/project_clusters.rb, app/models/namespace.rb, app/models/clusters/instance.rb, config/feature_flags/ops/certificate_based_clusters.yml); the agent for Kubernetes replaces it, and internal/tools/clusteragents calls ClusterAgents instead"

// declaration adjudicates one client-go service no handler calls.
type declaration struct {
	Category string
	Reason   string
}

// ServiceDeclaration is how the service rule adjudicates a client-go service
// no handler calls: its category (COVERED_GRAPHQL, SUPERSEDED_UPSTREAM,
// UNWRAPPED_TRACKED) and why.
type ServiceDeclaration struct {
	Category string
	Reason   string
}

// DeclaredServices returns the service declarations as a copy a caller may
// keep, keyed by the service's bare name. R-ROUTE reads them to decide
// whether a route no action reaches inherits the decision about the service
// that sends it. The COVERED_RAW ones are not among them: they are derived
// from the waits table, which a reader takes them from with the entry that
// says why.
func DeclaredServices() map[string]ServiceDeclaration {
	out := make(map[string]ServiceDeclaration, len(declaredServices))
	for service, declared := range declaredServices {
		out[service] = ServiceDeclaration(declared)
	}
	return out
}

// declaredServices adjudicates the client-go services no handler calls. Every
// service on the Client struct is either called or listed here; anything else
// is a finding, which is the check that would have caught WorkItemSavedViews on
// the version bump instead of after it.
//
// Keys are bare service names (the interface name without its ServiceInterface
// suffix), NOT Client struct field names. The two differ often enough that
// writing the table against fields invents services: Boards and Avatar are
// fields over IssueBoards and AvatarRequests, both of which handlers call
// directly, so listing them here as exceptions would describe a gap that does
// not exist.
var declaredServices = map[string]declaration{
	// COVERED_RAW is not declared here: a service a raw request stands in
	// for whole is replaced by an entry of the waits table, which holds the
	// workaround to the pinned SDK, and withCoveredRawServices declares it
	// from there.

	// COVERED_GRAPHQL — see graphqlDecisions for the per-operation decision.
	"EpicIssues": {coveredGraphQL, "internal/tools/epicissues drives the work-item hierarchy widget over GraphQL. The interface itself is documented upstream as 'Will be removed in v5 of the API, use Work Items API instead'"},

	// SUPERSEDED_UPSTREAM
	"GeoNodes":         {supersededUpstream, "upstream marks it 'Deprecated: will be removed in v5 of the API, use Geo Sites API instead'; internal/tools/geo calls GeoSites for all eight operations"},
	"GroupClusters":    {supersededUpstream, certificateClusters},
	"InstanceClusters": {supersededUpstream, certificateClusters},
	"ProjectClusters":  {supersededUpstream, certificateClusters},
	"Version":          {supersededUpstream, "GET /version is 'deprecated in 15.5. We recommend you instead use the Metadata API' (lib/api/metadata.rb), which serves the same Entities::Metadata on GET /metadata; client-go's Version struct decodes two of its four keys and Metadata all of them. internal/tools/health and internal/tools/metadata call Metadata.GetMetadata instead. The decision covers the tool surface: outside it, internal/gitlab's Client.Ping, which only the e2e harness calls, still reads the version through Version.GetVersion, and the startup probe and the edition detection read /api/v4/version with requests of their own"},

	// UNWRAPPED_TRACKED: none today. GroupApplications and
	// GroupPlaceholderReassignments were declared here until the
	// group.application_* and group.placeholder_reassignment_* actions called
	// them (issue 1605).

	// AWAITING_SCHEMA_PIN: none today. ArtifactCentral was declared here from
	// client-go v3.66.0 until the pin of 2026-12-19 brought its field and
	// group.organization_artifact_central_get called it.
}

// staleAwaitingPinDeclarations lists the AWAITING_SCHEMA_PIN declarations
// whose field the pinned gitlab.com schema now serves, the ones without a
// field to wait for, and the fields that wait for no such declaration.
// served answers whether the pin holds a field given as "Type.field".
func staleAwaitingPinDeclarations(declaredBy map[string]declaration, fields map[string]string, served func(string) bool) []string {
	var stale []string
	for name, declared := range declaredBy {
		if declared.Category != awaitingSchemaPin {
			continue
		}
		field, ok := fields[name]
		if !ok {
			stale = append(stale, staleService(name, "declared AWAITING_SCHEMA_PIN with no field to wait for"))
			continue
		}
		if served(field) {
			stale = append(stale, staleService(name, "the pinned gitlab.com schema now serves "+field))
		}
	}
	for name := range fields {
		if declaredBy[name].Category != awaitingSchemaPin {
			stale = append(stale, staleService(name, "waits for a field and is not declared AWAITING_SCHEMA_PIN"))
		}
	}
	sort.Strings(stale)
	return stale
}

// staleService words one stale service declaration the way the scope's
// findings name it: the service, then why its declaration no longer holds.
func staleService(name, reason string) string {
	return "service " + name + " (" + reason + ")"
}

// schemaServes returns whether a schema declares the field given as
// "Type.field", the question staleAwaitingPinDeclarations asks of the pinned
// gitlab.com schema.
func schemaServes(schema *ast.Schema) func(string) bool {
	return func(field string) bool {
		typeName, fieldName, ok := strings.Cut(field, ".")
		if !ok {
			return false
		}
		definition := schema.Types[typeName]
		return definition != nil && definition.Fields.ForName(fieldName) != nil
	}
}

// GraphQL operation decisions.
const (
	// decisionKeep: raw GraphQL stays, and the reason says why the wrapper's
	// existence does not retire the exemption.
	decisionKeep = "KEEP"
	// decisionMigrate: the wrapper covers the call and the operation should
	// move to it; the reason names where that is tracked.
	decisionMigrate = "MIGRATE"
)

// decision adjudicates one raw-GraphQL operation whose domain now has a
// client-go service wrapper.
type decision struct {
	Decision string
	Reason   string
	// Replaces names the client-go methods a KEEP operation reads in place
	// of, keyed "Service.Method" as acceptedMissingMethods keys them: a
	// method of a service the handlers call, which none of them calls
	// because this operation answers what it would. The service is the one
	// the operation's package resolves to, the one it is adjudicated
	// against, since an operation reads in place of that service's methods
	// and of no other's. R-ACTION adjudicates each one COVERED_GRAPHQL from
	// here ([CoveredGraphQLMethods]), so the reason is written once, beside
	// the operation it is about, and the method goes back to R-ACTION's list
	// the day the decision retires. A method of a service no handler calls
	// is answered by that service's declaration and is not named here.
	Replaces []string
}

// graphqlServiceAliases maps a tool package to the client-go service covering
// its domain where the two spellings differ. Without it the rule only sees the
// cases whose package name happens to equal the service name, which is how a
// domain as central as vulnerabilities would go unexamined.
//
// Deliberately absent: epicnotes, epicdiscussions and epicworkitems. Their
// GraphQL handlers do have SDK counterparts on Notes and Discussions, but
// those are per-METHOD gaps on services other packages call, and they are
// already adjudicated as COVERED_GRAPHQL in acceptedMissingMethods one level
// up. Aliasing them here would restate an existing decision in a second table,
// and two tables that can disagree about the same fact are worse than one.
var graphqlServiceAliases = map[string]string{
	"vulnerabilities": "ProjectVulnerabilities",
}

// graphqlDecisions adjudicates the raw-GraphQL operations whose domain has a
// client-go service, keyed "<package>.<function>". ADR-0006 admits raw
// GraphQL.Do() for domains WITHOUT a wrapper, so the wrapper appearing later is
// what retires the exemption. Nothing checked for that, which made the
// exemption permanent in practice; this table is where it stops being.
//
// The unit is the operation, not the package: several packages use GraphQL for
// one operation and the SDK for the rest, and a package-level verdict would be
// mostly noise.
var graphqlDecisions = map[string]decision{
	// KEEP — the wrapper exists but wraps an API upstream has deprecated in
	// favor of the very GraphQL these handlers call, so migrating would move
	// us onto the path GitLab is removing.
	"epicissues.List":             {Decision: decisionKeep, Reason: "EpicIssues is documented upstream as 'Will be removed in v5 of the API, use Work Items API instead'; the handler reads the work-item hierarchy widget, which is that replacement"},
	"epicissues.Assign":           {Decision: decisionKeep, Reason: "EpicIssues.AssignEpicIssue drives the epic REST API being removed; the handler uses the workItemUpdate hierarchy mutation instead"},
	"epicissues.Remove":           {Decision: decisionKeep, Reason: "EpicIssues.RemoveEpicIssue drives the epic REST API being removed; the handler uses the workItemUpdate hierarchy mutation instead"},
	"epicissues.UpdateOrder":      {Decision: decisionKeep, Reason: "EpicIssues.UpdateEpicIssueAssignment drives the epic REST API being removed; child ordering is a work-item hierarchy mutation"},
	"epicissues.checkChildOfEpic": {Decision: decisionKeep, Reason: "the guard Remove and UpdateOrder run before they write reads the item's parent from the work-item hierarchy widget; EpicIssues has no read of the epic one issue sits in, and its list is the REST API being removed"},

	"vulnerabilities.List": {
		Decision: decisionKeep,
		Reason:   "ProjectVulnerabilities is documented upstream as 'Deprecated: use GraphQL Query.vulnerabilities instead', which is precisely what this handler does; vulnerability.create_from_finding calls the service's CreateVulnerability, which has no GraphQL twin",
		Replaces: []string{"ProjectVulnerabilities.ListProjectVulnerabilities"},
	},
	"vulnerabilities.Get":                      {Decision: decisionKeep, Reason: "same deprecation; the wrapper has no single-vulnerability read at all, only ListProjectVulnerabilities and CreateVulnerability"},
	"vulnerabilities.SeverityCount":            {Decision: decisionKeep, Reason: "severity counts are a GraphQL aggregate (vulnerabilitySeveritiesCount) with no REST or wrapper equivalent"},
	"vulnerabilities.GroupList":                {Decision: decisionKeep, Reason: "a group's vulnerabilities are GraphQL only: the wrapper lists one project's and GitLab mounts no REST route that lists a group's"},
	"vulnerabilities.InstanceList":             {Decision: decisionKeep, Reason: "the vulnerabilities of the instance Security Dashboard are the GraphQL Query.vulnerabilities, with no REST route and nothing in the wrapper"},
	"vulnerabilities.GroupSeverityCount":       {Decision: decisionKeep, Reason: "the same aggregate as SeverityCount, asked of a group, with no REST or wrapper equivalent"},
	"vulnerabilities.InstanceSeverityCount":    {Decision: decisionKeep, Reason: "the same aggregate as SeverityCount, asked of the instance Security Dashboard, with no REST or wrapper equivalent"},
	"vulnerabilities.PipelineSecuritySummary":  {Decision: decisionKeep, Reason: "the pipeline security report summary is GraphQL-only; the wrapper exposes nothing pipeline-scoped"},
	"vulnerabilities.runVulnerabilityMutation": {Decision: decisionKeep, Reason: "dismiss/confirm/resolve/revert are GraphQL mutations; the wrapper exposes only CreateVulnerability"},

	// KEEP: the wrapper leaves out half of a state. TerraformStates.List sends
	// a document that takes neither first nor after, and GitLab caps the
	// connection at 100 nodes, so a project holding more states read as holding
	// 100 (issue 1341). ListWithOptions, which v3.72.0 added and deprecates
	// List for, pages. Neither selects the count of the states, and neither
	// they nor Get select who holds the lock, who and what job wrote a version,
	// or the versions before the latest. The waits entry for
	// terraformstates.getState holds what client-go's structs lack. The list's
	// decision names both lists as the methods it reads in place of, so
	// R-ACTION does not list either as an action to write.
	"terraformstates.listPage": {
		Decision: decisionKeep,
		Reason:   "neither TerraformStates.List nor ListWithOptions, which pages since v3.72.0, selects the count of the states, the user holding a lock, the author and job of a version or the protection flag, and List takes no first or after, so it reads a project with more than 100 states as holding 100; the handler's paged document does all of it, and retires when client-go's ListWithOptions selects them",
		Replaces: []string{"TerraformStates.List", "TerraformStates.ListWithOptions"},
	},
	"terraformstates.getState": {
		Decision: decisionKeep,
		Reason:   "TerraformStates.Get selects neither the user holding a lock, the author and job of a version, the protection flag nor a state's earlier versions; the handler's document selects them, and retires when client-go's Get does. The delete still calls Get to read the lock it refuses under",
	},

	// KEEP: the wrapper's list takes no search, sort or subscribed filter, and
	// neither read selects the author, the last change, the share URL or the
	// filter warnings. The waits entry for workitemsavedviews.readSavedViews
	// names each, and the handlers go back to the wrapper when it has them.
	"workitemsavedviews.readSavedViews": {
		Decision: decisionKeep,
		Reason:   "ListWorkItemSavedViewsOptions carries the four paging arguments alone, and WorkItemSavedView has no author, updatedAt, shareUrl or filterWarnings; the handler's two documents take search, sort and subscribedOnly and select the four, and retire when client-go does both",
		Replaces: []string{"WorkItemSavedViews.ListWorkItemSavedViews", "WorkItemSavedViews.GetWorkItemSavedView"},
	},

	// KEEP: the wrapper's status read selects a profile's id, name and type,
	// and its attach takes no mode.
	"securityscanprofiles.readStatuses": {
		Decision: decisionKeep,
		Reason:   "ListProjectScanProfileStatuses selects the status and the profile's id, name and type; the handler's documents select the build, the last scan and the two run counters of the status and the profile's description, triggers, settings and project count, and retire when client-go selects them",
		Replaces: []string{"SecurityScanProfiles.ListProjectScanProfileStatuses"},
	},
	"securityscanprofiles.attachWithMode": {
		Decision: decisionKeep,
		Reason:   "AttachSecurityScanProfileOptions has no mode, the argument GitLab 19.6 added to securityScanProfileAttach; an attach that sets one sends this document, an attach that does not still calls AttachSecurityScanProfile, and it retires when client-go takes the mode",
	},

	// KEEP: the wrapper has no method for this one operation. Every other work
	// item action goes through WorkItems; the change of type is a mutation of
	// its own, and it retires when client-go models workItemConvert.
	"workitems.Convert": {Decision: decisionKeep, Reason: "GitLab changes a work item's type with the workItemConvert mutation alone, and WorkItems wraps no method for it: UpdateWorkItemOptions carries no type, since WorkItemUpdateInput takes none"},

	// KEEP: client-go's Orbit service wraps the REST routes GitLab.com removed
	// on 2026-10-27 and -28 (gitlab-org/gitlab!265633, !264745, !265998 and
	// !266009), and GitLab answers each of these through GraphQL instead, which
	// the service has no method for. Its Query and QueryRaw, the one route
	// still served, are what orbit.Query calls. These replace no method here: acceptedMissingMethods answers the Orbit methods
	// as SUPERSEDED_UPSTREAM, the decision R-ROUTE carries onto the removed
	// routes, and R-ACTION refuses a method two tables answer.
	"orbit.Status":                 {Decision: decisionKeep, Reason: orbitRoutesRemoved},
	"orbit.schemaPage":             {Decision: decisionKeep, Reason: orbitRoutesRemoved},
	"orbit.graphStatusByPath":      {Decision: decisionKeep, Reason: orbitRoutesRemoved},
	"orbit.graphStatusByGroupID":   {Decision: decisionKeep, Reason: orbitRoutesRemoved},
	"orbit.graphStatusByProjectID": {Decision: decisionKeep, Reason: orbitRoutesRemoved},
	// KEEP: the query templates GitLab.com serves through GraphQL alone since
	// gitlab-org/gitlab!265633 removed GET /orbit/query/templates on
	// 2026-10-27, a route client-go never had a method for either.
	"orbit.QueryTemplates": {Decision: decisionKeep, Reason: "GitLab.com serves the Orbit query templates as Query.orbit.queryTemplates since gitlab-org/gitlab!265633 removed GET /orbit/query/templates (2026-10-27); client-go's Orbit service had no method for that route and has none for the field"},
	// KEEP: the Orbit mutations GitLab serves through GraphQL alone. client-go's
	// Orbit service has no method for any of them, and neither did the REST API.
	"orbit.Update":             {Decision: decisionKeep, Reason: orbitMutationsGraphQLOnly},
	"orbit.StartTrial":         {Decision: decisionKeep, Reason: orbitMutationsGraphQLOnly},
	"orbit.InstanceStartTrial": {Decision: decisionKeep, Reason: orbitMutationsGraphQLOnly},
	"orbit.ExcludeGroup":       {Decision: decisionKeep, Reason: orbitMutationsGraphQLOnly},
	"orbit.UnexcludeGroup":     {Decision: decisionKeep, Reason: orbitMutationsGraphQLOnly},
	"orbit.UpdateSettings":     {Decision: decisionKeep, Reason: orbitMutationsGraphQLOnly},
	// KEEP: client-go's AuditEvents service reads audit events over REST and has
	// no method for where they are streamed.
	"auditevents.groupStreamPage":      {Decision: decisionKeep, Reason: auditStreamsGraphQLOnly},
	"auditevents.instanceStreamPage":   {Decision: decisionKeep, Reason: auditStreamsGraphQLOnly},
	"auditevents.StreamCreateGroup":    {Decision: decisionKeep, Reason: auditStreamsGraphQLOnly},
	"auditevents.StreamCreateInstance": {Decision: decisionKeep, Reason: auditStreamsGraphQLOnly},
	"auditevents.StreamUpdateGroup":    {Decision: decisionKeep, Reason: auditStreamsGraphQLOnly},
	"auditevents.StreamUpdateInstance": {Decision: decisionKeep, Reason: auditStreamsGraphQLOnly},
	"auditevents.StreamDeleteGroup":    {Decision: decisionKeep, Reason: auditStreamsGraphQLOnly},
	"auditevents.StreamDeleteInstance": {Decision: decisionKeep, Reason: auditStreamsGraphQLOnly},

	"auditevents.StreamEventAllowAddGroup":            {Decision: decisionKeep, Reason: auditStreamsGraphQLOnly},
	"auditevents.StreamEventAllowAddInstance":         {Decision: decisionKeep, Reason: auditStreamsGraphQLOnly},
	"auditevents.StreamEventAllowRemoveGroup":         {Decision: decisionKeep, Reason: auditStreamsGraphQLOnly},
	"auditevents.StreamEventAllowRemoveInstance":      {Decision: decisionKeep, Reason: auditStreamsGraphQLOnly},
	"auditevents.StreamEventDenyAddGroup":             {Decision: decisionKeep, Reason: auditStreamsGraphQLOnly},
	"auditevents.StreamEventDenyAddInstance":          {Decision: decisionKeep, Reason: auditStreamsGraphQLOnly},
	"auditevents.StreamEventDenyRemoveGroup":          {Decision: decisionKeep, Reason: auditStreamsGraphQLOnly},
	"auditevents.StreamEventDenyRemoveInstance":       {Decision: decisionKeep, Reason: auditStreamsGraphQLOnly},
	"auditevents.StreamNamespaceFilterCreateGroup":    {Decision: decisionKeep, Reason: auditStreamsGraphQLOnly},
	"auditevents.StreamNamespaceFilterCreateInstance": {Decision: decisionKeep, Reason: auditStreamsGraphQLOnly},
	"auditevents.StreamNamespaceFilterDeleteGroup":    {Decision: decisionKeep, Reason: auditStreamsGraphQLOnly},
	"auditevents.StreamNamespaceFilterDeleteInstance": {Decision: decisionKeep, Reason: auditStreamsGraphQLOnly},
	"auditevents.DefinitionList":                      {Decision: decisionKeep, Reason: auditStreamsGraphQLOnly},
}

// auditStreamsGraphQLOnly is the shared reason behind the audit event
// streaming operations, which GitLab serves through GraphQL alone.
const auditStreamsGraphQLOnly = "GitLab serves the audit event streaming destinations of a group and of the instance, their filters and the event types those take through GraphQL alone, with no REST route, and client-go's AuditEvents service, whose six methods list and read audit events, has none for them; it retires when client-go wraps them"

// orbitMutationsGraphQLOnly is the shared reason behind the Orbit mutations,
// which GitLab serves through GraphQL alone.
const orbitMutationsGraphQLOnly = "GitLab serves the Orbit switch, trial and excluded-group writes and the user Orbit settings through GraphQL (Mutation.orbitUpdate, orbitStartTrial, orbitInstanceStartTrial, orbitExcludedGroupCreate, orbitExcludedGroupDestroy and userPreferencesUpdate); client-go's Orbit service has no method for any of them, and GitLab's REST API never had one"

// orbitRoutesRemoved is the shared reason behind the Orbit GraphQL operations.
const orbitRoutesRemoved = "client-go's Orbit.GetStatus, GetSchema and GetGraphStatus send GET /orbit/status, /orbit/schema and /orbit/graph_status, which GitLab.com answers 404 since gitlab-org/gitlab!265633 and !264745 removed them (2026-10-27 and -28); GitLab answers the same through GraphQL (Query.orbit.serviceStatus, Query.orbit.schema, Group.orbit and Project.orbit), which the service has no method for"

// optionStructDeclarations answers the option structs nothing fills, keyed by
// the struct's client-go name, and the fields a copy leaves out on purpose,
// keyed by [copyKey]. Every struct a request a handler sends carries is
// otherwise held to an input: paired with one by the field diff, converted
// from a held struct, or copied from one field by field.
var optionStructDeclarations = map[string]optionStructDeclaration{
	"UpdateSettingsOptions":         {categoryMapInput, "internal/tools/settings.Update decodes the input's settings map into it (json.Unmarshal), writes into the body the nulls it leaves out for the settings null clears, sends beside it the keys its table lists that the struct does not model, and refuses any other null, every other key and any PUT /application/settings does not declare; TestModeledSettingKeys_ReadTheOptionsStructRatherThanAList and TestUndeclaredSettingKeys_AreTheModeledKeysTheUpdateRouteDoesNotDeclare hold those keys to the struct's json tags"},
	"ListActiveIntegrationsOptions": {categorySDKModelsUnused, "it embeds gl.ListOptions and nothing else, and GET /groups/:id/integrations declares id alone (gitlab-api-live.json, 19.6.1-ee): GitLab answers the whole list unpaged, so internal/tools/integrations.ListGroupIntegrations sends nil"},
	"GroupAccessLevel":              {categoryScalarList, "DefaultBranchProtectionDefaultsOptions takes allowed_to_push and allowed_to_merge as lists of {access_level}, and groups.BranchProtectionDefaultsInput offers each as []int, one access level per element, which groups.accessLevelOptions turns into one struct each"},
	"LineRange":                     {categoryBodyEdit, commitLineRangeEdited},
	"LinePosition":                  {categoryBodyEdit, commitLineRangeEdited},
}

// commitLineRangeEdited is the shared reason behind the two structs of a
// commit discussion's line range.
const commitLineRangeEdited = "commitdiscussions.lineRangeEdit writes the line range of a commit discussion's position from LineRangeOptions and LinePositionOptions, since these two send what the caller left out as null, 0 or an empty text; the wait on commitdiscussions.Create says what client-go has to change"
