// Copyright (c) 2026 José M. Requena Plens
// SPDX-License-Identifier: MIT

package cicatalog

import (
	"context"
	"errors"
	"fmt"

	gl "gitlab.com/gitlab-org/api/client-go/v3"

	gitlabclient "github.com/jmrplens/gitlab-mcp-server/v3/internal/gitlab"
	"github.com/jmrplens/gitlab-mcp-server/v3/internal/toolutil"
)

// ResourceItem represents a CI/CD Catalog resource summary.
type ResourceItem struct {
	ID                  string   `json:"id"`
	Name                string   `json:"name"`
	Description         string   `json:"description,omitempty"`
	Icon                string   `json:"icon,omitempty"`
	FullPath            string   `json:"full_path"`
	WebPath             string   `json:"web_path,omitempty"`
	StarCount           int      `json:"star_count"`
	StarrersPath        string   `json:"starrers_path,omitempty"`
	Last30DayUsageCount int      `json:"last_30_day_usage_count"`
	Archived            bool     `json:"archived"`
	Topics              []string `json:"topics,omitempty"`
	VerificationLevel   string   `json:"verification_level,omitempty"`
	VisibilityLevel     string   `json:"visibility_level,omitempty"`
	LatestReleasedAt    string   `json:"latest_released_at,omitempty"`
	LatestVersionName   string   `json:"latest_version_name,omitempty"`
}

// ResourceDetail extends ResourceItem with version and component information.
// The README is the latest version's, in its Markdown source and as GitLab
// renders it: GitLab resolves a version's README for one version per request,
// so the older versions listed here carry none. A call that names a version
// reads that one instead: it is the only one listed, the components and the
// README are its own, and no latest version is named.
type ResourceDetail struct {
	ResourceItem
	Readme     string          `json:"readme,omitempty"`
	ReadmeHTML string          `json:"readme_html,omitempty"`
	Versions   []VersionItem   `json:"versions,omitempty"`
	Components []ComponentItem `json:"components,omitempty"`

	// entriesNulled counts the versions, and the components of the versions
	// read, that GitLab answered null, which are left out and the card names.
	entriesNulled int
	// answerErrors is what GitLab's own errors beside the resource say, empty
	// for none. The card names them in place of the count, which speaks of
	// nulls GitLab did not explain.
	answerErrors string
}

// VersionItem represents a released version of a catalog resource.
type VersionItem struct {
	ID         string          `json:"id"`
	Name       string          `json:"name"`
	ReleasedAt string          `json:"released_at,omitempty"`
	CreatedAt  string          `json:"created_at,omitempty"`
	Semver     string          `json:"semver,omitempty"`
	Path       string          `json:"path,omitempty"`
	Author     *VersionAuthor  `json:"author,omitempty"`
	Commit     *VersionCommit  `json:"commit,omitempty"`
	Components []ComponentItem `json:"components,omitempty"`
}

// VersionAuthor is the user who published a version. The avatar URL is the
// one GitLab sends, which may be a path relative to the instance.
type VersionAuthor struct {
	ID        string `json:"id"`
	Username  string `json:"username"`
	Name      string `json:"name"`
	WebURL    string `json:"web_url"`
	AvatarURL string `json:"avatar_url,omitempty"`
}

// VersionCommit is the commit a version was released from.
type VersionCommit struct {
	SHA     string `json:"sha"`
	ShortID string `json:"short_id"`
	Title   string `json:"title,omitempty"`
	WebURL  string `json:"web_url"`
}

// ComponentItem represents a single CI/CD component within a catalog resource.
type ComponentItem struct {
	ID                  string      `json:"id"`
	Name                string      `json:"name"`
	Description         string      `json:"description,omitempty"`
	IncludePath         string      `json:"include_path"`
	Last30DayUsageCount *int        `json:"last_30_day_usage_count,omitempty"`
	Inputs              []InputItem `json:"inputs,omitempty"`
}

// InputItem represents an input parameter for a component.
//
// A default and the options are values of the input's own type, which GitLab
// sends as the JSON it is: a string, a number, a boolean or an array. They are
// published as that value rather than as its text, so a boolean input's false
// default reaches the caller as false.
type InputItem struct {
	Name        string      `json:"name"`
	Description string      `json:"description,omitempty"`
	Type        string      `json:"type,omitempty"`
	Required    bool        `json:"required"`
	Default     any         `json:"default,omitempty"`
	Options     any         `json:"options,omitempty"`
	Regex       string      `json:"regex,omitempty"`
	Rules       []InputRule `json:"rules,omitempty"`
}

// InputRule is a conditional rule of an input: when its expression holds,
// the input takes this default and offers these options instead.
type InputRule struct {
	If      string `json:"if,omitempty"`
	Default any    `json:"default,omitempty"`
	Options []any  `json:"options,omitempty"`
}

// GraphQL queries.
//
// GitLab refuses a whole document that names a field it does not have, so the
// newest field a document selects is the oldest release it works on. Measured
// against GitLab's versioned GraphQL references, the get document needs GitLab
// 18.10 (a component's description), as it did before it read the README
// source, the author, the commit and an input's rules (18.6 the newest of
// them), and the listing now needs 18.1 (a resource's archived flag) where it
// needed 18.10 for the components it read and dropped.
//
// Both documents select five fields GitLab's GraphQL reference still marks
// Status: Experiment, knowingly: a resource's webPath (16.1), latestReleasedAt
// (16.5), fullPath (16.11) and last30DayUsageCount (17.0), and a version's
// releasedAt (16.7), the last in the get alone. The rule the branch rules
// package states, that an experiment is left out because GitLab refuses a
// whole document once one is removed, is a rule for a field a document starts
// to select. These five were published before it was written, each is listed
// in every versioned reference from 16.11 (17.0 for last30DayUsageCount) to
// 19.4, and fullPath is the value the get action finds a resource by, so
// leaving them out would take published fields away to guard against a
// removal nothing in the releases since has pointed to. A catalog field that
// is an experiment and not yet selected is still left out.
//
// Both select the same fields of a catalog resource itself, written out in
// the listing's selection and in the get rather than joined from a shared
// fragment, because a constant expression has no statement a test can cover
// and the mutation gate reports every + in one as not covered.
// TestQueries_SelectTheSameResourceFields holds the two lists equal instead.

// queryListResources reads each resource and the name of its latest version,
// which is all a listing publishes of it. It used to select that version's
// rendered README and every component with its inputs as well, and drop them:
// measured on gitlab.com on 2026-09-26, a page of twenty resources was 3 MB
// and twenty seconds that way and is 13 KB and seven seconds this way, with
// the same latest versions.
//
// It names the filters GitLab has had since the 18.1 the selection needs. A
// newer one is on a document of its own in filters.go.
const queryListResources = `
query($search: String, $scope: CiCatalogResourceScope, $sort: CiCatalogResourceSort, $topics: [String!], $verificationLevel: CiCatalogResourceVerificationLevel, $first: Int, $after: String, $last: Int, $before: String) {
  ciCatalogResources(
    search: $search
    scope: $scope
    sort: $sort
    topics: $topics
    verificationLevel: $verificationLevel
    first: $first
    after: $after
    last: $last
    before: $before
  ) {` + listResourcesSelection

// listResourcesSelection is what every listing document reads, from the
// connection's opening brace to the end of the operation.
const listResourcesSelection = `
    nodes {
      id
      name
      description
      icon
      fullPath
      webPath
      starCount
      starrersPath
      last30DayUsageCount
      archived
      topics
      verificationLevel
      visibilityLevel
      latestReleasedAt
      versions(first: 1) {
        nodes {
          name
        }
      }
    }
    pageInfo {
      hasNextPage
      hasPreviousPage
      endCursor
      startCursor
    }
  }
}
`

// queryGetResource reads one resource with its last ten versions, and the
// latest version a second time, under an alias, for its README: GitLab
// resolves CiCatalogResourceVersion.readme for one version per request and
// answers the rest with an error, so the README cannot be asked of the ten.
// Measured on gitlab.com on 2026-09-26 the document scores 83 against the
// complexity limit of 200 GitLab allows an anonymous caller.
//
// Both connections take the version's name, which GitLab reads as no filter
// when the variable is absent, so a call naming one is answered with that
// version alone in each and its README with it.
const queryGetResource = `
query($id: CiCatalogResourceID, $fullPath: ID, $version: String) {
  ciCatalogResource(id: $id, fullPath: $fullPath) {` + getResourceFields + `
    versions(first: 10, name: $version) {` + getVersionSelection + `
    latestVersion: versions(first: 1, name: $version) {` + getReadmeSelection

// getResourceFields is what the get documents select of the resource itself.
const getResourceFields = `
    id
    name
    description
    icon
    fullPath
    webPath
    starCount
    starrersPath
    last30DayUsageCount
    archived
    topics
    verificationLevel
    visibilityLevel
    latestReleasedAt`

// getVersionSelection is what the get documents select of each version, to the
// end of the connection.
const getVersionSelection = `
      nodes {
        id
        name
        releasedAt
        createdAt
        semver {
          major
          minor
          patch
        }
        path
        author {
          id
          username
          name
          webUrl
          avatarUrl
        }
        commit {
          sha
          shortId
          title
          webUrl
        }
        components {
          nodes {
            id
            name
            description
            includePath
            last30DayUsageCount
            inputs {
              name
              description
              type
              required
              default
              options
              regex
              rules {
                if
                default
                options
              }
            }
          }
        }
      }
    }`

// getReadmeSelection is what the get documents read under the alias, to the
// end of the document.
const getReadmeSelection = `
      nodes {
        readme
        readmeHtml
      }
    }
  }
}
`

// GraphQL response structs.

// gqlInputRule decodes a conditional rule of an input. Its values are
// arbitrary JSON, so they decode into any.
type gqlInputRule struct {
	If      string `json:"if"`
	Default any    `json:"default"`
	Options []any  `json:"options"`
}

// gqlInput decodes an input. The default and the options are CiInputsValue,
// arbitrary JSON: a string pointer failed the whole call on the first boolean
// or number default, which the catalog's own components/sast carries.
type gqlInput struct {
	Name        string         `json:"name"`
	Description *string        `json:"description"`
	Type        *string        `json:"type"`
	Required    bool           `json:"required"`
	Default     any            `json:"default"`
	Options     any            `json:"options"`
	Regex       string         `json:"regex"`
	Rules       []gqlInputRule `json:"rules"`
}

type gqlComponent struct {
	ID                  string     `json:"id"`
	Name                string     `json:"name"`
	Description         *string    `json:"description"`
	IncludePath         string     `json:"includePath"`
	Last30DayUsageCount *int       `json:"last30DayUsageCount"`
	Inputs              []gqlInput `json:"inputs"`
}

// gqlVersionAuthor decodes the user who published a version.
type gqlVersionAuthor struct {
	ID        string `json:"id"`
	Username  string `json:"username"`
	Name      string `json:"name"`
	WebURL    string `json:"webUrl"`
	AvatarURL string `json:"avatarUrl"`
}

// gqlVersionCommit decodes the commit a version was released from.
type gqlVersionCommit struct {
	SHA     string `json:"sha"`
	ShortID string `json:"shortId"`
	Title   string `json:"title"`
	WebURL  string `json:"webUrl"`
}

type gqlVersion struct {
	ID         string            `json:"id"`
	Name       string            `json:"name"`
	ReleasedAt *string           `json:"releasedAt"`
	CreatedAt  *string           `json:"createdAt"`
	Semver     *gqlSemver        `json:"semver"`
	Path       *string           `json:"path"`
	Author     *gqlVersionAuthor `json:"author"`
	Commit     *gqlVersionCommit `json:"commit"`
	Components gqlComponentNodes `json:"components"`
}

// gqlVersionName decodes a version as the listing reads it: its name.
type gqlVersionName struct {
	Name string `json:"name"`
}

// gqlVersionNameNodes holds the one version a listing reads per resource.
//
// This and every other node list of the package decode their nodes as
// pointers, because the schema lets each be null and GitLab answers an item
// the credential may not read as null with no error: a version or a
// component, for a fine-grained token, since at 19.4.1 neither type declares a
// fine-grained permission. Decoded by value, a null became an item of zero
// values (issue 1103).
type gqlVersionNameNodes struct {
	Nodes []*gqlVersionName `json:"nodes"`
}

// gqlVersionReadme decodes the latest version's README, read under an alias
// because GitLab answers it for one version per request.
type gqlVersionReadme struct {
	Readme     *string `json:"readme"`
	ReadmeHTML *string `json:"readmeHtml"`
}

// gqlVersionReadmeNodes holds the latest version the alias reads.
type gqlVersionReadmeNodes struct {
	Nodes []*gqlVersionReadme `json:"nodes"`
}

// gqlSemver mirrors CiCatalogResourceSemver, which the schema models as a
// major/minor/patch object rather than a scalar. All three components are
// nullable in the schema, so they decode as pointers: a partial semver must
// not collapse into a misleading "0.0.0".
type gqlSemver struct {
	Major *int `json:"major"`
	Minor *int `json:"minor"`
	Patch *int `json:"patch"`
}

// gqlComponentNodes holds the component connection of a version.
type gqlComponentNodes struct {
	Nodes []*gqlComponent `json:"nodes"`
}

// gqlResourceFields are the fields of a catalog resource both documents
// select.
type gqlResourceFields struct {
	ID                  string   `json:"id"`
	Name                string   `json:"name"`
	Description         *string  `json:"description"`
	Icon                *string  `json:"icon"`
	FullPath            string   `json:"fullPath"`
	WebPath             string   `json:"webPath"`
	StarCount           int      `json:"starCount"`
	StarrersPath        string   `json:"starrersPath"`
	Last30DayUsageCount int      `json:"last30DayUsageCount"`
	Archived            bool     `json:"archived"`
	Topics              []string `json:"topics"`
	VerificationLevel   *string  `json:"verificationLevel"`
	VisibilityLevel     *string  `json:"visibilityLevel"`
	LatestReleasedAt    *string  `json:"latestReleasedAt"`
}

// gqlResourceListNode is a catalog resource as the listing selects it.
type gqlResourceListNode struct {
	gqlResourceFields
	Versions gqlVersionNameNodes `json:"versions"`
}

// gqlResourceNode is a catalog resource as the get document selects it.
type gqlResourceNode struct {
	gqlResourceFields
	Versions      gqlVersionNodes        `json:"versions"`
	LatestVersion *gqlVersionReadmeNodes `json:"latestVersion"`
}

// gqlVersionNodes holds a list of version nodes.
type gqlVersionNodes struct {
	Nodes []*gqlVersion `json:"nodes"`
}

// gqlCatalogConnection holds the paginated list of CI catalog resource nodes,
// as pointers for the reason [gqlVersionNameNodes] gives: at 19.4.1 a
// fine-grained token reads every resource of a page as null.
type gqlCatalogConnection struct {
	Nodes    []*gqlResourceListNode      `json:"nodes"`
	PageInfo toolutil.GraphQLRawPageInfo `json:"pageInfo"`
}

// item converts the fields both documents select into a [ResourceItem],
// extracting optional fields only when present, with the latest version's
// name the caller read.
func (n gqlResourceFields) item(latestVersionName string) ResourceItem {
	item := ResourceItem{
		ID:                  n.ID,
		Name:                n.Name,
		FullPath:            n.FullPath,
		WebPath:             n.WebPath,
		StarCount:           n.StarCount,
		StarrersPath:        n.StarrersPath,
		Last30DayUsageCount: n.Last30DayUsageCount,
		Archived:            n.Archived,
		Topics:              n.Topics,
		LatestVersionName:   latestVersionName,
	}
	if n.Description != nil {
		item.Description = *n.Description
	}
	if n.Icon != nil {
		item.Icon = *n.Icon
	}
	if n.VerificationLevel != nil {
		item.VerificationLevel = *n.VerificationLevel
	}
	if n.VisibilityLevel != nil {
		item.VisibilityLevel = *n.VisibilityLevel
	}
	if n.LatestReleasedAt != nil {
		item.LatestReleasedAt = *n.LatestReleasedAt
	}
	return item
}

// nodeToResourceItem converts a listed catalog resource into a
// [ResourceItem], naming its latest version when it has one.
func nodeToResourceItem(n gqlResourceListNode) ResourceItem {
	var latest string
	if newest := firstNode(n.Versions.Nodes); newest != nil {
		latest = newest.Name
	}
	return n.item(latest)
}

// nulledVersions counts the latest version of a listed resource when GitLab
// answered it null, alone or with the list or the connection that holds it.
func (n gqlResourceListNode) nulledVersions() int {
	return toolutil.HiddenNodes(n.Versions.Nodes)
}

// firstNode returns the first node of a list, or nil when the list is empty or
// GitLab answered its first node as null. A newest version answered null is
// not replaced by the one after it, which is not the newest.
func firstNode[T any](nodes []*T) *T {
	if len(nodes) == 0 {
		return nil
	}
	return nodes[0]
}

// nullEntries is the account of the versions and components GitLab answered
// null inside the resource read, and empty for none.
func (r ResourceDetail) nullEntries() string {
	return toolutil.GraphQLNullEntries("get_catalog_resource", "the resource's versions and components", r.entriesNulled)
}

// nodeToResourceDetail converts a catalog resource the get document read into
// a [ResourceDetail]: its versions, the latest version's components, and the
// latest version's README from the alias that reads it. A version GitLab
// answered as null is left out and counted, as is a component of one it read,
// and a list of either that is null itself, or the connection that holds it,
// counts as one.
func nodeToResourceDetail(n gqlResourceNode) ResourceDetail {
	var versions []VersionItem
	nulled := toolutil.HiddenNodes(n.Versions.Nodes)
	for _, v := range n.Versions.Nodes {
		if v == nil {
			continue
		}
		versions = append(versions, versionToItem(*v))
		nulled += toolutil.HiddenNodes(v.Components.Nodes)
	}
	newest := firstNode(n.Versions.Nodes)
	var latest string
	detail := ResourceDetail{Versions: versions, entriesNulled: nulled}
	// The newest version carries the component set shown at detail level,
	// since the schema moved it from the resource to its versions.
	if newest != nil {
		latest = versions[0].Name
		detail.Components = versions[0].Components
	}
	detail.ResourceItem = n.item(latest)
	if readme := latestReadme(n.LatestVersion); readme != nil {
		if readme.Readme != nil {
			detail.Readme = *readme.Readme
		}
		if readme.ReadmeHTML != nil {
			detail.ReadmeHTML = *readme.ReadmeHTML
		}
	}
	return detail
}

// latestReadme returns the latest version the alias read its README from, or
// nil when the alias came back null, empty, or with that version null.
func latestReadme(alias *gqlVersionReadmeNodes) *gqlVersionReadme {
	if alias == nil {
		return nil
	}
	return firstNode(alias.Nodes)
}

// versionToItem converts a raw GraphQL version node into a [VersionItem],
// flattening the semver object and the component connection.
func versionToItem(v gqlVersion) VersionItem {
	item := VersionItem{
		ID:         v.ID,
		Name:       v.Name,
		Components: convertComponents(v.Components.Nodes),
	}
	if v.ReleasedAt != nil {
		item.ReleasedAt = *v.ReleasedAt
	}
	if v.CreatedAt != nil {
		item.CreatedAt = *v.CreatedAt
	}
	if v.Semver != nil && v.Semver.Major != nil && v.Semver.Minor != nil && v.Semver.Patch != nil {
		item.Semver = fmt.Sprintf("%d.%d.%d", *v.Semver.Major, *v.Semver.Minor, *v.Semver.Patch)
	}
	if v.Path != nil {
		item.Path = *v.Path
	}
	if v.Author != nil {
		item.Author = &VersionAuthor{
			ID:        v.Author.ID,
			Username:  v.Author.Username,
			Name:      v.Author.Name,
			WebURL:    v.Author.WebURL,
			AvatarURL: v.Author.AvatarURL,
		}
	}
	if v.Commit != nil {
		item.Commit = &VersionCommit{
			SHA:     v.Commit.SHA,
			ShortID: v.Commit.ShortID,
			Title:   v.Commit.Title,
			WebURL:  v.Commit.WebURL,
		}
	}
	return item
}

// convertComponents transforms a slice of raw GraphQL component structs into
// typed [ComponentItem] values, including nested input specifications. A
// component GitLab answered as null is left out.
func convertComponents(gqlComps []*gqlComponent) []ComponentItem {
	items := make([]ComponentItem, 0, len(gqlComps))
	for _, c := range gqlComps {
		if c == nil {
			continue
		}
		comp := ComponentItem{
			ID:                  c.ID,
			Name:                c.Name,
			IncludePath:         c.IncludePath,
			Last30DayUsageCount: c.Last30DayUsageCount,
		}
		if c.Description != nil {
			comp.Description = *c.Description
		}
		for _, inp := range c.Inputs {
			comp.Inputs = append(comp.Inputs, inputToItem(inp))
		}
		items = append(items, comp)
	}
	return items
}

// inputToItem converts one input with its conditional rules. The default and
// the options pass through as the JSON values GitLab sent.
func inputToItem(inp gqlInput) InputItem {
	item := InputItem{
		Name:     inp.Name,
		Required: inp.Required,
		Default:  inp.Default,
		Options:  inp.Options,
		Regex:    inp.Regex,
	}
	if inp.Description != nil {
		item.Description = *inp.Description
	}
	if inp.Type != nil {
		item.Type = *inp.Type
	}
	for _, rule := range inp.Rules {
		item.Rules = append(item.Rules, InputRule(rule))
	}
	return item
}

// List.

// ListInput is the input for listing CI/CD Catalog resources.
type ListInput struct {
	Search                   string   `json:"search,omitempty" jsonschema:"Search resources by name or description. GitLab needs at least three characters and answers a shorter term with no resources"`
	Scope                    string   `json:"scope,omitempty" jsonschema:"Filter scope: ALL (default) or NAMESPACES, which keeps the resources of the namespaces the token's user belongs to"`
	Sort                     string   `json:"sort,omitempty" jsonschema:"Sort order: STAR_COUNT_DESC (default), STAR_COUNT_ASC, NAME_ASC, NAME_DESC, LATEST_RELEASED_AT_ASC, LATEST_RELEASED_AT_DESC, CREATED_ASC, CREATED_DESC, USAGE_COUNT_ASC, USAGE_COUNT_DESC"`
	Topics                   []string `json:"topics,omitempty" jsonschema:"Project topic names, spelled as the project carries them. A resource matching any one of them is returned"`
	VerificationLevel        string   `json:"verification_level,omitempty" jsonschema:"Only resources of this verification level"`
	ExcludeVerificationLevel string   `json:"exclude_verification_level,omitempty" jsonschema:"Leave out resources of this verification level, keeping those that carry no level. GitLab 19.7 and later"`
	MinAccessLevel           string   `json:"min_access_level,omitempty" jsonschema:"Only resources whose project the token's user has at least this role on. Needs scope NAMESPACES, outside of which GitLab ignores it. GitLab 18.8 and later"`
	GroupIDs                 []int64  `json:"group_ids,omitempty" jsonschema:"Numeric IDs of groups. Only resources whose project sits directly in one of them are returned, those of a subgroup not included, so name each subgroup. GitLab 19.0 and later"`
	toolutil.GraphQLCursorPaginationInput
}

// ListOutput is the output for listing CI/CD Catalog resources.
type ListOutput struct {
	toolutil.HintableOutput
	Resources   []ResourceItem                   `json:"resources"`
	HiddenItems int                              `json:"hidden_items,omitempty" jsonschema:"Items of this page GitLab answered as null with no error, which it does for an item the credential may not read. They are left out of resources"`
	Pagination  toolutil.GraphQLPaginationOutput `json:"pagination"`

	// partial is GitLab's account of the resources shown: its own errors beside
	// them, and with none how many latest versions it answered null, each of
	// which its resource leaves out. The card names it.
	partial string
}

// List retrieves CI/CD Catalog resources via the GitLab GraphQL API, through
// the oldest document that names every filter the input sets.
func List(ctx context.Context, client *gitlabclient.Client, input ListInput) (ListOutput, error) {
	switch {
	case input.ExcludeVerificationLevel != "":
		return listWith(ctx, client, queryListResourcesExcluding, input)
	case len(input.GroupIDs) > 0:
		return listWith(ctx, client, queryListResourcesByGroup, input)
	case input.MinAccessLevel != "":
		return listWith(ctx, client, queryListResourcesByAccess, input)
	default:
		return listWith(ctx, client, queryListResources, input)
	}
}

// listOperation is how an error of the listing names it.
const listOperation = "list_catalog_resources"

// listWith sends one listing document with the variables the input sets.
func listWith(ctx context.Context, client *gitlabclient.Client, document string, input ListInput) (ListOutput, error) {
	vars, err := input.listVariables(document)
	if err != nil {
		return ListOutput{}, fmt.Errorf("list_catalog_resources: %w", err)
	}

	var resp struct {
		Data struct {
			CiCatalogResources gqlCatalogConnection `json:"ciCatalogResources"`
		} `json:"data"`
		Errors []toolutil.GraphQLError `json:"errors"`
	}

	_, err = client.GL().GraphQL.Do(gl.GraphQLQuery{
		Query:     document,
		Variables: vars,
	}, &resp, gl.WithContext(ctx))
	if err != nil {
		return ListOutput{}, toolutil.WrapErrWithHint(listOperation, err,
			"the listing requires GitLab 18.1+, min_access_level 18.8+, group_ids 19.0+ and exclude_verification_level 19.7+; scope must be one of {ALL, NAMESPACES}; sort one of {NAME_ASC, NAME_DESC, LATEST_RELEASED_AT_ASC, LATEST_RELEASED_AT_DESC, STAR_COUNT_ASC, STAR_COUNT_DESC, CREATED_ASC, CREATED_DESC, USAGE_COUNT_ASC, USAGE_COUNT_DESC}")
	}

	// GitLab answers a rejected document with HTTP 200 and a top-level errors
	// array, which client-go does not turn into an error. This connection has
	// no container to come back missing, so the null list is the only sign
	// anything went wrong, and the errors are what the caller needs instead.
	// They are too beside a page with nothing on it.
	if resp.Data.CiCatalogResources.Nodes == nil {
		return ListOutput{}, toolutil.GraphQLNullList(listOperation, "the catalog's resources", resp.Errors)
	}
	graphQLErr := toolutil.GraphQLTopLevelError(listOperation, resp.Errors)
	if graphQLErr != nil && len(resp.Data.CiCatalogResources.Nodes) == 0 {
		return ListOutput{}, graphQLErr
	}

	out := ListOutput{
		Resources:  make([]ResourceItem, 0, len(resp.Data.CiCatalogResources.Nodes)),
		Pagination: toolutil.PageInfoToOutput(resp.Data.CiCatalogResources.PageInfo),
		partial: toolutil.GraphQLNullEntries(listOperation, "the resources' latest versions",
			toolutil.SumNodes(resp.Data.CiCatalogResources.Nodes, gqlResourceListNode.nulledVersions)),
	}
	if graphQLErr != nil {
		out.partial = graphQLErr.Error()
	}
	for _, n := range resp.Data.CiCatalogResources.Nodes {
		if n == nil {
			out.HiddenItems++
			continue
		}
		out.Resources = append(out.Resources, nodeToResourceItem(*n))
	}
	return out, nil
}

// Get.

// GetInput is the input for getting a single CI/CD Catalog resource.
type GetInput struct {
	ID       string `json:"id,omitempty" jsonschema:"Catalog resource GID (e.g. gid://gitlab/Ci::CatalogResource/1). Give exactly one of id or full_path. Sending both is refused."`
	FullPath string `json:"full_path,omitempty" jsonschema:"Full path of the project hosting the resource (e.g. my-group/my-components). Give exactly one of id or full_path. Sending both is refused."`
	Version  string `json:"version,omitempty" jsonschema:"Name of one published version, which is its release tag (e.g. 1.0.0). versions then holds that version alone, and components and readme are its own. Omit it for the last ten versions with the latest one's components and readme"`
	// VersionSearch finds versions the last ten may not hold. GitLab reads the
	// exact name before it and drops it, so Get refuses the two together.
	VersionSearch string `json:"version_search,omitempty" jsonschema:"Part of a version number (e.g. 1.2). versions then holds up to ten versions whose number contains it, and components and readme are the first one's. Use it to find a version older than the last ten. Cannot be combined with version. GitLab 18.11 and later"`
}

// GetOutput is the output for getting a single CI/CD Catalog resource.
type GetOutput struct {
	toolutil.HintableOutput
	Resource ResourceDetail `json:"resource"`
}

// Get retrieves a single CI/CD Catalog resource via the GitLab GraphQL API.
//
// The exclusion between id and full_path is enforced here because the schema
// cannot carry it: ciCatalogResource declares both arguments as nullable, and
// "exactly one of them" is a resolver rule GitLab answers with an error and no
// data. Sending both used to be reported to the caller as "catalog resource
// not found", with a suggestion that the resource was an unpublished draft,
// which is a false answer to a question this server could have refused itself.
func Get(ctx context.Context, client *gitlabclient.Client, input GetInput) (GetOutput, error) {
	if input.ID == "" && input.FullPath == "" {
		return GetOutput{}, errors.New("get_catalog_resource: either id or full_path is required")
	}
	if input.ID != "" && input.FullPath != "" {
		return GetOutput{}, errors.New("get_catalog_resource: give exactly one of id or full_path, not both. GitLab refuses a query carrying both")
	}
	if input.Version != "" && input.VersionSearch != "" {
		return GetOutput{}, errors.New("get_catalog_resource: give version for one exact version or version_search for the ones containing a number, not both. GitLab reads version and ignores the search")
	}

	vars := make(map[string]any)
	if input.VersionSearch != "" {
		vars["versionSearch"] = input.VersionSearch
		return getWith(ctx, client, queryGetResourceSearching, input, vars)
	}
	return getWith(ctx, client, queryGetResource, input, vars)
}

// getWith sends one get document for the resource the input names, with vars
// holding what the caller of it already set.
func getWith(ctx context.Context, client *gitlabclient.Client, document string, input GetInput, vars map[string]any) (GetOutput, error) {
	if input.ID != "" {
		vars["id"] = input.ID
	}
	if input.FullPath != "" {
		vars["fullPath"] = input.FullPath
	}
	if input.Version != "" {
		vars["version"] = input.Version
	}

	var resp struct {
		Data struct {
			CiCatalogResource *gqlResourceNode `json:"ciCatalogResource"`
		} `json:"data"`
		// Errors is what a refused query carries instead of data. Without it a
		// GitLab sentence naming what was wrong with the request is discarded,
		// and the nil resource below becomes a not-found message the caller has
		// no reason to doubt.
		Errors []toolutil.GraphQLError `json:"errors"`
	}

	_, err := client.GL().GraphQL.Do(gl.GraphQLQuery{
		Query:     document,
		Variables: vars,
	}, &resp, gl.WithContext(ctx))
	if err != nil {
		return GetOutput{}, toolutil.WrapErrWithHint("get_catalog_resource", err,
			"verify the resource exists with ci_catalog.list; id must be a GID (gid://gitlab/Ci::CatalogResource/N) or use full_path of the hosting project")
	}

	graphQLErr := toolutil.GraphQLTopLevelError("get_catalog_resource", resp.Errors)
	if resp.Data.CiCatalogResource == nil {
		if graphQLErr != nil {
			return GetOutput{}, graphQLErr
		}
		lookup := input.ID
		if lookup == "" {
			lookup = input.FullPath
		}
		return GetOutput{}, fmt.Errorf("get_catalog_resource: catalog resource %q not found. Suggestion: a project marked as a catalog resource stays in draft and is not queryable until it publishes its first release. Create a release with %s, which publishes it on a catalog resource, or publish a release made before the project became one with %s, and retry, or use %s to see published resources",
			lookup, actionReleaseCreate, actionCatalogPublish, actionCatalogList)
	}

	detail := nodeToResourceDetail(*resp.Data.CiCatalogResource)
	asked := input.Version != "" || input.VersionSearch != ""
	if asked && len(detail.Versions) == 0 {
		// Neither message below would be true of a version GitLab failed to
		// resolve, whose reason is GitLab's own, or of one that is there and
		// came back null without a reason.
		if graphQLErr != nil {
			return GetOutput{}, graphQLErr
		}
		if detail.entriesNulled > 0 {
			return GetOutput{}, errors.New(detail.nullEntries() + ", which is how it answers an entry the credential may not read, so no version asked for can be shown")
		}
	}
	if graphQLErr != nil {
		detail.answerErrors = graphQLErr.Error()
	}
	if input.Version != "" && len(detail.Versions) == 0 {
		// GitLab matches version against the release's tag and names a version
		// by the number it parsed from it, its leading v included. The build
		// metadata is the one part of a tag it does not keep.
		return GetOutput{}, fmt.Errorf("get_catalog_resource: %q has no version %q the credential may read. Suggestion: a version is named by its release tag, so omit version to read the last ten and take a name from there. Only the build metadata of a tag such as 1.0.0+build is left out of the name, so add it back",
			detail.FullPath, input.Version)
	}
	if input.VersionSearch != "" && len(detail.Versions) == 0 {
		return GetOutput{}, fmt.Errorf("get_catalog_resource: %q has no version whose number contains %q. Suggestion: the search reads the number alone, without a leading v, so send a shorter part of it, or omit version_search to read the last ten",
			detail.FullPath, input.VersionSearch)
	}
	if asked {
		// The versions read are the ones asked for, which says nothing of what
		// the latest is.
		detail.LatestVersionName = ""
	}
	return GetOutput{Resource: detail}, nil
}
