// Copyright (c) 2026 José M. Requena Plens
// SPDX-License-Identifier: MIT

//go:build e2e

// terraform_module.go publishes a Terraform module to a project's module
// registry, which no MCP action can do: the registry takes a module as the
// raw archive terraform's own publishing tools put, so a scenario that
// downloads one needs it published first.

package fixture

import (
	"archive/tar"
	"bytes"
	"compress/gzip"
	"context"
	"fmt"
	"net/http"

	gl "gitlab.com/gitlab-org/api/client-go/v3"

	gitlabclient "github.com/jmrplens/gitlab-mcp-server/v3/internal/gitlab"
	"github.com/jmrplens/gitlab-mcp-server/v3/test/e2e/internal/harness"
)

// What the Terraform module fixture is published as. A module is addressed
// by its name and system inside a namespace, and every attempt gets a group
// of its own, so both may be literals.
const (
	TerraformModuleName    = "e2e-module"
	TerraformModuleSystem  = "local"
	TerraformModuleVersion = "1.0.0"
)

// terraformModuleMainTF is the one file the module's archive holds.
const terraformModuleMainTF = "output \"e2e\" {\n  value = \"gitlab-mcp-server\"\n}\n"

// TerraformModule is a module version published to a project's registry,
// with the archive it was published as, which a download is compared with.
type TerraformModule struct {
	Name    string
	System  string
	Version string
	Archive []byte
}

// NewTerraformModule publishes the fixture module to the project's registry.
// The project's deletion takes the module with it, so nothing more is
// registered.
func NewTerraformModule(e *harness.Env, project Project) TerraformModule {
	e.T.Helper()

	archive, err := terraformModuleArchive()
	if err != nil {
		e.T.Fatalf("building the Terraform module archive: %v", err)
	}
	module := TerraformModule{Name: TerraformModuleName, System: TerraformModuleSystem, Version: TerraformModuleVersion, Archive: archive}
	if _, err = retryTransient(e, "publish Terraform module "+module.Name, createRetries, func() (struct{}, error) {
		return struct{}{}, publishTerraformModule(e.Ctx, e.Client(), project.ID, module)
	}); err != nil {
		e.T.Fatalf("publishing Terraform module %s/%s to project %d: %v", module.Name, module.System, project.ID, err)
	}
	return module
}

// publishTerraformModule puts the archive as the body of the registry's
// upload route, the request terraform's publishing tools send, which no
// client-go method speaks.
func publishTerraformModule(ctx context.Context, client *gitlabclient.Client, projectID int64, module TerraformModule) error {
	path := fmt.Sprintf("projects/%d/packages/terraform/modules/%s/%s/%s/file",
		projectID, gl.PathEscape(module.Name), gl.PathEscape(module.System), gl.PathEscape(module.Version))
	req, err := client.GL().NewRequest(http.MethodPut, path, nil, []gl.RequestOptionFunc{gl.WithContext(ctx)})
	if err != nil {
		return fmt.Errorf("building the upload of module %s: %w", module.Name, err)
	}
	if err = req.SetBody(module.Archive); err != nil {
		return fmt.Errorf("attaching the archive of module %s: %w", module.Name, err)
	}
	req.Header.Set("Content-Type", "application/octet-stream")
	_, err = client.GL().Do(req, nil)
	return err
}

// terraformModuleArchive is the gzipped tarball of the module's one file.
func terraformModuleArchive() ([]byte, error) {
	var buf bytes.Buffer
	zipped := gzip.NewWriter(&buf)
	archive := tar.NewWriter(zipped)
	header := &tar.Header{Name: "main.tf", Mode: 0o644, Size: int64(len(terraformModuleMainTF)), Typeflag: tar.TypeReg}
	if err := archive.WriteHeader(header); err != nil {
		return nil, fmt.Errorf("writing the archive: %w", err)
	}
	if _, err := archive.Write([]byte(terraformModuleMainTF)); err != nil {
		return nil, fmt.Errorf("writing the archive: %w", err)
	}
	if err := archive.Close(); err != nil {
		return nil, fmt.Errorf("closing the archive: %w", err)
	}
	if err := zipped.Close(); err != nil {
		return nil, fmt.Errorf("compressing the archive: %w", err)
	}
	return buf.Bytes(), nil
}
