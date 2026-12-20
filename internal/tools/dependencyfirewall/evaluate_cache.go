// Copyright (c) 2026 José M. Requena Plens
// SPDX-License-Identifier: MIT

// evaluate_cache.go evaluates the packages a CI/CD job restored from its
// cache, which never pass through the job proxy, against the Dependency
// Firewall policies of a project (GitLab 19.7,
// ee/lib/api/security/dependency_firewall/evaluations.rb). client-go does not
// model the route, so the request is built here through NewRequest.

package dependencyfirewall

import (
	"context"
	"fmt"
	"net/http"
	"slices"
	"strconv"
	"strings"

	gl "gitlab.com/gitlab-org/api/client-go/v3"

	gitlabclient "github.com/jmrplens/gitlab-mcp-server/v3/internal/gitlab"
	"github.com/jmrplens/gitlab-mcp-server/v3/internal/toolutil"
)

// CacheFeatureFlag gates the evaluation of cached packages, beside
// [FeatureFlag], which gates every route of the API.
const CacheFeatureFlag = "dependency_firewall_cache_evaluation"

// ActionEvaluateCache is the canonical ID of the evaluation of cached
// packages.
const ActionEvaluateCache = "project.dependency_firewall_evaluate_cache"

// evaluateCacheToolName is the individual-surface tool name of the evaluation
// of cached packages.
const evaluateCacheToolName = "gitlab_project_dependency_firewall_evaluate_cache"

// evaluateCachePath is the route of the evaluation of cached packages.
const evaluateCachePath = "projects/%s/dependency_firewall/evaluate_cache"

// maxCachedPackages is how many distinct packages GitLab evaluates in one
// request, past which it answers "Packages are invalid" without saying why.
const maxCachedPackages = 1000

// CachedPackage is one package coordinate a job restored from its cache.
type CachedPackage struct {
	Ecosystem string `json:"ecosystem" jsonschema:"Package ecosystem: cargo, composer, conan, gem, golang, maven, npm, nuget, pub, pypi, or swift,required"`
	Name      string `json:"name"      jsonschema:"Package name, maximum 255 characters. For maven use the groupId:artifactId form,required"`
	Version   string `json:"version"   jsonschema:"Package version, maximum 255 characters,required"`
}

// EvaluateCacheInput names the project and the packages its policies judge.
type EvaluateCacheInput struct {
	ProjectID toolutil.StringOrInt `json:"project_id" jsonschema:"Project ID or URL-encoded path,required"`
	Packages  []CachedPackage      `json:"packages"   jsonschema:"The packages found in the restored cache, 1 to 1000 distinct ones,required"`
}

// CachedPackageFinding is one package a policy warned about or blocked.
type CachedPackageFinding struct {
	Ecosystem string `json:"ecosystem"`
	Name      string `json:"name"`
	Version   string `json:"version"`
	Outcome   string `json:"outcome"`
	Reason    string `json:"reason"`
}

// EvaluateCacheOutput is the verdict on the whole set: the strictest outcome
// of any package, how many distinct packages were evaluated, and each package
// a policy matched. A package absent from findings matched no policy.
type EvaluateCacheOutput struct {
	toolutil.HintableOutput
	Outcome   string                 `json:"outcome"`
	Evaluated int64                  `json:"evaluated"`
	Findings  []CachedPackageFinding `json:"findings"`
}

// EvaluateCache evaluates up to a thousand packages against a project's
// Dependency Firewall policies in one call.
//
// Endpoint: POST /api/v4/projects/:id/dependency_firewall/evaluate_cache. It
// changes nothing on the instance, so the action is read-only even though the
// verb is POST, and a 404 is left for the action route to explain, as
// [EvaluatePackage] does.
func EvaluateCache(ctx context.Context, client *gitlabclient.Client, input EvaluateCacheInput) (EvaluateCacheOutput, error) {
	if input.ProjectID == "" {
		return EvaluateCacheOutput{}, toolutil.ErrFieldRequired("project_id")
	}
	packages, err := cachedPackages(input.Packages)
	if err != nil {
		return EvaluateCacheOutput{}, err
	}
	if err = ctx.Err(); err != nil {
		return EvaluateCacheOutput{}, toolutil.WrapErr(evaluateOperation, err)
	}
	body := struct {
		Packages []CachedPackage `json:"packages"`
	}{Packages: packages}
	req, err := client.GL().NewRequest(http.MethodPost, fmt.Sprintf(evaluateCachePath, gl.PathEscape(string(input.ProjectID))), body,
		[]gl.RequestOptionFunc{gl.WithContext(ctx)})
	if err != nil {
		return EvaluateCacheOutput{}, toolutil.WrapErr(evaluateOperation, err)
	}
	var out EvaluateCacheOutput
	if _, err = client.GL().Do(req, &out); err != nil {
		return EvaluateCacheOutput{}, wrapEvaluateErr(err)
	}
	if out.Findings == nil {
		out.Findings = []CachedPackageFinding{}
	}
	return out, nil
}

// cachedPackages validates each coordinate and drops the repeated ones, which
// GitLab counts once too, so that the limit is judged the way GitLab judges
// it. The error names the entry, since GitLab's own does not.
func cachedPackages(packages []CachedPackage) ([]CachedPackage, error) {
	if len(packages) == 0 {
		return nil, toolutil.ErrFieldRequired("packages")
	}
	seen := make(map[CachedPackage]bool, len(packages))
	distinct := make([]CachedPackage, 0, len(packages))
	for i, p := range packages {
		field := "packages[" + strconv.Itoa(i) + "]."
		ecosystem := strings.ToLower(strings.TrimSpace(p.Ecosystem))
		if !slices.Contains(Ecosystems, ecosystem) {
			return nil, toolutil.ErrInvalidEnum(field+"ecosystem", p.Ecosystem, Ecosystems)
		}
		name, err := coordinate(field+"name", p.Name)
		if err != nil {
			return nil, err
		}
		version, err := coordinate(field+"version", p.Version)
		if err != nil {
			return nil, err
		}
		valid := CachedPackage{Ecosystem: ecosystem, Name: name, Version: version}
		if !seen[valid] {
			seen[valid] = true
			distinct = append(distinct, valid)
		}
	}
	if len(distinct) > maxCachedPackages {
		return nil, fmt.Errorf("packages must hold at most %d distinct packages, got %d: split them over several calls", maxCachedPackages, len(distinct))
	}
	return distinct, nil
}

// evaluateCacheRoute wraps the handler so an HTTP 404 becomes an
// informational result naming the two feature flags the route depends on.
func evaluateCacheRoute(client *gitlabclient.Client) toolutil.ActionRoute {
	return toolutil.RouteAction(client, EvaluateCache).WrapNotFound(func(params map[string]any) any {
		return notFoundOutput{ProjectID: projectIdentifier(params), Cache: true}
	})
}

// evaluateCacheSpec returns the spec of the evaluation of cached packages,
// read-only for the reason [ActionSpecs] gives for a single package.
func evaluateCacheSpec(client *gitlabclient.Client) toolutil.ActionSpec {
	return toolutil.NewReadActionSpec("dependency_firewall_evaluate_cache", evaluateCacheRoute(client), toolutil.ActionSpecOptions{
		Aliases: []string{
			evaluateCacheToolName,
			"evaluate cached packages against the dependency firewall",
			"check many packages against policy",
			"dependency firewall verdict for a ci cache",
		},
		Tags:           []string{"project", "security", "dependency_firewall", "supply_chain", "policy"},
		Usage:          "Evaluate up to 1000 package coordinates, such as those a CI/CD job restored from its cache, against a project's Dependency Firewall policies in one call. For one package use " + ActionEvaluate + ". The call installs nothing. GitLab counts each distinct package as one evaluation against the limit it shares with " + ActionEvaluate + ", 5000 a minute for one user in one project. GitLab 19.7 and later, while the " + CacheFeatureFlag + " feature flag is on.",
		RelatedActions: []string{ActionEvaluate, "project.dependency_firewall_enablement", "project.get"},
		InputSchemaOverrides: []toolutil.InputSchemaOverride{
			toolutil.SchemaEnumOverride("packages.ecosystem", Ecosystems...),
		},
		ParameterGuidance: map[string]toolutil.ParameterGuidance{
			"project_id": {
				SemanticRole:   "scope_project",
				ValueSource:    "Project ID or path whose Dependency Firewall policies decide the verdict.",
				ExampleBinding: `params.project_id:"group/project"`,
			},
			"packages": {
				SemanticRole:   "package_coordinates",
				ValueSource:    "One entry per package with its ecosystem, name and exact version, as a lockfile or the cache directory lists them.",
				ExampleBinding: `params.packages:[{"ecosystem":"npm","name":"lodash","version":"4.17.21"}]`,
			},
		},
		OpenWorld:    true,
		Edition:      "premium",
		OwnerPackage: "dependencyfirewall",
		IndividualTool: toolutil.IndividualToolSpec{
			Name:        evaluateCacheToolName,
			Title:       toolutil.TitleFromName(evaluateCacheToolName),
			Description: "Evaluate up to 1000 package coordinates against a project's Dependency Firewall policies (Premium, experimental). Returns: the strictest outcome, how many packages were evaluated and each one a policy warned about or blocked. See also: gitlab_project_dependency_firewall_evaluate.",
		},
	})
}

// FormatEvaluateCacheMarkdown renders the verdict on a set of packages, with
// a table of the ones a policy matched.
func FormatEvaluateCacheMarkdown(out EvaluateCacheOutput) string {
	var b strings.Builder
	c := toolutil.NewCard(&b, "Dependency Firewall Cache Evaluation")
	writeOutcome(c, out.Outcome)
	c.Count("Packages evaluated", out.Evaluated)
	if len(out.Findings) > 0 {
		table := c.Table("Findings", "Package", "Version", "Ecosystem", "Outcome", "Reason")
		for _, f := range out.Findings {
			table.Row(
				toolutil.EscapeMdTableCell(f.Name),
				toolutil.EscapeMdTableCell(f.Version),
				toolutil.EscapeMdTableCell(f.Ecosystem),
				toolutil.EscapeMdTableCell(f.Outcome),
				toolutil.EscapeMdTableCell(f.Reason),
			)
		}
	}
	c.End(
		"A package the findings leave out matched no policy rule, which is not a statement that GitLab holds vulnerability or license data for it",
		toolutil.HintAction(ActionEvaluate, "evaluate another version of one package"),
	)
	return b.String()
}
