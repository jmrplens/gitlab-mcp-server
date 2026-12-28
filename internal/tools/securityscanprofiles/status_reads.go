// Copyright (c) 2026 José M. Requena Plens
// SPDX-License-Identifier: MIT

package securityscanprofiles

import (
	"context"
	"errors"
	"fmt"
	"strings"
	"time"

	gl "gitlab.com/gitlab-org/api/client-go/v3"

	gitlabclient "github.com/jmrplens/gitlab-mcp-server/v3/internal/gitlab"
	"github.com/jmrplens/gitlab-mcp-server/v3/internal/toolutil"
)

// client-go's list selects a status and the ID, name and scan type of its
// profile. The two documents below select the rest, each named for the release
// that serves everything in it: 19.0 is the first to serve the statuses at
// all, and 19.7 the first to serve every setting of a trigger.
//
// GitLab refuses a whole document for one field it does not have, so the
// newest is sent first and the other only when GitLab says a field of it does
// not exist (see [toolutil.ErrGraphQLFieldNotServed]).

const (
	// statusesHead opens both documents with what GitLab 19.0 serves.
	statusesHead = `
query($fullPath: ID!) {
  project(fullPath: $fullPath) {
    scanProfileStatuses {
      status
      consecutiveFailureCount
      consecutiveSuccessCount
      lastScanAt
      buildId
      scanProfile {
        id
        name
        scanType
        description
        gitlabRecommended
        createdAt
        updatedAt
        triggers`

	// statusesTail closes both documents.
	statusesTail = `
      }
    }
  }
}`

	// statusesConfiguration is what 19.7 serves on top: how many projects the
	// profile covers and what each trigger is configured to do. The names are
	// GitLab's in the published configuration too, since which of them a
	// trigger has depends on the profile's scan type.
	statusesConfiguration = `
        projectCount
        triggerSettings {
          triggerType
          configuration {
            ... on AutoRemediationConfiguration {
              enabled
              severityLevel
              upgradePolicy
              openMergeRequestsLimit
              cooldown
              runnerTags
              batchUpdates
              maxUpdatesPerBatch
            }
            ... on BusinessLogicConfiguration {
              postReviewThreads
            }
            ... on DependencyScanningConfiguration {
              secureAnalyzersPrefix
              additionalCaCertBundle
              secureLogLevel
              excludedPaths
              includeDevDependencies
              maxDepth
              pipDependencyPath
              staticReachabilityEnabled
              enableManifestFallback
              pipcompileLockfileFileNamePattern
              pipManifestFileNamePattern
              enableVulnerabilityScan
              apiTimeout
              apiScanDownloadDelay
              mavenDependencyPluginVersion
              mavenArgs
              gradleCliOpts
              disabledResolutionJobs
              mavenResolutionImage
              gradleResolutionImage
              pythonResolutionImage
              pipIndexUrl
              pipExtraIndexUrl
              searchIgnoreHiddenDirs
              analyzerImageVersion
              runnerTags
            }
            ... on SastConfiguration {
              secureAnalyzersPrefix
              imageSuffix
              analyzerImageTag
              excludedAnalyzers
              excludedPaths
              advancedSastPartialScan
              gitlabAdvSastIncrScan
              runnerTags
            }
            ... on SecretDetectionConfiguration {
              secureAnalyzersPrefix
              imageSuffix
              historicScan
              logOptions
              excludedPaths
              rulesetGitReference
              runnerTags
            }
            ... on SastFalsePositiveConfiguration {
              severityLevel
              runMode
              cweClasses
            }
            ... on SastVulnerabilityResolutionConfiguration {
              severityLevel
              runMode
              cweClasses
              falsePositiveConfidence
              openMergeRequestsLimit
            }
            ... on SecretDetectionFalsePositiveConfiguration {
              severityLevel
              runMode
            }
            ... on VulnerabilityEnrichmentConfiguration {
              severityLevel
              runMode
            }
          }
        }`

	statusesQuery197 = statusesHead + statusesConfiguration + statusesTail
	statusesQuery190 = statusesHead + statusesTail
)

// profileNode190 is a profile as [statusesQuery190] selects it.
type profileNode190 struct {
	ID                string    `json:"id"`
	Name              string    `json:"name"`
	ScanType          string    `json:"scanType"`
	Description       string    `json:"description"`
	GitlabRecommended bool      `json:"gitlabRecommended"`
	CreatedAt         time.Time `json:"createdAt"`
	UpdatedAt         time.Time `json:"updatedAt"`
	Triggers          []string  `json:"triggers"`
}

// triggerNode is one trigger of a profile. Its configuration is one of nine
// objects, told apart by the profile's scan type and the trigger, and is
// passed on as GitLab wrote it; it is null for a scan type GitLab gives no
// typed configuration.
type triggerNode struct {
	TriggerType   string         `json:"triggerType"`
	Configuration map[string]any `json:"configuration"`
}

// profileNode197 is a profile as [statusesQuery197] selects it.
type profileNode197 struct {
	profileNode190
	ProjectCount    int           `json:"projectCount"`
	TriggerSettings []triggerNode `json:"triggerSettings"`
}

// statusNode is one status, whose profile is the shape its document selects.
type statusNode[P profileConverter] struct {
	Status                  string    `json:"status"`
	ConsecutiveFailureCount int       `json:"consecutiveFailureCount"`
	ConsecutiveSuccessCount int       `json:"consecutiveSuccessCount"`
	LastScanAt              time.Time `json:"lastScanAt"`
	BuildID                 string    `json:"buildId"`
	ScanProfile             P         `json:"scanProfile"`
}

// profileConverter is a decoded profile that knows its output.
type profileConverter interface {
	profile() ScanProfile
}

// profile converts what 19.0 serves of a profile.
func (n profileNode190) profile() ScanProfile {
	return ScanProfile{
		ID:                n.ID,
		Name:              n.Name,
		ScanType:          n.ScanType,
		Description:       n.Description,
		GitLabRecommended: n.GitlabRecommended,
		Triggers:          n.Triggers,
		CreatedAt:         toolutil.RFC3339(n.CreatedAt),
		UpdatedAt:         toolutil.RFC3339(n.UpdatedAt),
	}
}

// profile converts a profile with what 19.7 adds, leaving out of each
// configuration the settings GitLab answered as null, which are the ones the
// profile does not set.
func (n profileNode197) profile() ScanProfile {
	out := n.profileNode190.profile()
	out.ProjectCount = new(n.ProjectCount)
	for _, trigger := range n.TriggerSettings {
		setting := TriggerSetting{TriggerType: trigger.TriggerType}
		for name, value := range trigger.Configuration {
			if value == nil {
				continue
			}
			if setting.Configuration == nil {
				setting.Configuration = map[string]any{}
			}
			setting.Configuration[name] = value
		}
		out.TriggerSettings = append(out.TriggerSettings, setting)
	}
	return out
}

// output converts one status.
func (n statusNode[P]) output() ScanProfileStatus {
	_, buildID, _ := toolutil.ParseGID(n.BuildID)
	return ScanProfileStatus{
		Status:                  n.Status,
		ConsecutiveFailureCount: n.ConsecutiveFailureCount,
		ConsecutiveSuccessCount: n.ConsecutiveSuccessCount,
		LastScanAt:              toolutil.RFC3339(n.LastScanAt),
		BuildID:                 buildID,
		ScanProfile:             n.ScanProfile.profile(),
	}
}

// ListProjectStatuses returns the scan profile statuses for a project.
func ListProjectStatuses(ctx context.Context, client *gitlabclient.Client, input ListProjectStatusesInput) (ListProjectStatusesOutput, error) {
	if err := ctx.Err(); err != nil {
		return ListProjectStatusesOutput{}, err
	}
	fullPath := strings.TrimSpace(input.ProjectFullPath)
	if fullPath == "" {
		return ListProjectStatusesOutput{}, toolutil.ErrFieldRequired("project_full_path")
	}

	statuses, err := readStatuses[profileNode197](ctx, client, statusesQuery197, fullPath)
	if errors.Is(err, toolutil.ErrGraphQLFieldNotServed) {
		statuses, err = readStatuses[profileNode190](ctx, client, statusesQuery190, fullPath)
	}
	if errors.Is(err, toolutil.ErrGraphQLFieldNotServed) {
		return ListProjectStatusesOutput{}, toolutil.WrapErrWithHint(listOperation, err, "the action "+needsStatuses)
	}
	if err != nil {
		return ListProjectStatusesOutput{}, err
	}
	return ListProjectStatusesOutput{ProjectFullPath: fullPath, Statuses: statuses}, nil
}

// readStatuses sends document and decodes each profile as P, the shape it
// selects. A project GitLab does not find, or does not show the caller, is
// null, which is client-go's not-found too, and a caller who may not read the
// statuses is answered null in their place, which read as an empty list would
// say the project carries no profile. A request that failed over HTTP, and a
// document GitLab refused with its own reason, say nothing of the path, so
// neither carries a hint about it.
func readStatuses[P profileConverter](ctx context.Context, client *gitlabclient.Client, document, fullPath string) ([]ScanProfileStatus, error) {
	var resp struct {
		Data struct {
			Project *struct {
				ScanProfileStatuses []statusNode[P] `json:"scanProfileStatuses"`
			} `json:"project"`
		} `json:"data"`
		Errors []toolutil.GraphQLError `json:"errors"`
	}
	_, err := client.GL().GraphQL.Do(gl.GraphQLQuery{
		Query:     document,
		Variables: map[string]any{"fullPath": fullPath},
	}, &resp, gl.WithContext(ctx))
	if err != nil {
		return nil, toolutil.WrapErrWithMessage(listOperation, err)
	}
	if refusal := toolutil.GraphQLTopLevelError(listOperation, resp.Errors); refusal != nil {
		return nil, refusal
	}
	if resp.Data.Project == nil {
		return nil, toolutil.WrapErrWithHint(listOperation, gl.ErrNotFound,
			fmt.Sprintf("verify project_full_path %q is the full namespace/project path (not a numeric ID)", fullPath))
	}
	if resp.Data.Project.ScanProfileStatuses == nil {
		return nil, fmt.Errorf("%s: GitLab answered null in place of the statuses of project %q. That is what it answers a caller without the Developer or Security Manager role on it, or without an Ultimate license", listOperation, fullPath)
	}
	out := make([]ScanProfileStatus, 0, len(resp.Data.Project.ScanProfileStatuses))
	for _, status := range resp.Data.Project.ScanProfileStatuses {
		out = append(out, status.output())
	}
	return out, nil
}
