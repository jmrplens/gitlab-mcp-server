// Copyright (c) 2026 José M. Requena Plens
// SPDX-License-Identifier: MIT

//go:build e2e

// admin_cluster_agent_urls_test.go covers the URL configuration of an agent
// for Kubernetes, the Ultimate feature that makes an agent receptive: GitLab
// connects to it at the URL the configuration names rather than waiting for
// it to connect in. GitLab serves the routes only while the application
// setting receptive_cluster_agents_enabled is on, which it is not by default,
// so the scenario turns it on for its length and puts it back.

package ee

import (
	"context"
	"testing"

	gl "gitlab.com/gitlab-org/api/client-go/v3"

	"github.com/jmrplens/gitlab-mcp-server/v3/internal/edition"
	"github.com/jmrplens/gitlab-mcp-server/v3/internal/tools/clusteragents"
	"github.com/jmrplens/gitlab-mcp-server/v3/test/e2e/internal/fixture"
	"github.com/jmrplens/gitlab-mcp-server/v3/test/e2e/internal/harness"
)

// receptiveAgentURL is the address a configuration names. GitLab stores it and
// connects to it only once an agent is deployed there, which none is.
const receptiveAgentURL = "grpcs://agent.e2e.invalid:443"

// enableReceptiveAgents turns the receptive_cluster_agents_enabled
// application setting on for the length of the test, restoring the value it
// found, and returns once every GitLab process serves it: a process still
// holding the setting off in its settings cache answers the routes 404, which
// a list right after a create met on a complete run.
func enableReceptiveAgents(e *harness.Env) {
	e.T.Helper()
	settings, _, err := e.Client().GL().Settings.GetSettings(gl.WithContext(e.Ctx))
	if err != nil {
		e.T.Fatalf("reading the application settings: %v", err)
	}
	if settings.ReceptiveClusterAgentsEnabled {
		return
	}
	on, off := true, false
	if _, _, err = e.Client().GL().Settings.UpdateSettings(&gl.UpdateSettingsOptions{ReceptiveClusterAgentsEnabled: &on}, gl.WithContext(e.Ctx)); err != nil {
		e.T.Fatalf("enabling receptive cluster agents: %v", err)
	}
	e.Defer("receptive cluster agents restored", func(ctx context.Context) error {
		_, _, restoreErr := e.Client().GL().Settings.UpdateSettings(&gl.UpdateSettingsOptions{ReceptiveClusterAgentsEnabled: &off}, gl.WithContext(ctx))
		return restoreErr
	})
	if err = awaitSettingsCache(e.Ctx); err != nil {
		e.T.Fatalf("waiting for receptive cluster agents to be on everywhere: %v", err)
	}
}

// TestAdminClusterAgentURLConfigs_Lifecycle registers an agent and, on every
// surface, gives it a URL configuration with JWT authentication, finds it in
// the list, reads it with the public key GitLab generated, deletes it and
// sees the list empty again.
func TestAdminClusterAgentURLConfigs_Lifecycle(t *testing.T) {
	e := harness.New(t, harness.Needs(harness.Tier(edition.Ultimate), harness.NeedAdmin), harness.Locks(harness.LockInstanceGlobal))
	enableReceptiveAgents(e)

	harness.SurfacesWith(e, func(e *harness.Env) fixture.Project {
		return fixture.NewProject(e, fixture.WithNamePrefix("adm-agenturl"))
	}, func(e *harness.Env, surface harness.Surface, project fixture.Project) {
		s := e.On(surface)
		agent := harness.Do[clusteragents.AgentItem](s, actionAdminClusterAgentRegister, map[string]any{"project_id": project.IDParam(), "name": "e2e-receptive"})
		e.Defer("cluster agent deleted", func(ctx context.Context) error {
			_, err := harness.Undo[any](ctx, s, actionAdminClusterAgentDelete, map[string]any{"project_id": project.IDParam(), "agent_id": agent.ID})
			return err
		})
		scope := map[string]any{"project_id": project.IDParam(), "agent_id": agent.ID}

		created := harness.Do[clusteragents.URLConfigOutput](s, actionAdminClusterAgentURLCreate, withParams(scope, map[string]any{"url": receptiveAgentURL}))
		if created.ID == 0 || created.AgentID != agent.ID || created.URL != receptiveAgentURL || created.PublicKey == "" {
			e.T.Fatalf("%s answered %+v, want a JWT configuration of agent %d with a generated public key", actionAdminClusterAgentURLCreate, created, agent.ID)
		}
		listed := harness.Do[clusteragents.URLConfigListOutput](s, actionAdminClusterAgentURLList, scope)
		if len(listed.URLConfigurations) != 1 || listed.URLConfigurations[0].ID != created.ID {
			e.T.Errorf("%s answered %+v, want configuration %d", actionAdminClusterAgentURLList, listed.URLConfigurations, created.ID)
		}
		named := withParams(scope, map[string]any{"url_configuration_id": created.ID})
		if got := harness.Do[clusteragents.URLConfigOutput](s, actionAdminClusterAgentURLGet, named); got.ID != created.ID || got.PublicKey != created.PublicKey {
			e.T.Errorf("%s answered %+v, want configuration %d", actionAdminClusterAgentURLGet, got, created.ID)
		}
		if deleted := harness.Do[clusteragents.URLConfigDeleteOutput](s, actionAdminClusterAgentURLDelete, named); !deleted.Success {
			e.T.Errorf("%s answered %+v, want success", actionAdminClusterAgentURLDelete, deleted)
		}
		if after := harness.Do[clusteragents.URLConfigListOutput](s, actionAdminClusterAgentURLList, scope); len(after.URLConfigurations) != 0 {
			e.T.Errorf("%s answered %d configuration(s) after the delete, want none", actionAdminClusterAgentURLList, len(after.URLConfigurations))
		}
	})
}
