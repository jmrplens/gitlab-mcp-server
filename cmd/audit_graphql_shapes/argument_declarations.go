// Copyright (c) 2026 José M. Requena Plens
// SPDX-License-Identifier: MIT

// The arguments GitLab takes that a document of this server, or of client-go,
// leaves out on purpose.

package main

// Categories only the argument tables use. The rest are the sent table's,
// wherever one says the same thing of an argument.
const (
	// categoryNarrowsNothing is an argument that would hand back a part of what
	// the document already asks for by name, or would say again what another
	// argument it passes says, so passing it changes no answer.
	categoryNarrowsNothing = "narrows-nothing-here"
	// categoryOtherWrite is a field of a mutation's input that changes
	// something this action does not change, which another action does.
	categoryOtherWrite = "another-actions-write"
)

// argumentDeclaration answers an argument the schema offers and no document of
// the package passes. It meets the bar the sent table sets: evidence a
// reviewer can check, and a declaration that answers nothing is stale.
type argumentDeclaration struct {
	// Package is the import path of the package that sends the document, or
	// the client-go service.
	Package string
	// SchemaType is the object the field is on or the input object, or "*" for
	// every argument the package leaves out.
	SchemaType string
	// Field is the field that takes the argument, empty for an input object.
	Field string
	// Argument is the argument's name, or "*" for every one of the field.
	Argument string
	Category string
	Reason   string
}

// key names the declaration in a report, the way a gap is placed.
func (d argumentDeclaration) key() string {
	return d.Package + " " + argumentGap{SchemaType: d.SchemaType, Field: d.Field, Argument: d.Argument}.place()
}

// covers reports whether the declaration answers a gap.
func (d argumentDeclaration) covers(gap argumentGap) bool {
	if d.Package != gap.Package {
		return false
	}
	if d.SchemaType == declaredSegment {
		return true
	}
	return d.SchemaType == gap.SchemaType && d.Field == gap.Field &&
		(d.Argument == declaredSegment || d.Argument == gap.Argument)
}

// classifyArguments attaches the declaration answering each gap and names the
// declarations that answered none.
func classifyArguments(declarations []argumentDeclaration, found []argumentGap) (classified []argumentGap, unused []string) {
	return classifyAgainst(declarations, found, func(declaration argumentDeclaration, gap argumentGap) (argumentGap, bool) {
		if !declaration.covers(gap) {
			return gap, false
		}
		gap.Category, gap.Reason = declaration.Category, declaration.Reason
		return gap, true
	})
}

// declaredArguments is the committed answer to every argument this server's
// own documents leave out.
//
// It is a function, as the tables beside it are, because the mutation tool
// cannot see a package-level initializer.
func declaredArguments() []argumentDeclaration {
	const (
		widgetsReason = "WorkItem.widgets(onlyTypes, exceptTypes) keeps some of a work item's widgets. The document names " +
			"the widget it reads in an inline fragment, so every other one is answered as an object with no field, and " +
			"the argument would change no value the handler decodes."
		epicFieldsReason = "The mutation puts a work item under an epic, takes it out or reorders it, through the hierarchy " +
			"widget it passes. The input's other fields change the item itself (its title, dates, labels, assignees), " +
			"which group.epic_update, issue.update and issue.work_item_update change."
	)
	// Written whole, as the epic packages are, so the mutation tool reads it.
	const epicIssuesPkg = "github.com/jmrplens/gitlab-mcp-server/v3/internal/tools/epicissues"
	return append(append(securityArgumentDeclarations(), complianceArgumentDeclarations()...), []argumentDeclaration{
		{
			Package: gitlabClientDir, SchemaType: "Query", Field: "groups", Argument: declaredSegment, Category: categoryLookup,
			Reason: "The tier probe reads the groups the credential belongs to, the ones it owns first, to learn which " +
				"license serves it. It filters by nothing else because what it hands on is the tier and no group.",
		},
		{
			Package: promptsPackage, SchemaType: "Query", Field: "issues", Argument: declaredSegment, Category: categoryNotThisResponse,
			Reason: "The my_issues prompt answers the open issues assigned to one user, whom assigneeUsernames names. A prompt " +
				"takes the few arguments a person types, and issue.list_all has GitLab's other filters.",
		},
		{
			Package: branchRulesPackage, SchemaType: "Project", Field: "branchRules", Argument: "buildMissing", Category: categoryAffordance,
			Reason: "buildMissing adds the rule for all protected branches when the project has never saved it " +
				"(ee/app/graphql/ee/resolvers/projects/branch_rules_resolver.rb), so the settings page can draw it. An " +
				"unsaved rule has no ID and applies nothing, and a caller would read it as a rule in force.",
		},
		{Package: epicDiscussionsPkg, SchemaType: "WorkItem", Field: "widgets", Argument: declaredSegment, Category: categoryNarrowsNothing, Reason: widgetsReason},
		{Package: epicNotesPkg, SchemaType: "WorkItem", Field: "widgets", Argument: declaredSegment, Category: categoryNarrowsNothing, Reason: widgetsReason},
		{Package: epicIssuesPkg, SchemaType: "WorkItem", Field: "widgets", Argument: declaredSegment, Category: categoryNarrowsNothing, Reason: widgetsReason},
		{Package: epicIssuesPkg, SchemaType: "WorkItemUpdateInput", Argument: declaredSegment, Category: categoryOtherWrite, Reason: epicFieldsReason},
		{
			Package: orbitPackage, SchemaType: "Query", Field: "groups", Argument: declaredSegment, Category: categoryLookup,
			Reason: "orbit.graph_status finds the one group a caller names by its ID, which ids passes. The other filters " +
				"search the groups of an instance, which group.list does.",
		},
		{
			Package: orbitPackage, SchemaType: "Query", Field: "projects", Argument: declaredSegment, Category: categoryLookup,
			Reason: "orbit.graph_status finds the one project a caller names by its ID, which ids passes. The other filters " +
				"search the projects of an instance, which project.list does.",
		},
		{
			Package: orbitPackage, SchemaType: "UserPreferencesUpdateInput", Argument: declaredSegment, Category: categoryOtherWrite,
			Reason: "orbit.update_settings passes the two fields that are Orbit's, orbitSettings and " +
				"knowledgeGraphGoverningNamespaceId. The rest are the user's preferences for GitLab's web pages: sort orders, " +
				"layouts, the first day of the week, the default namespace of GitLab Duo.",
		},
		{
			Package: terraformStatesPackage, SchemaType: "TerraformStateConnection", Field: "count", Argument: "limit", Category: categoryNarrowsNothing,
			Reason: "limit stops GitLab counting at a number and answers that number plus one. The list publishes count as " +
				"the project's total, and a capped figure would be read as it.",
		},
		{
			Package: toolutilDir, SchemaType: "CreateNoteInput", Argument: "mergeRequestDiffHeadSha", Category: categoryNeverSentHere,
			Reason: "GitLab reads it only for a note on a merge request, to refuse a /merge written for an older head. The " +
				"shared wrapper that sends this mutation writes notes on epics alone.",
		},
	}...)
}

// securityArgumentDeclarations answers what the vulnerability and security
// finding documents leave out. They pass every filter GitLab acts on at the
// place they ask, so each row says what GitLab does with the one it answers,
// read in its 19.7 resolvers.
func securityArgumentDeclarations() []argumentDeclaration {
	const (
		pipelineReason = "GitLab finds the pipeline by id, iid or sha and refuses two of them at once " +
			"(app/graphql/resolvers/ci/project_pipeline_resolver.rb). The document passes the iid, which pipeline.get " +
			"publishes for an ID and pipeline.list for a SHA."
		clusterReason = "Resolvers::VulnerabilitiesResolver declares clusterId and nothing reads it: no finder of GitLab's " +
			"takes a cluster_id, so the list comes back unfiltered. cluster_agent_id filters by the agent that scanned."
		ownProjectReason = "On a project it names the project again: its own ID keeps the list as it is and any other one " +
			"empties it (filter_project_by_own_id in ee/app/finders/security/vulnerability_reads_finder.rb). The group " +
			"and the instance take project_id."
		attributesReason = "GitLab refuses it on anything but a group (validate_security_attributes_filters! in " +
			"ee/app/graphql/resolvers/vulnerability_filterable.rb), and the group's list and count take security_attributes."
		instanceReason = "GitLab does not support it on the instance Security Dashboard: the filter needs advanced " +
			"vulnerability management, which GitLab checks against a project or a group and never grants the dashboard " +
			"(ee/app/graphql/resolvers/vulnerability_filterable.rb). The project and the group take it."
		instanceIdentifierReason = "GitLab refuses it on the instance Security Dashboard by a check of its own " +
			"(validate_identifier_name! in ee/app/graphql/resolvers/vulnerability_filterable.rb), whatever the " +
			"dashboard's features: on a project or a group GitLab also searches identifiers without advanced " +
			"vulnerability management. The project and the group take it."
		instanceImageReason = "GitLab ignores it on the instance Security Dashboard (filter_by_container_image? in " +
			"ee/app/finders/security/vulnerability_reads_finder.rb), so the answer would read as filtered when it is " +
			"not. The project and the group take image."
		dependencyReason = "vulnerability.get reads the dependencies this one vulnerability affects, for a call that names " +
			"them in include, and publishes the name, version and packager of each. The argument keeps or orders some " +
			"of those few."
		dependencyIgnoredReason = "GitLab acts on it only for a project's dependencies, through the advanced finder, and " +
			"strips or ignores it on a vulnerability's (ee/app/graphql/resolvers/sbom/dependencies_resolver.rb)."
	)
	const (
		projectVulnerabilities  = "vulnerabilities"
		severitiesCount         = "vulnerabilitySeveritiesCount"
		securityAttributeFilter = "securityAttributesFilters"
	)
	declarations := []argumentDeclaration{
		{Package: securityFindingsPackage, SchemaType: "Project", Field: "pipeline", Argument: "id", Category: categoryNarrowsNothing, Reason: pipelineReason},
		{Package: securityFindingsPackage, SchemaType: "Project", Field: "pipeline", Argument: "sha", Category: categoryNarrowsNothing, Reason: pipelineReason},
		{Package: vulnerabilitiesPackage, SchemaType: "Project", Field: "pipeline", Argument: "id", Category: categoryNarrowsNothing, Reason: pipelineReason},
		{Package: vulnerabilitiesPackage, SchemaType: "Project", Field: "pipeline", Argument: "sha", Category: categoryNarrowsNothing, Reason: pipelineReason},
		{Package: vulnerabilitiesPackage, SchemaType: "Project", Field: projectVulnerabilities, Argument: "projectId", Category: categoryNarrowsNothing, Reason: ownProjectReason},
		{Package: vulnerabilitiesPackage, SchemaType: "Project", Field: severitiesCount, Argument: "projectId", Category: categoryNarrowsNothing, Reason: ownProjectReason},
		{Package: vulnerabilitiesPackage, SchemaType: "Project", Field: projectVulnerabilities, Argument: securityAttributeFilter, Category: categoryNeverSentHere, Reason: attributesReason},
		{Package: vulnerabilitiesPackage, SchemaType: "Project", Field: severitiesCount, Argument: securityAttributeFilter, Category: categoryNeverSentHere, Reason: attributesReason},
		{
			Package: vulnerabilitiesPackage, SchemaType: "Pipeline", Field: "sha", Argument: "format", Category: categoryNarrowsNothing,
			Reason: "format cuts the SHA to its first eight characters. The pipelines that first and last detected a " +
				"vulnerability publish the whole one, which has the short form in it.",
		},
		{
			Package: vulnerabilitiesPackage, SchemaType: vulnerabilityType, Field: "issueLinks", Argument: "linkType", Category: categoryNarrowsNothing,
			Reason: "It keeps the links of one type. Every issue link is published with its link_type, so a caller has " +
				"each type apart in the one answer.",
		},
		{
			Package: vulnerabilitiesPackage, SchemaType: vulnerabilityType, Field: "dependencies", Argument: "sourceTypes", Category: categoryNotThisResponse,
			Reason: "Left out, GitLab answers what its own dependency list holds: the components dependency and container " +
				"scanning found, and the ones with no source (DEFAULT_SOURCES in ee/app/models/sbom/source.rb). The one " +
				"source it adds is container scanning of a registry.",
		},
	}
	for _, owner := range []string{"Project", "Group", "Query"} {
		declarations = append(declarations, argumentDeclaration{
			Package: vulnerabilitiesPackage, SchemaType: owner, Field: projectVulnerabilities, Argument: "clusterId",
			Category: categoryNarrowsNothing, Reason: clusterReason,
		})
	}
	for _, place := range []struct{ owner, field string }{
		{"Query", projectVulnerabilities},
		{"InstanceSecurityDashboard", severitiesCount},
	} {
		for _, argument := range []string{
			"owaspTopTen2021", "owaspTopTen2025", "reachability", "validityCheck",
			"policyViolations", "policyAutoDismissed", "falsePositive", "malware",
			"dueDateAfter", "dueDateBefore", "dueDateWildcard", "trackedRefIds", "trackedRefsScope",
			"securityBoundary", "authentication", "authorization", "sensitiveData", securityAttributeFilter,
		} {
			declarations = append(declarations, argumentDeclaration{
				Package: vulnerabilitiesPackage, SchemaType: place.owner, Field: place.field, Argument: argument,
				Category: categoryNeverSentHere, Reason: instanceReason,
			})
		}
		declarations = append(declarations, argumentDeclaration{
			Package: vulnerabilitiesPackage, SchemaType: place.owner, Field: place.field, Argument: "identifierName",
			Category: categoryNeverSentHere, Reason: instanceIdentifierReason,
		}, argumentDeclaration{
			Package: vulnerabilitiesPackage, SchemaType: place.owner, Field: place.field, Argument: "image",
			Category: categoryNeverSentHere, Reason: instanceImageReason,
		})
	}
	for _, argument := range []string{
		"sort", "packageManagers", "componentNames", "componentIds", "componentVersions", "notComponentVersions",
		"licenses", "policyViolations",
	} {
		declarations = append(declarations, argumentDeclaration{
			Package: vulnerabilitiesPackage, SchemaType: vulnerabilityType, Field: "dependencies", Argument: argument,
			Category: categoryNarrowsNothing, Reason: dependencyReason,
		})
	}
	for _, argument := range []string{"malware", "trackedRefIds", "trackedRefsScope"} {
		declarations = append(declarations, argumentDeclaration{
			Package: vulnerabilitiesPackage, SchemaType: vulnerabilityType, Field: "dependencies", Argument: argument,
			Category: categoryNeverSentHere, Reason: dependencyIgnoredReason,
		})
	}
	return declarations
}

// declaredSDKArguments is the committed answer to every argument the documents
// client-go builds leave out, at the sends this server reaches.
func declaredSDKArguments() []argumentDeclaration {
	return []argumentDeclaration{
		{
			Package: sdkService("Achievements"), SchemaType: "Query", Field: "user", Argument: "id", Category: categoryNarrowsNothing,
			Reason: "GitLab finds a user by id or by username and refuses both at once. client-go passes the username, which " +
				"achievement.user_list takes and user.get answers for an ID.",
		},
		{
			Package: mergeRequestsService, SchemaType: "MergeRequestReviewerRereviewInput", Argument: "duoCodeReviewLevel", Category: categoryExperiment,
			Reason: "An experiment of GitLab 19.7 that chooses how thorough GitLab Duo's review is, and that GitLab ignores " +
				"for every reviewer but Duo's own user. client-go's method takes the reviewer alone.",
		},
		{
			Package: pipelinesService, SchemaType: "Pipeline", Field: "sha", Argument: "format", Category: categoryNarrowsNothing,
			Reason: "format cuts the SHA to its first eight characters. The list publishes the whole one, which every other " +
				"action takes, and a caller who wants the short form has it in the long one.",
		},
		{
			Package: pipelinesService, SchemaType: "Project", Field: "pipelines", Argument: "ids", Category: categoryPublishedElsewhere,
			Reason: "It names up to 20 pipelines by global ID. pipeline.get answers a pipeline by its ID with the user who " +
				"started it, child pipelines included.",
		},
		{
			Package: pipelinesService, SchemaType: "Project", Field: "pipelines", Argument: "name", Category: categoryExperiment,
			Reason: "An experiment of GitLab 19.7 behind the pipeline_name_filter flag: with the flag off GitLab drops the " +
				"filter and answers every pipeline (app/graphql/resolvers/ci/project_pipelines_resolver.rb), which a caller " +
				"would read as the ones of that name. pipeline.list filters by name on every release.",
		},
		{
			Package: pipelinesService, SchemaType: "Project", Field: "pipelines", Argument: "refType", Category: categoryNarrowsNothing,
			Reason: "GitLab turns refType into a scope, HEADS into branches and TAGS into tags, when no scope is given " +
				"(extract_scope_from_params! in app/graphql/resolvers/concerns/resolves_pipelines.rb), and " +
				"pipeline.list_with_user takes scope.",
		},
		{
			Package: workItemsService, SchemaType: "WorkItemWidgetHierarchy", Field: "children", Argument: "state", Category: categoryPublishedElsewhere,
			Reason: "The work item is read with its children of every state, each by its path and IID. issue.work_item_list " +
				"answers the children of one state, with their fields, given the parent in parent_ids.",
		},
		{
			Package: workItemsService, SchemaType: "WorkItemWidgetLinkedItems", Field: "linkedItems", Argument: "filter", Category: categoryNarrowsNothing,
			Reason: "It keeps the links of one type. Every linked item is published with its link_type, so a caller has " +
				"each type apart in the one answer.",
		},
	}
}

// staleArguments renders the unused argument declarations as the lines a run
// over our own documents reports beside its findings.
func staleArguments(unused []string) []string {
	stale := make([]string, len(unused))
	for i, key := range unused {
		stale[i] = key + " is declared as an argument no document passes, and no finding matched it: a document now " +
			"passes it, or the schema or the send is gone, so the declaration has to go with it"
	}
	return stale
}
