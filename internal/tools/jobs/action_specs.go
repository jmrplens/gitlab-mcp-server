// Copyright (c) 2026 José M. Requena Plens
// SPDX-License-Identifier: MIT

package jobs

import (
	gl "gitlab.com/gitlab-org/api/client-go/v3"

	gitlabclient "github.com/jmrplens/gitlab-mcp-server/v3/internal/gitlab"
	"github.com/jmrplens/gitlab-mcp-server/v3/internal/toolutil"
)

const (
	actionJobTrace          = "job.trace"
	actionJobRetry          = "job.retry"
	actionJobCancel         = "job.cancel"
	actionJobGet            = "job.get"
	actionJobList           = "job.list"
	actionJobListProject    = "job.list_project"
	actionJobListBridges    = "job.list_bridges"
	actionJobArtifacts      = "job.artifacts"
	actionJobPlay           = "job.play"
	actionJobErase          = "job.erase"
	actionJobKeepArtifacts  = "job.keep_artifacts"
	actionJobWait           = "job.wait"
	actionJobDownloadArtfct = "job.download_artifacts"
	actionJobDownloadSingle = "job.download_single_artifact"
	// actionJobDownloadSingleByRef is the one-file read by ref and job name,
	// the next step of the by-ref download, whose caller has no job ID.
	actionJobDownloadSingleByRef = "job.download_single_artifact_by_ref"
	// actionJobArtifactsTree lists the entries of a job's artifacts archive,
	// where the path a one-file download takes is read.
	actionJobArtifactsTree = "job.artifacts_tree"
	actionPipelineGet      = "pipeline.get"
	actionPipelineList     = "pipeline.list"
	// Commits are routes on the gitlab_repository catalog group, so the ID is
	// repository.commit_get and never commit.get, which resolves to nothing.
	actionCommitGet = "repository.commit_get"
)

// guidanceProjectID is the shared parameter guidance for the project_id input
// surfaced on every job action.
func guidanceProjectID() toolutil.ParameterGuidance {
	return toolutil.ParameterGuidance{
		SemanticRole:     "scope_project",
		ValueSource:      "Project ID or full namespace path that owns the job.",
		ExampleBinding:   `params.project_id:"group/project"`,
		CommonConfusions: []string{"Use project_id for project scope. pipeline_id and job_id are not substitutes for project_id."},
	}
}

// guidanceJobID is the shared parameter guidance for the job_id input surfaced
// on per-job actions.
func guidanceJobID() toolutil.ParameterGuidance {
	return toolutil.ParameterGuidance{
		SemanticRole:     "job_identifier",
		ValueSource:      "Numeric CI job ID from pipeline/job list output or user-provided context.",
		ExampleBinding:   "params.job_id:12345",
		CommonConfusions: []string{"job_id is the global database ID, not the per-pipeline index. Do not pass a pipeline ID as job_id."},
	}
}

// artifactFileTypes returns the file_type values job.artifacts offers, the
// downloadable artifact types GitLab declares on
// GET /projects/:id/jobs/:job_id/artifacts, spelled from client-go's own
// constants so a value the SDK renames fails to compile rather than drift.
func artifactFileTypes() []string {
	values := []gl.ArtifactFileTypeValue{
		gl.ArtifactFileTypeArchive,
		gl.ArtifactFileTypeAccessibility,
		gl.ArtifactFileTypeAPIFuzzing,
		gl.ArtifactFileTypeBrowserPerformance,
		gl.ArtifactFileTypeClusterImageScanning,
		gl.ArtifactFileTypeCobertura,
		gl.ArtifactFileTypeCodequality,
		gl.ArtifactFileTypeContainerScanning,
		gl.ArtifactFileTypeCycloneDX,
		gl.ArtifactFileTypeDAST,
		gl.ArtifactFileTypeDependencyScanning,
		gl.ArtifactFileTypeDotenv,
		gl.ArtifactFileTypeJacoco,
		gl.ArtifactFileTypeJUnit,
		gl.ArtifactFileTypeLicenseScanning,
		gl.ArtifactFileTypeLoadPerformance,
		gl.ArtifactFileTypeLSIF,
		gl.ArtifactFileTypeMetrics,
		gl.ArtifactFileTypePerformance,
		gl.ArtifactFileTypeRequirements,
		gl.ArtifactFileTypeRequirementsV2,
		gl.ArtifactFileTypeSARIF,
		gl.ArtifactFileTypeSAST,
		gl.ArtifactFileTypeSecretDetection,
	}
	out := make([]string, len(values))
	for i, v := range values {
		out[i] = string(v)
	}
	return out
}

// downloadModes returns the download_mode values GitLab declares on the two
// routes that take one (lib/api/ci/job_artifacts.rb at v19.7.0-ee), where it
// refuses any other value.
func downloadModes() []string { return []string{"proxy", "direct"} }

// guidancePipelineID is the shared parameter guidance for the pipeline_id input
// surfaced on pipeline-scoped list actions.
func guidancePipelineID() toolutil.ParameterGuidance {
	return toolutil.ParameterGuidance{
		SemanticRole:     "pipeline_identifier",
		ValueSource:      "Numeric pipeline ID from pipeline list output or user-provided context.",
		ExampleBinding:   "params.pipeline_id:67890",
		CommonConfusions: []string{"pipeline_id identifies the pipeline, not an individual job. Use job_id for a specific job."},
	}
}

// guidanceScope is the shared parameter guidance for the scope status filter on
// job list actions.
func guidanceScope() toolutil.ParameterGuidance {
	return toolutil.ParameterGuidance{
		SemanticRole:     "job_status_filter",
		ValueSource:      "Status filter requested by task, for example failed, success, running, pending, or manual.",
		ExampleBinding:   `params.scope:["failed"]`,
		CommonConfusions: []string{"scope is an array of status strings. Avoid natural-language values."},
	}
}

// guidanceAroundFailures is the parameter guidance for the around_failures
// switch of the trace read, which answers the lines around the failures it
// finds instead of the end of the log.
func guidanceAroundFailures() toolutil.ParameterGuidance {
	return toolutil.ParameterGuidance{
		SemanticRole:   "failure_search_toggle",
		ValueSource:    "true to answer the lines around each line of the log that matches a failure pattern, in failure_search, rather than the end of the log: at most 10 windows of 20 lines either side of a match, searched over the last 1000 KB of the log.",
		ExampleBinding: "params.around_failures:true",
		CommonConfusions: []string{
			"It cannot be combined with tail_lines, which picks the end of the log instead.",
			"trace is empty in its answer: the lines are in failure_search.windows, numbered from the first line searched.",
		},
	}
}

// guidanceFailurePattern is the parameter guidance for the pattern a trace
// read with around_failures matches each line against.
func guidanceFailurePattern() toolutil.ParameterGuidance {
	return toolutil.ParameterGuidance{
		SemanticRole:   "failure_line_pattern",
		ValueSource:    "A Go regular expression (RE2 syntax, at most 256 characters) each line is matched against in place of the default patterns, which match Go, npm and Python failures, FAILED and the runner's ERROR: Job failed.",
		ExampleBinding: `params.failure_pattern:"AssertionError|exit status [1-9]"`,
		CommonConfusions: []string{
			"It is read only with around_failures:true.",
			"It is case-sensitive: prefix (?i) to ignore case.",
		},
	}
}

// guidanceJobRef is the parameter guidance for the ref filter of the project
// job list, which GitLab compares with the ref a job ran for as written.
func guidanceJobRef() toolutil.ParameterGuidance {
	return toolutil.ParameterGuidance{
		SemanticRole:     "git_ref_filter",
		ValueSource:      "The branch or tag the task names, by its exact name.",
		ExampleBinding:   `params.ref:"main"`,
		CommonConfusions: []string{"A job of a merge request pipeline ran for refs/merge-requests/<iid>/head, not for the source branch.", "It is a branch or tag name, never a commit SHA or a pattern."},
	}
}

// guidanceByteOffset is the parameter guidance for the start of a byte range
// of the trace read, which is how a caller pages through a log forward.
func guidanceByteOffset() toolutil.ParameterGuidance {
	return toolutil.ParameterGuidance{
		SemanticRole:   "log_byte_offset",
		ValueSource:    "0 to read the log from its start, then the next_byte_offset of the answer before to read on. Leave it out for the end of the log.",
		ExampleBinding: "params.byte_offset:0",
		CommonConfusions: []string{
			"It counts bytes of the log as GitLab keeps it, color codes and timestamps included, so take it from next_byte_offset rather than from the length of trace.",
			"The log so far ends where next_byte_offset is the byte_offset sent, not where trace is empty: a range that holds only the runner's markup answers no text.",
			"It cannot be combined with tail_lines or around_failures.",
		},
	}
}

// guidanceByteLimit is the parameter guidance for the length of a byte range
// of the trace read.
func guidanceByteLimit() toolutil.ParameterGuidance {
	return toolutil.ParameterGuidance{
		SemanticRole:   "log_byte_count",
		ValueSource:    "How many bytes of the log to ask GitLab for, 1 to 512000. Set it on a large log, so that GitLab does not send the rest of it.",
		ExampleBinding: "params.byte_limit:100000",
	}
}

// traceOverrides bounds the numbers and the pattern of the trace read.
func traceOverrides() []toolutil.InputSchemaOverride {
	return []toolutil.InputSchemaOverride{
		toolutil.SchemaPropertyOverride("tail_lines", map[string]any{"minimum": 1, "maximum": maxTraceTailLines}),
		toolutil.SchemaPropertyOverride("failure_pattern", map[string]any{"maxLength": maxFailurePatternChars}),
		toolutil.SchemaPropertyOverride("byte_offset", map[string]any{"minimum": 0}),
		toolutil.SchemaPropertyOverride("byte_limit", map[string]any{"minimum": 1, "maximum": maxTraceRangeBytes}),
	}
}

// guidanceRetryInputs is the parameter guidance for the input values of the
// job a retry creates.
func guidanceRetryInputs() toolutil.ParameterGuidance {
	return toolutil.ParameterGuidance{
		SemanticRole:   "job_input_values",
		ValueSource:    "The names the job lists under its own inputs keyword in .gitlab-ci.yml, with the values the new run should take. Leave it out to keep the values of the job being retried.",
		ExampleBinding: `params.inputs:{"environment":"staging"}`,
		CommonConfusions: []string{
			"These are the job's inputs, not the pipeline's inputs and not CI/CD variables.",
			"An input left out of a non-empty inputs goes back to its default, so name every one that should keep another value.",
		},
	}
}

// guidanceDownloadMode is the parameter guidance for how an artifact kept in
// object storage is served.
func guidanceDownloadMode() toolutil.ParameterGuidance {
	return toolutil.ParameterGuidance{
		SemanticRole:     "transfer_mode",
		ValueSource:      "Leave it out unless a download failed on its redirect to the object storage, which proxy avoids.",
		ExampleBinding:   `params.download_mode:"proxy"`,
		CommonConfusions: []string{"It is a preference: GitLab keeps to the instance's own setting when that does not allow the mode asked for, and says nothing."},
	}
}

// guidanceSearchRecentPipelines is the parameter guidance for the switch that
// widens a download by ref past the latest successful pipeline.
func guidanceSearchRecentPipelines() toolutil.ParameterGuidance {
	return toolutil.ParameterGuidance{
		SemanticRole:     "pipeline_search_toggle",
		ValueSource:      "true when the latest successful pipeline of the ref may not have run the job, such as one a rules: or a schedule leaves out.",
		ExampleBinding:   "params.search_recent_successful_pipelines:true",
		CommonConfusions: []string{"The artifact answered may then be of an earlier commit than the head of the ref."},
	}
}

// ActionSpecs returns canonical specs for CI/CD job actions exposed as
// MCP tools. The list, get, trace, mutation, artifact, and wait routes
// are projected into the dynamic, meta, individual, and audit surfaces
// by the action catalog (ADR-0004).
func ActionSpecs(client *gitlabclient.Client) []toolutil.ActionSpec {
	return []toolutil.ActionSpec{
		// gitlab_job_list — list jobs in one pipeline.
		jobReadSpec("list", toolutil.RouteAction(client, List), "gitlab_job_list"),
		// gitlab_job_list_project — list jobs across a project.
		jobReadSpec("list_project", toolutil.RouteAction(client, ListProject), "gitlab_job_list_project"),
		// gitlab_job_get — fetch a single job by ID (returns a structured not-found result on 404).
		jobGetSpec(toolutil.RouteAction(client, Get)).
			WithEmbeddedResource("gitlab://project/{project_id}/job/{job_id}"),
		// gitlab_job_trace — read a job's log output.
		jobReadSpec("trace", toolutil.RouteAction(client, Trace), "gitlab_job_trace"),
		// gitlab_job_cancel — cancel a running job.
		jobMutationSpec("cancel", toolutil.RouteAction(client, Cancel), "gitlab_job_cancel"),
		// gitlab_job_retry: retry a finished job.
		jobMutationSpec("retry", retryRoute(client), "gitlab_job_retry"),
		// gitlab_job_list_bridges — list pipeline bridge (trigger) jobs.
		jobReadSpec("list_bridges", toolutil.RouteAction(client, ListBridges), "gitlab_job_list_bridges"),
		// gitlab_job_artifacts — download the full artifact archive for a job.
		jobReadSpec("artifacts", toolutil.RouteAction(client, GetArtifacts), "gitlab_job_artifacts", "artifact"),
		// gitlab_job_download_artifacts — download the latest successful artifacts for a ref.
		jobReadSpec("download_artifacts", toolutil.RouteAction(client, DownloadArtifacts), "gitlab_job_download_artifacts", "artifact"),
		// gitlab_job_download_single_artifact — download one artifact path by job ID.
		jobReadSpec("download_single_artifact", toolutil.RouteAction(client, DownloadSingleArtifact), "gitlab_job_download_single_artifact", "artifact"),
		// gitlab_job_download_single_artifact_by_ref — download one artifact path by ref.
		jobReadSpec("download_single_artifact_by_ref", toolutil.RouteAction(client, DownloadSingleArtifactByRef), "gitlab_job_download_single_artifact_by_ref", "artifact"),
		// gitlab_job_artifacts_tree: list the files and directories of a job's artifacts archive.
		jobReadSpec("artifacts_tree", toolutil.RouteAction(client, ArtifactsTree), "gitlab_job_artifacts_tree", "artifact"),
		// gitlab_job_erase — erase a job's trace and artifacts (destructive).
		jobDeleteSpec("erase", toolutil.DestructiveAction(client, Erase), "gitlab_job_erase"),
		// gitlab_job_keep_artifacts — prevent artifact expiration.
		jobMutationSpec("keep_artifacts", toolutil.RouteAction(client, KeepArtifacts), "gitlab_job_keep_artifacts", "artifact"),
		// gitlab_job_play — trigger a manual job.
		jobMutationSpec("play", playRoute(client), "gitlab_job_play"),
		// gitlab_job_delete_artifacts — delete a job's artifacts (destructive).
		jobDeleteSpec("delete_artifacts", toolutil.DestructiveVoidAction(client, DeleteArtifacts), "gitlab_job_delete_artifacts", "artifact"),
		// gitlab_job_delete_project_artifacts — delete every artifact in a project (destructive).
		jobDeleteSpec("delete_project_artifacts", toolutil.DestructiveVoidAction(client, DeleteProjectArtifacts), "gitlab_job_delete_project_artifacts", "artifact"),
		// gitlab_job_wait — poll a job until it reaches a terminal state.
		jobReadSpec("wait", toolutil.RouteActionWithRequest(client, Wait), "gitlab_job_wait"),
	}
}

// jobGetSpec builds the read-only [toolutil.ActionSpec] for the
// gitlab_job_get individual tool with bespoke usage, aliases, and
// parameter guidance.
func jobGetSpec(route toolutil.ActionRoute) toolutil.ActionSpec {
	options := jobOptionsForAction("gitlab_job_get")
	options.Usage = "Get one CI job by project_id and job_id. Use this when the task already references a specific job and needs state, stage, runner, failure reason, or timing details."
	options.Aliases = []string{"get job", "show job details", "lookup job"}
	options.RelatedActions = []string{actionJobTrace, actionJobCancel, actionJobRetry, actionJobWait, actionCommitGet}
	options.ParameterGuidance = map[string]toolutil.ParameterGuidance{
		"project_id": guidanceProjectID(),
		"job_id":     guidanceJobID(),
	}
	options.IndividualTool.Description = "Get one CI job. Returns: status, stage, ref, embedded commit/pipeline/project/runner/user objects, timing fields, and failure metadata. See also: gitlab_job_trace, gitlab_job_cancel, gitlab_job_retry."
	return toolutil.NewReadActionSpec("get", route, options)
}

// playRoute returns the play action route with its input schema constrained:
// job_inputs values are limited to the shapes toolutil.BuildPipelineInputs
// accepts instead of the open map the struct field alone would advertise.
func playRoute(client *gitlabclient.Client) toolutil.ActionRoute {
	route := toolutil.RouteAction(client, Play)
	route.InputSchema = toolutil.PipelineInputsSchema[PlayInput]("job_inputs")
	return route
}

// retryRoute returns the retry action route with the values of its inputs
// constrained as [playRoute] constrains job_inputs.
func retryRoute(client *gitlabclient.Client) toolutil.ActionRoute {
	route := toolutil.RouteAction(client, Retry)
	route.InputSchema = toolutil.PipelineInputsSchema[RetryInput]("inputs")
	return route
}

// jobReadSpec builds a read-only [toolutil.ActionSpec] for a jobs
// action using the package's default [jobOptionsForAction].
func jobReadSpec(name string, route toolutil.ActionRoute, individualTool string, extraTags ...string) toolutil.ActionSpec {
	return toolutil.NewReadActionSpec(name, route, jobOptionsForAction(individualTool, extraTags...))
}

// jobMutationSpec builds an update-style [toolutil.ActionSpec] for a
// jobs action (cancel, retry, play, keep) using the package's default
// [jobOptionsForAction].
func jobMutationSpec(name string, route toolutil.ActionRoute, individualTool string, extraTags ...string) toolutil.ActionSpec {
	return toolutil.NewUpdateActionSpec(name, route, jobOptionsForAction(individualTool, extraTags...))
}

// jobDeleteSpec builds a destructive [toolutil.ActionSpec] for a jobs
// action (erase, delete_artifacts) using the package's default
// [jobOptionsForAction].
func jobDeleteSpec(name string, route toolutil.ActionRoute, individualTool string, extraTags ...string) toolutil.ActionSpec {
	return toolutil.NewDeleteActionSpec(name, route, jobOptionsForAction(individualTool, extraTags...))
}

// jobStatuses are the statuses the three job lists filter by, the
// CommitStatus::AVAILABLE_STATUSES lib/api/ci/jobs.rb takes a scope from.
var jobStatuses = []string{
	"created", "waiting_for_resource", "preparing", "waiting_for_callback", "pending", "running",
	"success", "failed", "canceling", "canceled", "skipped", "manual", "scheduled",
}

// jobOptionsForAction returns the base [toolutil.ActionSpecOptions] for
// the jobs action behind one individual tool, layering the ci/job tags
// and any per-action extras, and customizing the Usage/Aliases/Description
// for the most common individual tools. It keys on the individual tool
// name alone: every action here maps to exactly one individual tool, so
// the catalog action name would say nothing the tool name does not.
func jobOptionsForAction(individualTool string, extraTags ...string) toolutil.ActionSpecOptions {
	tags := append([]string{"ci", "job"}, extraTags...)
	options := toolutil.ActionSpecOptions{
		Aliases: []string{individualTool}, Usage: "Use to execute jobs domain action.", Tags: tags,
		OpenWorld:      true,
		OwnerPackage:   "jobs",
		IndividualTool: toolutil.IndividualToolSpec{Name: individualTool, Title: toolutil.TitleFromName(individualTool)},
	}

	switch individualTool {
	case "gitlab_job_list", "gitlab_job_list_project", "gitlab_job_list_bridges":
		options.InputSchemaOverrides = []toolutil.InputSchemaOverride{toolutil.SchemaItemsEnumOverride("scope", jobStatuses...)}
	}

	switch individualTool {
	case "gitlab_job_list":
		options.Usage = "List jobs for one pipeline by project_id and pipeline_id. Use this when the prompt references a specific pipeline and asks which jobs ran, failed, or are pending. Filter by scope and paginate as needed."
		options.Aliases = []string{"list pipeline jobs", "show jobs in pipeline", "find pipeline jobs"}
		options.RelatedActions = []string{actionJobGet, actionJobTrace, actionPipelineGet, actionPipelineList, actionJobListBridges}
		options.ParameterGuidance = map[string]toolutil.ParameterGuidance{
			"project_id": guidanceProjectID(), "pipeline_id": guidancePipelineID(), "scope": guidanceScope(),
		}
		options.IndividualTool.Description = "List CI jobs for one pipeline, newest first, with status filters, retried jobs on request, and pagination. Returns: job summaries with status, stage, ref, and pipeline association. See also: gitlab_job_get, gitlab_job_trace, gitlab_pipeline_get."
	case "gitlab_job_list_project":
		options.Usage = "List jobs in one project, newest first, retried jobs included. Use this when the prompt asks for recent, failed, manual, or retried jobs in a known project, or of one branch or tag with ref. Filter by scope and ref and paginate as needed: GitLab offers no other ordering on this list."
		options.Aliases = []string{"list project jobs", "show jobs in project", "find project jobs"}
		options.RelatedActions = []string{actionJobGet, actionJobTrace, actionPipelineGet}
		options.ParameterGuidance = map[string]toolutil.ParameterGuidance{
			"project_id": guidanceProjectID(), "scope": guidanceScope(), "ref": guidanceJobRef(),
		}
		options.IndividualTool.Description = "List CI jobs in one project, newest first and retried jobs included, with status and ref filters and keyset pagination. Returns: job summaries, status, stage, ref, and pipeline associations. See also: gitlab_job_get, gitlab_job_trace, gitlab_pipeline_get."
	case "gitlab_job_list_bridges":
		options.Usage = "List bridge (trigger) jobs for one pipeline by project_id and pipeline_id. Use this to inspect downstream or multi-project pipeline triggers. Bridges exist only on pipelines that trigger child pipelines. Filter by scope, add retried bridges with include_retried, and page with page and per_page: GitLab offers no ordering or keyset pagination on this list."
		options.Aliases = []string{"list bridge jobs", "show trigger jobs", "list downstream triggers"}
		options.RelatedActions = []string{actionJobList, actionPipelineGet, actionJobGet}
		options.ParameterGuidance = map[string]toolutil.ParameterGuidance{
			"project_id": guidanceProjectID(), "pipeline_id": guidancePipelineID(), "scope": guidanceScope(),
		}
		options.IndividualTool.Description = "List CI bridge (trigger) jobs for one pipeline with status filters and page-number pagination. Returns: bridge summaries with status and downstream pipeline references. See also: gitlab_job_list, gitlab_pipeline_get, gitlab_job_get."
	case "gitlab_job_trace":
		decorateTrace(&options)
	case "gitlab_job_retry":
		options.Usage = "Retry a finished CI job, a successful one included, by project_id and job_id. Use this to re-run a job that ended in failure, with other values for the job's own inputs when it declares some (inputs, GitLab 18.10 or later). A job can be retried once, after it succeeded, failed or started canceling, and not if it is archived or its deployment was rejected."
		options.Aliases = []string{"retry job", "rerun job", "re-run failed job", "retry job with different inputs"}
		options.RelatedActions = []string{actionJobGet, actionJobTrace, actionJobCancel}
		options.ParameterGuidance = map[string]toolutil.ParameterGuidance{
			"project_id": guidanceProjectID(), "job_id": guidanceJobID(),
			"inputs": guidanceRetryInputs(),
		}
		options.IndividualTool.Description = "Retry a finished CI job, optionally with other values for the inputs the job declares. Returns: the newly created job state. See also: gitlab_job_get, gitlab_job_trace, gitlab_job_cancel."
	case "gitlab_job_cancel":
		options.Usage = "Cancel a CI job that has not finished by project_id and job_id. Set force:true only for a job stuck in the canceling state, which it moves to canceled (Maintainer role, GitLab 17.11 or later)."
		options.Aliases = []string{"cancel job", "stop job", "abort job"}
		options.RelatedActions = []string{actionJobGet, actionJobTrace, actionJobRetry}
		options.ParameterGuidance = map[string]toolutil.ParameterGuidance{
			"project_id": guidanceProjectID(), "job_id": guidanceJobID(),
		}
		options.IndividualTool.Description = "Cancel a CI job. Set force:true only for a job stuck in the canceling state (Maintainer role, GitLab 17.11 or later). Returns: updated job state. See also: gitlab_job_get, gitlab_job_retry."
	case "gitlab_job_play":
		options.Usage = "Run a manual CI job by project_id and job_id, optionally injecting job_variables_attributes. Use this for jobs defined as when:manual that have not yet run. Use retry for finished jobs."
		options.Aliases = []string{"play job", "run manual job", "trigger manual job"}
		options.RelatedActions = []string{actionJobGet, actionJobRetry, actionJobTrace}
		options.ParameterGuidance = map[string]toolutil.ParameterGuidance{
			"project_id": guidanceProjectID(), "job_id": guidanceJobID(),
			"job_variables_attributes": {
				SemanticRole:     "job_variable_overrides",
				ValueSource:      "List of key/value (and optional variable_type) variable overrides to inject into the manual run.",
				ExampleBinding:   `params.job_variables_attributes:[{"key":"ENV","value":"production"}]`,
				CommonConfusions: []string{"Each entry needs an explicit key and value. variable_type defaults to env_var."},
			},
		}
		options.IndividualTool.Description = "Run a manual CI job with optional variable overrides. Returns: the started job state. See also: gitlab_job_get, gitlab_job_retry, gitlab_job_trace."
		// The central variable_type enum covers only a top-level parameter;
		// each job_variables_attributes[] element carries its own copy
		// (gl.JobVariableOptions.VariableType, a gl.VariableTypeValue).
		options.InputSchemaOverrides = []toolutil.InputSchemaOverride{
			toolutil.SchemaEnumOverride("job_variables_attributes.variable_type", "env_var", "file"),
		}
	case "gitlab_job_keep_artifacts":
		options.Usage = "Prevent a CI job's artifacts from expiring by project_id and job_id. Use this to retain build outputs indefinitely by clearing the artifact expire_at. Requires the Developer role or higher."
		options.Aliases = []string{"keep job artifacts", "retain artifacts", "prevent artifact expiry"}
		options.RelatedActions = []string{actionJobArtifacts, actionJobGet, actionJobDownloadArtfct}
		options.ParameterGuidance = map[string]toolutil.ParameterGuidance{
			"project_id": guidanceProjectID(), "job_id": guidanceJobID(),
		}
		options.IndividualTool.Description = "Keep a CI job's artifacts by clearing their expiration. Returns: updated job state. See also: gitlab_job_artifacts, gitlab_job_get, gitlab_job_download_artifacts."
	case "gitlab_job_erase":
		options.Usage = "Erase a finished CI job's trace log and artifacts by project_id and job_id. Use this destructive action to wipe sensitive output. Requires the Maintainer role or higher, or the Developer role for whoever started the job on an unprotected branch or tag."
		options.Aliases = []string{"erase job", "wipe job", "clear job trace and artifacts"}
		options.RelatedActions = []string{actionJobGet, actionJobTrace, actionJobArtifacts}
		options.ParameterGuidance = map[string]toolutil.ParameterGuidance{
			"project_id": guidanceProjectID(), "job_id": guidanceJobID(),
		}
		options.IndividualTool.Description = "Erase a finished CI job's trace log and artifacts (destructive). Returns: updated job state. See also: gitlab_job_get, gitlab_job_trace, gitlab_job_artifacts."
	case "gitlab_job_wait":
		options.Usage = "Poll a CI job by project_id and job_id until it reaches a terminal state or times out. Use this to block on a job before reading its result, with progress notifications on each poll."
		options.Aliases = []string{"wait for job", "poll job", "watch job until done"}
		options.RelatedActions = []string{actionJobGet, actionJobTrace, actionJobRetry}
		options.ParameterGuidance = map[string]toolutil.ParameterGuidance{
			"project_id": guidanceProjectID(), "job_id": guidanceJobID(),
		}
		options.IndividualTool.Description = "Wait for a CI job to finish, polling until terminal state or timeout. Returns: final job snapshot, wait duration, poll count, and timed-out flag. See also: gitlab_job_get, gitlab_job_trace, gitlab_job_retry."
	case "gitlab_job_artifacts":
		options.Usage = "Download the full artifact archive for a CI job by project_id and job_id. Use this to retrieve all build outputs as a base64-encoded archive, or one report the job produced (junit, cobertura, sast, dotenv and the rest) by naming it in file_type, which needs GitLab 19.4 or later: an older instance ignores file_type and answers with the archive. An artifact over 1 MB comes back with its size and no content, since a prefix of one cannot be opened. Prefer job.download_single_artifact for one file of the archive, taking its path from the job's artifacts:paths."
		options.Aliases = []string{"download job artifacts", "get artifact archive", "fetch job artifacts", "download job junit report", "get job test report artifact"}
		options.RelatedActions = []string{actionJobDownloadSingle, actionJobKeepArtifacts, actionJobGet}
		options.ParameterGuidance = map[string]toolutil.ParameterGuidance{
			"project_id": guidanceProjectID(), "job_id": guidanceJobID(),
			"file_type": {
				SemanticRole:     "artifact_type",
				ValueSource:      "Omit for the archive of the job's artifacts:paths. Name a report type only when the job declares it under artifacts:reports in .gitlab-ci.yml.",
				ExampleBinding:   `params.file_type:"junit"`,
				CommonConfusions: []string{"A report type the job did not produce answers 404, the same as a job whose artifacts expired."},
			},
			"download_mode": guidanceDownloadMode(),
		}
		// GitLab declares these values on the route (Enums::Ci::JobArtifact
		// DOWNLOADABLE_TYPES) and refuses any other with a 400; they are the
		// constants client-go declares for gl.ArtifactFileTypeValue.
		options.InputSchemaOverrides = []toolutil.InputSchemaOverride{
			toolutil.SchemaEnumOverride("file_type", artifactFileTypes()...),
			toolutil.SchemaEnumOverride("download_mode", downloadModes()...),
		}
		options.IndividualTool.Description = "Download the full artifact archive for a CI job, or one report named by file_type (GitLab 19.4 or later), base64-encoded when it is 1 MB or less. Returns: size, content, and a truncated flag set when the artifact was larger and no content came back. See also: gitlab_job_download_single_artifact, gitlab_job_keep_artifacts, gitlab_job_get."
	case "gitlab_job_download_artifacts":
		options.Usage = "Download the latest successful artifacts for a ref by project_id, ref_name, and job name. Use this to fetch the most recent build output for a branch or tag without knowing the job ID. When the latest successful pipeline did not run the job, search_recent_successful_pipelines looks through the earlier ones (GitLab 18.10 or later)."
		options.Aliases = []string{"download latest artifacts", "get artifacts for ref", "fetch ref artifacts"}
		options.RelatedActions = []string{actionJobArtifacts, actionJobDownloadSingle, actionJobGet}
		options.ParameterGuidance = map[string]toolutil.ParameterGuidance{
			"project_id": guidanceProjectID(),
			"ref_name": {
				SemanticRole:   "git_ref",
				ValueSource:    "Branch or tag name whose latest successful pipeline produced the artifacts.",
				ExampleBinding: `params.ref_name:"main"`,
			},
			"download_mode": guidanceDownloadMode(), "search_recent_successful_pipelines": guidanceSearchRecentPipelines(),
		}
		options.InputSchemaOverrides = []toolutil.InputSchemaOverride{
			toolutil.SchemaEnumOverride("download_mode", downloadModes()...),
		}
		options.IndividualTool.Description = "Download the latest successful artifacts archive for a ref and job name, base64-encoded when it is 1 MB or less. Returns: archive size, content, and a truncated flag set when the archive was larger and no content came back. See also: gitlab_job_artifacts, gitlab_job_download_single_artifact, gitlab_job_get."
	case "gitlab_job_download_single_artifact":
		options.Usage = "Download one artifact file path from a job by job_id and artifact_path. Use when the task requests one artifact file by explicit path, which job.artifacts_tree lists. Prefer job.artifacts for full archives."
		options.Aliases = []string{"download single artifact", "get one artifact file", "fetch artifact by path"}
		options.RelatedActions = []string{actionJobArtifactsTree, actionJobArtifacts, actionJobDownloadArtfct, actionJobGet}
		options.ParameterGuidance = map[string]toolutil.ParameterGuidance{
			"project_id": guidanceProjectID(), "job_id": guidanceJobID(),
			"artifact_path": {
				SemanticRole:   "artifact_path",
				ValueSource:    "Path of the file inside the artifact archive: one of the job's artifacts:paths in .gitlab-ci.yml, or a file under one.",
				ExampleBinding: `params.artifact_path:"coverage/index.html"`,
			},
		}
		options.IndividualTool.Description = "Download one artifact file from a job by job_id and artifact_path. Returns: file size, the encoding (text, or base64 for a file that is not text), the content, and a truncated flag. See also: gitlab_job_artifacts, gitlab_job_download_artifacts, gitlab_job_get."
	case "gitlab_job_artifacts_tree":
		decorateArtifactsTree(&options)
	case "gitlab_job_download_single_artifact_by_ref":
		options.Usage = "Download one artifact file by project_id, ref_name, job name, and artifact_path. Use this to fetch a single file from the latest successful job on a ref without knowing the job ID. When the latest successful pipeline did not run the job, search_recent_successful_pipelines looks through the earlier ones (GitLab 18.10 or later)."
		options.Aliases = []string{"download single artifact by ref", "get artifact file for ref", "fetch ref artifact path"}
		options.RelatedActions = []string{actionJobDownloadArtfct, actionJobDownloadSingle, actionJobGet}
		options.ParameterGuidance = map[string]toolutil.ParameterGuidance{
			"project_id": guidanceProjectID(),
			"ref_name": {
				SemanticRole:   "git_ref",
				ValueSource:    "Branch or tag name whose latest successful job produced the artifact.",
				ExampleBinding: `params.ref_name:"main"`,
			},
			"artifact_path": {
				SemanticRole:   "artifact_path",
				ValueSource:    "Path of the file inside the artifact archive: one of the job's artifacts:paths in .gitlab-ci.yml, or a file under one.",
				ExampleBinding: `params.artifact_path:"coverage/index.html"`,
			},
			"search_recent_successful_pipelines": guidanceSearchRecentPipelines(),
		}
		options.IndividualTool.Description = "Download one artifact file from the latest successful job on a ref by name and path. Returns: file size, the encoding (text, or base64 for a file that is not text), the content, and a truncated flag. See also: gitlab_job_download_artifacts, gitlab_job_download_single_artifact, gitlab_job_get."
	case "gitlab_job_delete_artifacts":
		options.Usage = "Delete the artifacts for one CI job by project_id and job_id. Use this destructive action to free storage for a finished job. Requires Maintainer+ role."
		options.Aliases = []string{"delete job artifacts", "remove job artifacts", "purge job artifacts"}
		options.RelatedActions = []string{actionJobArtifacts, actionJobGet, "job.delete_project_artifacts"}
		options.ParameterGuidance = map[string]toolutil.ParameterGuidance{
			"project_id": guidanceProjectID(), "job_id": guidanceJobID(),
		}
		options.IndividualTool.Description = "Delete the artifacts for one CI job (destructive). Returns: a success confirmation. See also: gitlab_job_artifacts, gitlab_job_get, gitlab_job_delete_project_artifacts."
	case "gitlab_job_delete_project_artifacts":
		options.Usage = "Delete every eligible artifact across a project by project_id. Use this irreversible bulk action to reclaim storage across all jobs. Requires Maintainer+ role."
		options.Aliases = []string{"delete all project artifacts", "purge project artifacts", "bulk delete artifacts"}
		options.RelatedActions = []string{"job.delete_artifacts", actionJobListProject, actionJobArtifacts}
		options.ParameterGuidance = map[string]toolutil.ParameterGuidance{
			"project_id": guidanceProjectID(),
		}
		options.IndividualTool.Description = "Delete every eligible artifact across a project (destructive, irreversible). Returns: a success confirmation. See also: gitlab_job_delete_artifacts, gitlab_job_list_project, gitlab_job_artifacts."
	}

	return options
}

// decorateTrace writes the discovery metadata of job.trace, whose log a
// caller reads by its end, around its failures or forward by a byte range,
// each with params of its own.
func decorateTrace(options *toolutil.ActionSpecOptions) {
	options.Usage = "Get job log output (trace) for troubleshooting and diagnostics, without the runner's color codes, section markers and timestamps. Use with a known job_id after selecting a relevant job from list/get calls. A log over 100 KB keeps its end, where a failure usually is, and tail_lines narrows it to its last lines. When the failure is not near the end, around_failures:true answers the lines around each line matching a failure pattern instead (failure_search), with failure_pattern to match your own. To read a log from its start, or to follow the log of a running job, send byte_offset and then the next_byte_offset of each answer (GitLab 19.0 or later)."
	options.Aliases = []string{"get job log", "job trace", "show job output", "find failure in job log", "job log errors", "follow job log"}
	options.RelatedActions = []string{actionJobGet, actionJobListProject, actionJobRetry, actionJobCancel}
	options.ParameterGuidance = map[string]toolutil.ParameterGuidance{
		"project_id": guidanceProjectID(), "job_id": guidanceJobID(),
		"tail_lines": {
			SemanticRole:   "line_count",
			ValueSource:    "How many lines from the end of the log to return, 1 to 10000. Leave it out for the whole log, cut to its last 100 KB.",
			ExampleBinding: "params.tail_lines:200",
		},
		"around_failures": guidanceAroundFailures(), "failure_pattern": guidanceFailurePattern(),
		"byte_offset": guidanceByteOffset(), "byte_limit": guidanceByteLimit(),
	}
	options.InputSchemaOverrides = traceOverrides()
	options.IndividualTool.Description = "Get CI job trace output, the end of it when it is over 100 KB, a part of it read forward from byte_offset, or with around_failures the lines around each line matching a failure pattern. Returns: the log text or the failure windows, the next_byte_offset a byte range reads on from, a truncated flag and the bytes of the log's beginning left out of the text returned or, with around_failures, of the part searched. See also: gitlab_job_get, gitlab_job_retry, gitlab_job_cancel."
}

// decorateArtifactsTree writes the discovery metadata of job.artifacts_tree,
// the listing of an artifacts archive, whose path and recursive params need
// guidance of their own: path names a directory to list and never a file.
func decorateArtifactsTree(options *toolutil.ActionSpecOptions) {
	options.Usage = "List the files and directories of a CI job's artifacts archive by project_id and job_id, with each entry's path, type, size and mode, without downloading the archive. Use it to find the artifact_path job.download_single_artifact takes. Name a directory in path to list it instead of the root, and page with page and per_page. recursive asks for everything under path at any depth, but GitLab 19.6 answers the direct children with it too, so walk a subdirectory by listing it as path. Needs GitLab 18.8 or later and an archive uploaded with its metadata, which GitLab Runner sends."
	options.Aliases = []string{"list job artifact files", "browse job artifacts", "show artifacts archive contents", "list files in artifacts archive"}
	options.RelatedActions = []string{actionJobDownloadSingle, actionJobArtifacts, actionJobGet}
	options.ParameterGuidance = map[string]toolutil.ParameterGuidance{
		"project_id": guidanceProjectID(), "job_id": guidanceJobID(),
		"path": {
			SemanticRole:     "artifact_directory",
			ValueSource:      "A directory of the archive, as the path of a directory entry an earlier listing answered. Leave it out to list the root.",
			ExampleBinding:   `params.path:"coverage/reports"`,
			CommonConfusions: []string{"path names a directory to list, not a file to read: a file's path goes to job.download_single_artifact as artifact_path."},
		},
		"recursive": {
			SemanticRole:     "listing_depth",
			ValueSource:      "true to ask for every entry under path at any depth. Leave it out for the direct children alone.",
			ExampleBinding:   "params.recursive:true",
			CommonConfusions: []string{"GitLab 19.6 answers the direct children of path whether recursive is set or not: list a subdirectory by passing it as path."},
		},
	}
	options.IndividualTool.Description = "List the files and directories of a CI job's artifacts archive, one directory at a time, with pagination. Returns: entries with name, path, type (file or directory), size and Unix mode. See also: gitlab_job_download_single_artifact, gitlab_job_artifacts, gitlab_job_get."
}
