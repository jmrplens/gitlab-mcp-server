// Copyright (c) 2026 José M. Requena Plens
// SPDX-License-Identifier: MIT

//go:build e2e

// terraform_module_test.go drives the Terraform module fixture against the
// stub: the upload to the registry route, the archive it carries, and a
// refusal surfaced as the fixture's error.

package fixture

import (
	"archive/tar"
	"bytes"
	"compress/gzip"
	"io"
	"net/http"
	"strings"
	"testing"
)

// terraformModuleUploadRoute is where the stub takes the fixture's upload.
const terraformModuleUploadRoute = "/api/v4/projects/9/packages/terraform/modules/" + TerraformModuleName + "/" +
	TerraformModuleSystem + "/" + TerraformModuleVersion + "/file"

// TestNewTerraformModule_Published_PutsTheArchive drives the builder against
// the stub: one PUT of the archive to the project's registry, and the module
// it answers with the archive a download is compared with.
func TestNewTerraformModule_Published_PutsTheArchive(t *testing.T) {
	stub, e := detachedStub(t)
	stub.answers(http.MethodPut, terraformModuleUploadRoute, stubCreated(map[string]any{"message": "201 Created"}))

	got := NewTerraformModule(e, Project{ID: 9})

	if got.Name != TerraformModuleName || got.System != TerraformModuleSystem || got.Version != TerraformModuleVersion || len(got.Archive) == 0 {
		t.Errorf("NewTerraformModule() = %+v, want the fixture module with its archive", got)
	}
	requireSent(t, stub, "PUT "+terraformModuleUploadRoute)
}

// TestPublishTerraformModule_Refused_IsTheError checks that an upload GitLab
// refuses is the fixture's error.
func TestPublishTerraformModule_Refused_IsTheError(t *testing.T) {
	stub, client := newStubGitLab(t)
	stub.answers(http.MethodPut, terraformModuleUploadRoute, stubRefusal(http.StatusForbidden, "403 Forbidden"))

	module := TerraformModule{Name: TerraformModuleName, System: TerraformModuleSystem, Version: TerraformModuleVersion, Archive: []byte("x")}
	if err := publishTerraformModule(t.Context(), client, 9, module); err == nil || !strings.Contains(err.Error(), "403") {
		t.Errorf("publishTerraformModule() error = %v, want GitLab's refusal", err)
	}
}

// TestTerraformModuleArchive_HoldsMainTF checks that the archive is the
// gzipped tarball of the module's main.tf.
func TestTerraformModuleArchive_HoldsMainTF(t *testing.T) {
	archive, err := terraformModuleArchive()
	if err != nil {
		t.Fatalf("terraformModuleArchive() error = %v", err)
	}
	zipped, err := gzip.NewReader(bytes.NewReader(archive))
	if err != nil {
		t.Fatalf("the archive is not gzipped: %v", err)
	}
	reader := tar.NewReader(zipped)
	header, err := reader.Next()
	if err != nil || header.Name != "main.tf" {
		t.Fatalf("first entry = %+v (%v), want main.tf", header, err)
	}
	content, _ := io.ReadAll(reader)
	if string(content) != terraformModuleMainTF {
		t.Errorf("main.tf = %q, want %q", content, terraformModuleMainTF)
	}
}
