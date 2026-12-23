// Copyright (c) 2026 José M. Requena Plens
// SPDX-License-Identifier: MIT

package cicatalog

import (
	"context"
	"fmt"
	"net/http"

	gl "gitlab.com/gitlab-org/api/client-go/v3"

	gitlabclient "github.com/jmrplens/gitlab-mcp-server/v3/internal/gitlab"
	"github.com/jmrplens/gitlab-mcp-server/v3/internal/toolutil"
)

// publishPathFormat is the route the publish action sends, a POST with the
// project's escaped ID or path in its one segment.
const publishPathFormat = "projects/%s/catalog/publish"

// componentTypes are the values GitLab accepts for a component's
// component_type, the keys of the component_type enum of
// Ci::Catalog::Resources::Component. GitLab refuses a component without one.
var componentTypes = []string{"template"}

// PublishComponent is one component a caller hands GitLab in the publish
// metadata, in place of the ones GitLab would read from the repository.
type PublishComponent struct {
	Name          string         `json:"name" jsonschema:"Component name, as the include path names it: the file name under templates/ without its extension, or the name of the directory under templates/ that holds the component's template file,required"`
	Spec          map[string]any `json:"spec,omitempty" jsonschema:"The component's spec header as an object, the keys the YAML header above its --- separator holds, such as inputs. GitLab validates it against its component spec schema"`
	ComponentType string         `json:"component_type" jsonschema:"Component type: template, the one type GitLab accepts,required"`
}

// PublishMetadata is the metadata GitLab takes with a publish. Without
// components GitLab reads them from the repository at the release's commit,
// which is what a caller with no reason to override them wants. It is the
// request body too, where a list left out and an empty one are different
// requests, hence omitzero.
type PublishMetadata struct {
	Components []PublishComponent `json:"components,omitzero" jsonschema:"The release's components, each with its name, spec and type. Omit to have GitLab read them from the templates directory at the release's commit, which is what a caller should do unless it means to publish other component metadata than the repository holds. An empty list publishes a version with no components"`
}

// PublishInput names the component project and the release to publish as a
// version of the CI/CD Catalog.
type PublishInput struct {
	ProjectID toolutil.StringOrInt `json:"project_id" jsonschema:"Project ID or path of the component project, which must already be a CI/CD Catalog resource,required"`
	Version   string               `json:"version" jsonschema:"Tag of the existing release to publish, which becomes the catalog version and must be a semantic version such as 1.0.0,required"`
	Metadata  *PublishMetadata     `json:"metadata,omitempty" jsonschema:"Metadata for the release. Omit it, or leave out its components, to have GitLab read the components from the repository"`
}

// PublishOutput is what GitLab's API::Entities::Ci::Catalog::Resources::Version
// exposes of the version it published: the catalog page of the resource.
type PublishOutput struct {
	toolutil.HintableOutput
	CatalogURL string `json:"catalog_url"`
}

// publishRequest is the body of the publish, which NewRequest encodes as JSON.
// GitLab requires the metadata key even when it holds nothing, so it is never
// omitted: an empty object is what asks GitLab to read the components itself.
type publishRequest struct {
	Version  string          `json:"version"`
	Metadata PublishMetadata `json:"metadata"`
}

// publishResponse decodes what the route answers.
type publishResponse struct {
	CatalogURL string `json:"catalog_url"`
}

// Publish publishes an existing release of a component project as a version
// of the CI/CD Catalog. client-go has no method for the route, so the request
// is built here.
//
// GitLab mounts the route for the CLI tools that publish from a release job
// with a job token, and serves it to a personal access token as well: the
// publisher needs the Developer role, the right to create the release's tag,
// and to be the release's author, since GitLab records the version as
// published by the release's author and refuses any other user.
//
// A release already published is refused with 422 up to GitLab 19.6. From
// 19.7 the route answers it with the version it has, unless the instance
// enables ci_release_cli_catalog_publish_option, under which the second
// publish is still refused.
func Publish(ctx context.Context, client *gitlabclient.Client, input PublishInput) (PublishOutput, error) {
	const op = "ci_catalog_publish"
	if input.ProjectID == "" {
		return PublishOutput{}, toolutil.WrapErrWithMessage(op, toolutil.ErrFieldRequired("project_id"))
	}
	if input.Version == "" {
		return PublishOutput{}, toolutil.WrapErrWithMessage(op, toolutil.ErrFieldRequired("version"))
	}
	body := publishRequest{Version: input.Version}
	if input.Metadata != nil {
		body.Metadata = *input.Metadata
	}
	path := fmt.Sprintf(publishPathFormat, gl.PathEscape(string(input.ProjectID)))
	req, err := client.GL().NewRequest(http.MethodPost, path, body, []gl.RequestOptionFunc{gl.WithContext(ctx)})
	if err != nil {
		return PublishOutput{}, toolutil.WrapErrWithMessage(op, err)
	}
	var published publishResponse
	if _, err = client.GL().Do(req, &published); err != nil {
		return PublishOutput{}, publishError(op, err)
	}
	return PublishOutput{CatalogURL: published.CatalogURL}, nil
}

// publishError names what the caller can change for each refusal the route
// answers. GitLab's own message rides along in every case, which is what
// tells a 422 about a draft resource from one about a release already
// published.
func publishError(op string, err error) error {
	switch {
	case toolutil.IsPermissionRefusal(err):
		return toolutil.WrapErrWithHint(op, err,
			"publishing a catalog version needs the Developer role and the right to create the release's tag, which a protected tag can withhold. A fine-grained token needs publish_catalog_version on the project")
	case toolutil.IsHTTPStatus(err, http.StatusUnprocessableEntity):
		return toolutil.WrapErrWithHint(op, err,
			"GitLab publishes a release only once, only on a project that is a CI/CD Catalog resource with a description, a README.md and at least one component under templates/ at the release's commit, and only for the user who authored the release. Check the resource with ci_catalog.get")
	}
	return toolutil.WrapErrWithStatusHint(op, err, http.StatusNotFound,
		"verify the project with project.get and that a release stands on the tag with release.get. Publish takes the tag of an existing release")
}
