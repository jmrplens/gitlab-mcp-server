// Copyright (c) 2026 José M. Requena Plens
// SPDX-License-Identifier: MIT

package main

import "slices"

// compliancePackage is where the compliance findings are filed.
const compliancePackage = "github.com/jmrplens/gitlab-mcp-server/v3/internal/tools/compliance"

// complianceSentDeclarations answers what the compliance documents leave out:
// the fields GitLab replaced or repeats, and the objects an answer only names.
func complianceSentDeclarations() []sentDeclaration {
	policyKind := func(field, kind string) sentDeclaration {
		return sentDeclaration{
			Package: compliancePackage, SchemaType: "ComplianceFramework", Field: field, Category: categoryPublishedElsewhere,
			Reason: "The " + kind + " policies scoped to the framework. compliance.framework_get reads securityPolicies, " +
				"which lists the policies of every kind with the type of each, so this field is a part of what it publishes.",
		}
	}
	return slices.Concat(complianceReportDeclarations(), complianceNoteDeclarations(), []sentDeclaration{
		policyKind("approvalPolicies", "merge request approval"),
		policyKind("pipelineExecutionPolicies", "pipeline execution"),
		policyKind("pipelineExecutionSchedulePolicies", "scheduled pipeline execution"),
		policyKind("scanExecutionPolicies", "scan execution"),
		policyKind("vulnerabilityManagementPolicies", "vulnerability management"),
		{
			Package: compliancePackage, SchemaType: "ComplianceFramework", Field: "scanResultPolicies", Category: categoryDeprecated,
			Reason: "Deprecated in GitLab 19.0 in favor of approvalPolicies, which lists the same policies under the name " +
				"GitLab gave them.",
		},
		{
			Package: compliancePackage, SchemaType: "ComplianceFramework", Field: "pipelineConfigurationFullPath", Category: categoryDeprecated,
			Reason: "Deprecated in GitLab 17.4 with compliance pipelines, which pipeline execution policies replace. The " +
				"framework writes do not send it either.",
		},
		{
			Package: compliancePackage, SchemaType: "ComplianceFramework", Field: "namespace", Category: categoryNewerThanFloor,
			Reason: "Added in GitLab 19.7: the reference of 19.6 does not list it. namespaceId, which every release has, is " +
				"published as namespace_id and names the same group.",
		},
		{
			Package: compliancePackage, SchemaType: "Namespace", Field: declaredSegment, Category: categoryNotThisResponse,
			Reason: referenceStub("group a security policy comes from", "group.get"),
		},
		{
			Package: compliancePackage, SchemaType: "Project", Field: declaredSegment, Category: categoryNotThisResponse,
			Reason: referenceStub("project", "project.get"),
		},
	})
}

// complianceReportDeclarations answers what the documents of the compliance
// reports leave out of a violation, its audit event and the coverage.
func complianceReportDeclarations() []sentDeclaration {
	violation := func(field, category, reason string) sentDeclaration {
		return sentDeclaration{Package: compliancePackage, SchemaType: "ProjectComplianceViolation", Field: field, Category: category, Reason: reason}
	}
	event := func(field, reason string) sentDeclaration {
		return sentDeclaration{Package: compliancePackage, SchemaType: "AuditEvent", Field: field, Category: categoryRestated, Reason: reason}
	}
	const agentEvent = " It is an experiment, and an instance before it refuses the whole document that names it. A violation " +
		"raised from such an event is still read, with what GitLab records of the event on the violation itself."
	return []sentDeclaration{
		violation("aiAuditEvent", categoryNewerThanFloor, "The event of an AI agent a violation was raised from, which GitLab has from 19.7."+agentEvent),
		violation("aiAuditEventId", categoryNewerThanFloor, "The ID of the event of an AI agent, which GitLab has from 19.7."+agentEvent),
		violation("aiGovernanceSession", categoryNewerThanFloor, "The session of an external agent, an experiment of 19.8 by its own mark."+agentEvent),
		violation("name", categoryRestated, "The Todoable interface's name, which ComplianceViolation#name builds from the ID: "+
			"\"Compliance Violation #31\". The ID is published as id."),
		violation("commenters", categoryRestated, "The people who wrote the notes of the violation. compliance.violation_get "+
			"publishes the notes, each with the username of its author."),
		violation("discussions", categoryRestated, "The notes of the violation a second time, grouped by thread. "+
			"compliance.violation_get publishes every note with the ID of its thread as discussion_id."),
		event("user", "The author again: the audit event models read both through author_id, and the author's username is published."),
		event("group", "The group the event was recorded in, which entity_type, entity_id and entity_path name for every kind of event."),
		event("project", "The project the event was recorded in, which entity_type, entity_id and entity_path name for every kind of event."),
		{
			Package: compliancePackage, SchemaType: "ComplianceFrameworkCoverageDetail", Field: "id", Category: categoryRestated,
			Reason: "The ID of the framework, as its own description says. The framework beside it is published with its ID.",
		},
		{
			Package: compliancePackage, SchemaType: "ComplianceFrameworksNeedingAttention", Field: "id", Category: categoryRestated,
			Reason: "The ID of the framework under another model name, built for the web interface's cache. The framework " +
				"beside it is published with its ID.",
		},
		{
			Package: compliancePackage, SchemaType: "Issue", Field: declaredSegment, Category: categoryNotThisResponse,
			Reason: referenceStub("issue linked to the violation", "issue.get"),
		},
		{
			Package: compliancePackage, SchemaType: "UserCore", Field: declaredSegment, Category: categoryNotThisResponse,
			Reason: userReferenceReason("who caused an audit event or who wrote, edited or resolved a note", "the username"),
		},
	}
}

// complianceNoteDeclarations answers the fields of GitLab's Note that the read
// of a violation leaves out. A violation is a record of a project, so unlike
// the notes of an epic its notes do carry one.
func complianceNoteDeclarations() []sentDeclaration {
	note := func(field, category, reason string) sentDeclaration {
		return sentDeclaration{Package: compliancePackage, SchemaType: "Note", Field: field, Category: category, Reason: reason}
	}
	const (
		agent = "The object is a session or a link of the GitLab Duo Agent Platform, a feature this server serves no tool " +
			"for, so the note of a violation would name what no action reads."
		badge = " GitLab's web interface draws it as a badge beside the author's name, and GitLab's REST note entity does not " +
			"carry it."
		notDiff = " Only a diff note has it, and a violation has no diff, so it is empty on every note of one."
	)
	return []sentDeclaration{
		note("agentPresence", categoryOutsideSurface, agent+" It is also an experiment of 19.5."),
		note("agentSessionAction", categoryOutsideSurface, agent+" It is also an experiment of 19.7."),
		note("agentSessionFailureReason", categoryOutsideSurface, agent+" It is also an experiment of 19.7."),
		note("duoCreatedSession", categoryOutsideSurface, agent),
		note("duoTriggeredSession", categoryOutsideSurface, agent),
		note("duoWorkflowLinks", categoryOutsideSurface, agent),
		note("postingUser", categoryExperiment, "The service account of the GitLab Duo session that posted a note, experiment: "+
			"{ milestone: '19.7' } in ee/app/graphql/ee/types/notes/note_type.rb. An older instance refuses the document that names it."),
		note("reviewId", categoryNeverSentHere, "The review a note was published in, which submits the draft notes of a merge "+
			"request and of nothing else, so it is null on every note of a violation. It is an experiment of 19.7 as well."),
		note("authorIsContributor", categoryWebRendering, "Whether the author contributed to the project."+badge),
		note("maxAccessLevelOfAuthor", categoryWebRendering, "The highest role of the author in the project."+badge),
		note("awardEmoji", categorySeparateAction, "The emoji of a note are a collection of their own, with mutations that add "+
			"and remove them. The awardemoji domain serves those of issue, merge request and snippet notes, and one for the "+
			"notes of a violation would be there."),
		note("bodyFirstLineHtml", categoryWebRendering, htmlRenderingReason()),
		note("bodyHtml", categoryWebRendering, htmlRenderingReason()),
		note("systemNoteIconName", categoryWebRendering, "The name of the icon GitLab's web interface draws beside a system "+
			"note. The note's system flag and its body, GitLab's own sentence for the event, are published."),
		note("systemNoteMetadata", categoryWebRendering, "What GitLab's web interface uses to draw a system note: the kind of "+
			"event for its icon and the description version its diff opens. The system flag and the body are published."),
		note("externalAuthor", categoryNeverSentHere, "The email address of who answered an issue by Service Desk, which a "+
			"violation does not have, so it is null on every note of one."),
		note("imported", categoryNeverSentHere, "Whether an importer brought the note from another place. No importer creates "+
			"compliance violations, so it is false on every note of one."),
		note("noteableId", categoryRestated, "The ID of the violation the note is on, which the caller names to read it and the answer publishes as id."),
		note("noteableType", categoryRestated, "The kind of record the note is on, which is a compliance violation for every note of this read."),
		note("position", categoryNeverSentHere, "The line of a diff a note sits on."+notDiff),
		note("suggestions", categoryNeverSentHere, "The changes a note proposes to a diff."+notDiff),
		note("project", categoryRestated, "The project the note belongs to, which is the project of its violation, and the answer publishes that one as project."),
		note("userPermissions", categoryViewer, viewerPermissionsReason()),
		{
			Package: compliancePackage, SchemaType: "Discussion", Field: declaredSegment, Category: categoryNotThisResponse,
			Reason: "The document selects the ID of the thread a note is in, which groups the notes of one thread. The thread's " +
				"notes, dates and resolution are those of its notes, which the answer publishes note by note.",
		},
	}
}

// complianceArgumentDeclarations answers the arguments the compliance
// documents pass nothing for.
func complianceArgumentDeclarations() []argumentDeclaration {
	const countReason = "limit stops GitLab counting at a number and answers that number plus one. The answer publishes " +
		"count as the total, and a capped figure would be read as it."
	return []argumentDeclaration{
		{
			Package: compliancePackage, SchemaType: "ComplianceFrameworkConnection", Field: "count", Argument: "limit",
			Category: categoryNarrowsNothing, Reason: countReason,
		},
		{
			Package: compliancePackage, SchemaType: "ProjectConnection", Field: "count", Argument: "limit",
			Category: categoryNarrowsNothing, Reason: countReason,
		},
		{
			Package: compliancePackage, SchemaType: "Query", Field: "projects", Argument: declaredSegment, Category: categoryLookup,
			Reason: "The document reads back the projects a write named by their IDs, which ids passes. The other filters " +
				"search the projects of an instance, which project.list does.",
		},
	}
}
