// Copyright (c) 2026 José M. Requena Plens
// SPDX-License-Identifier: MIT

package main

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
	return []sentDeclaration{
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
			Package: compliancePackage, SchemaType: "ComplianceRequirement", Field: "framework", Category: categoryRestated,
			Reason: "The way back from a requirement to its framework, which is the object the requirement is listed in.",
		},
		{
			Package: compliancePackage, SchemaType: "ComplianceRequirementsControl", Field: "complianceRequirement", Category: categoryRestated,
			Reason: "The way back from a control to its requirement, which is the object the control is listed in.",
		},
		{
			Package: compliancePackage, SchemaType: "Namespace", Field: declaredSegment, Category: categoryNotThisResponse,
			Reason: referenceStub("group a security policy comes from", "group.get"),
		},
		{
			Package: compliancePackage, SchemaType: "Project", Field: declaredSegment, Category: categoryNotThisResponse,
			Reason: referenceStub("project", "project.get"),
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
