// Copyright (c) 2026 José M. Requena Plens
// SPDX-License-Identifier: MIT

package packageformats

import (
	"context"
	"errors"
	"fmt"
	"net/url"
	"strings"

	gitlabclient "github.com/jmrplens/gitlab-mcp-server/v3/internal/gitlab"
	"github.com/jmrplens/gitlab-mcp-server/v3/internal/toolutil"
)

// The two routes of a module version in the instance's Terraform module
// registry, a top-level group's namespace in their first segment. The first
// answers where the archive is, the second serves it
// (lib/api/terraform/modules/v1/namespace_packages.rb).
const (
	terraformNamespaceLocationPath = "packages/terraform/modules/v1/%s/%s/%s/%s/download"
	terraformNamespaceFilePath     = "packages/terraform/modules/v1/%s/%s/%s/%s/file"
)

// opTerraformNamespace is the operation the namespace download wraps its
// errors with.
const opTerraformNamespace = "package_group_terraform_module_download"

// terraformGetHeader is the header the location route, and a project's module
// download asked for the location, answer with.
const terraformGetHeader = "X-Terraform-Get"

// The hints a refused namespace download carries. The location route reads a
// personal, deploy or job token as a Bearer alone, so an OAuth session's
// token is refused there, and it mints the archive's token only for a token
// it resolved.
const (
	hintNamespaceUnauthorized = "the module registry's location route reads a personal, deploy or job token as a Bearer alone, so an OAuth session is refused; connect with a personal access token that has read_api or read_package_registry and can read the module's project"
	hintNamespaceNotFound     = "GitLab answers 404 for a module, a version or a namespace it does not find alike; module_namespace is the top-level group whose path the module's project sits under, and package.list on that project lists the module and its versions"
	hintNamespaceNoToken      = "GitLab named the archive without the token it mints for it, which it does only for a personal, deploy or job token it resolved as a Bearer; connect with a personal access token"
)

// GroupTerraformModuleInput names one version of a module in the instance's
// Terraform module registry, which files the modules of every project under
// a top-level group in that group's namespace.
type GroupTerraformModuleInput struct {
	ModuleNamespace toolutil.StringOrInt `json:"module_namespace" jsonschema:"ID or path of the top-level group whose namespace holds the module (the first part of a module source such as gitlab.example.com/my-group/infra/aws),required"`
	ModuleName      string               `json:"module_name"      jsonschema:"The module name, such as infra,required"`
	ModuleSystem    string               `json:"module_system"    jsonschema:"The module's provider system, such as aws,required"`
	ModuleVersion   string               `json:"module_version"   jsonschema:"The module version, a semantic version such as 1.0.0,required"`
}

// registryTokenQuery is the query the archive route authenticates by: the
// token the location route minted for it.
type registryTokenQuery struct {
	Token string `url:"token"`
}

// GroupTerraformModuleDownload downloads one version of a module from the
// instance's Terraform module registry, in the two requests terraform init
// sends: GET .../:module_version/download with the token as a Bearer, which
// answers the archive's location in X-Terraform-Get with a short-lived
// token minted for it, then GET .../:module_version/file with that token,
// the only credential the archive route reads. Only the token is taken from
// the location: the path of the second request is built from the same
// checked coordinates, never followed. The token is a credential minted from
// the caller's own, so it reaches neither the output nor an error.
func GroupTerraformModuleDownload(ctx context.Context, client *gitlabclient.Client, input GroupTerraformModuleInput) (DownloadOutput, error) {
	namespace, name, system, version, err := namespaceModuleCoordinates(ctx, input)
	if err != nil {
		return DownloadOutput{}, err
	}
	//gitlab:request mandatory: the location route mints the token the archive route reads, the only credential it accepts, so it runs before the archive on every call
	_, resp, err := fetch(ctx, client, fmt.Sprintf(terraformNamespaceLocationPath, namespace, name, system, version),
		fetchOptions{op: opTerraformNamespace, options: bearerAuth(client), unauthorized: hintNamespaceUnauthorized, notFound: hintNamespaceNotFound})
	if err != nil {
		return DownloadOutput{}, err
	}
	token := locationToken(resp.Header.Get(terraformGetHeader))
	if token == "" {
		return DownloadOutput{}, fmt.Errorf("%s: %s", opTerraformNamespace, hintNamespaceNoToken)
	}
	//gitlab:request mandatory: the archive route serves the module's bytes, the answer of the action, with the token the location route minted
	out, err := download(ctx, client, fmt.Sprintf(terraformNamespaceFilePath, namespace, name, system, version),
		input.ModuleName+"-"+input.ModuleSystem+"-"+input.ModuleVersion+".tgz",
		fetchOptions{op: opTerraformNamespace, query: registryTokenQuery{Token: token}, secretQuery: true, notFound: hintNamespaceNotFound})
	if err != nil {
		return DownloadOutput{}, err
	}
	out.Location = ""
	return out, nil
}

// namespaceModuleCoordinates escapes a module's namespace, name, system and
// version, each one segment but the version, which the route reads as a
// wildcard.
func namespaceModuleCoordinates(ctx context.Context, input GroupTerraformModuleInput) (namespace, name, system, version piece, err error) {
	if ctxErr := ctx.Err(); ctxErr != nil {
		return piece{}, piece{}, piece{}, piece{}, ctxErr
	}
	if namespace, err = segment(opTerraformNamespace, "module_namespace", input.ModuleNamespace.String()); err != nil {
		return piece{}, piece{}, piece{}, piece{}, err
	}
	if name, err = segment(opTerraformNamespace, "module_name", input.ModuleName); err != nil {
		return piece{}, piece{}, piece{}, piece{}, err
	}
	if system, err = segment(opTerraformNamespace, "module_system", input.ModuleSystem); err != nil {
		return piece{}, piece{}, piece{}, piece{}, err
	}
	version, err = segments(opTerraformNamespace, "module_version", input.ModuleVersion)
	return namespace, name, system, version, err
}

// locationToken reads the token query value of the location GitLab named,
// empty when it names none or does not parse.
func locationToken(location string) string {
	parsed, err := url.Parse(strings.TrimSpace(location))
	if err != nil {
		return ""
	}
	return parsed.Query().Get("token")
}

// withoutQuery drops the query from the URL a transport error names, which
// net/http renders whole and which carries the minted token on the archive
// route. GitLab's own refusals name the path alone. It edits the error in
// place, so it runs before anything renders the error into a wrapping's
// text: [refusal] calls it first for a request whose query is secret.
func withoutQuery(err error) error {
	if urlErr, ok := errors.AsType[*url.Error](err); ok {
		if parsed, parseErr := url.Parse(urlErr.URL); parseErr == nil {
			parsed.RawQuery = ""
			urlErr.URL = parsed.String()
		} else {
			urlErr.URL = toolutil.RedactedPlaceholder
		}
	}
	return err
}
