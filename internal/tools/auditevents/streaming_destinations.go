// Copyright (c) 2026 José M. Requena Plens
// SPDX-License-Identifier: MIT

// streaming_destinations.go lists, creates, updates and deletes the
// destinations GitLab streams the audit events of a top-level group or of the
// instance to. The two scopes are two sets of GraphQL fields over one model,
// so each handler names its own documents and shares the rest.

package auditevents

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"slices"
	"strconv"
	"strings"

	gl "gitlab.com/gitlab-org/api/client-go/v3"

	gitlabclient "github.com/jmrplens/gitlab-mcp-server/v3/internal/gitlab"
	"github.com/jmrplens/gitlab-mcp-server/v3/internal/i18n"
	"github.com/jmrplens/gitlab-mcp-server/v3/internal/toolutil"
)

// The labels the destination handlers report their errors under.
const (
	opStreamListGroup      = "audit_event_stream_list_group"
	opStreamListInstance   = "audit_event_stream_list_instance"
	opStreamCreateGroup    = "audit_event_stream_create_group"
	opStreamCreateInstance = "audit_event_stream_create_instance"
	opStreamUpdateGroup    = "audit_event_stream_update_group"
	opStreamUpdateInstance = "audit_event_stream_update_instance"
	opStreamDeleteGroup    = "audit_event_stream_delete_group"
	opStreamDeleteInstance = "audit_event_stream_delete_instance"
)

// The models the destinations are global IDs of.
const (
	streamGroupDestinationType    = "AuditEvents::Group::ExternalStreamingDestination"
	streamInstanceDestinationType = "AuditEvents::Instance::ExternalStreamingDestination"
)

// What GitLab asks of a caller in each scope, which it never says. A write of
// a caller who lacks it gets the sentence of every missing permission, and a
// list gets null for a group and no node, with no error, for the instance.
// The license feature external_audit_events gates the abilities of both
// (ee/app/policies/ee/group_policy.rb and ee/app/policies/ee/global_policy.rb
// at v19.7.0-ee).
const (
	streamGroupHint = "audit event streaming of a group needs GitLab Ultimate and the Owner or Security Manager role of a top-level group; " +
		"list the group's destinations and their filters with " + actionStreamListGroup
	streamInstanceHint = "audit event streaming of the instance needs GitLab Ultimate and an administrator, so no GitLab.com account can use it; " +
		"list the instance's destinations and their filters with " + actionStreamListInstance
)

// What an empty list leaves open. The instance's field authorizes nothing and
// GitLab drops every node the caller may not see (ee/types/query_type.rb and
// Gitlab::Graphql::Authorize::FieldExtension at v19.7.0-ee), so a caller who
// lacks the permission is answered what an instance with no destination is.
// A subgroup never has a destination, whatever its top-level group has.
const (
	streamInstanceUnseen = "GitLab gives this same empty list, with no error, to a caller who is not an administrator and on an instance without GitLab Ultimate, " +
		"so it does not show that the instance streams its audit events nowhere"
	streamSubgroupUnseen = "Only a top-level group has streaming destinations, and they are sent the events of its subgroups too, " +
		"so this empty list does not show that the events of the subgroup are streamed nowhere: list the destinations of its top-level group"
)

// streamListing is the list of one scope: the action that reads it and what
// is said of a list that does not hold what was asked for.
type streamListing struct {
	op   string
	hint string
	// where names the list, for an update whose destination is not in it.
	where string
	// unseen is what an empty list leaves open, and empty where it means that
	// there is no destination.
	unseen string
}

// groupStreams is the list of the group at path, read for op. GitLab answers
// null to a caller who may not see it, so an empty one of a top-level group is
// a group with no destination.
func groupStreams(op, path string) streamListing {
	list := streamListing{op: op, hint: streamGroupHint, where: "the group's list"}
	if strings.Contains(path, "/") {
		list.unseen = streamSubgroupUnseen
	}
	return list
}

// instanceStreams is the list of the instance, read for op.
func instanceStreams(op string) streamListing {
	return streamListing{op: op, hint: streamInstanceHint, where: "the instance's list", unseen: streamInstanceUnseen}
}

// StreamListGroupInput names the group whose destinations are listed, and the
// page.
type StreamListGroupInput struct {
	GroupPath string `json:"group_path" jsonschema:"Full path of the top-level group, for example my-group,required"`
	toolutil.GraphQLCursorPaginationInput
}

// StreamListInstanceInput is the page of the instance's destinations to list.
type StreamListInstanceInput struct {
	toolutil.GraphQLCursorPaginationInput
}

// StreamNamespace is a group or a project a destination is of or filtered to.
type StreamNamespace struct {
	ID       int64  `json:"id"`
	GID      string `json:"gid"`
	FullPath string `json:"full_path"`
}

// StreamNamespaceFilter narrows a destination to the events of one group or
// project.
type StreamNamespaceFilter struct {
	ID        int64           `json:"id"`
	GID       string          `json:"gid"`
	Namespace StreamNamespace `json:"namespace"`
}

// StreamDestination is a destination as this server publishes it. Its secret
// is not among the fields and neither is the value of any header: GitLab
// answers both in clear, and whoever reads this answer needs neither.
type StreamDestination struct {
	ID              int64          `json:"id"`
	GID             string         `json:"gid"`
	Name            string         `json:"name"`
	Category        string         `json:"category"`
	Active          bool           `json:"active"`
	URL             string         `json:"url,omitempty"`
	Headers         []StreamHeader `json:"headers,omitempty"`
	AccessKeyID     string         `json:"access_key_id,omitempty"`
	BucketName      string         `json:"bucket_name,omitempty"`
	AWSRegion       string         `json:"aws_region,omitempty"`
	GoogleProjectID string         `json:"google_project_id,omitempty"`
	ClientEmail     string         `json:"client_email,omitempty"`
	LogID           string         `json:"log_id,omitempty"`
	// EventTypeFilters are the types on the allowlist. GitLab does not answer
	// the ones on the denylist.
	EventTypeFilters []string `json:"event_type_filters"`
	// NamespaceFilters are the namespaces the destination is narrowed to.
	NamespaceFilters []StreamNamespaceFilter `json:"namespace_filters"`
	// NamespaceFiltersUnknown says GitLab answered no list of filters, which is
	// what it does when it could not show one of them, so an empty
	// NamespaceFilters does not mean the destination has none.
	NamespaceFiltersUnknown bool `json:"namespace_filters_unknown,omitempty"`
	// Group is the group a group's destination is of, and absent for the
	// instance's.
	Group *StreamNamespace `json:"group,omitempty"`
}

// StreamListOutput is one page of destinations. A page GitLab answered in
// part holds what it answered, and its card says what is missing. One with no
// destination says what that leaves open. Both sentences are next steps of
// the card, which is how they reach next_steps in the structured answer.
type StreamListOutput struct {
	toolutil.HintableOutput
	Destinations []StreamDestination              `json:"destinations"`
	Pagination   toolutil.GraphQLPaginationOutput `json:"pagination"`

	partial string
	unseen  string
}

// StreamDestinationOutput is the destination an update left.
type StreamDestinationOutput struct {
	toolutil.HintableOutput
	Destination StreamDestination `json:"destination"`
}

// StreamCreateOutput is the destination a create added, with the token GitLab
// generated for it, when it generated one.
type StreamCreateOutput struct {
	toolutil.HintableOutput
	Destination StreamDestination `json:"destination"`
	// SecretToken is the token GitLab generated for an http destination created
	// without one. The receiver checks it, in X-Gitlab-Event-Streaming-Token,
	// to know that an event comes from GitLab. It is published here alone.
	SecretToken string `json:"secret_token,omitempty"`
}

// streamDestinationSelection is what every document selects of a
// destination. It never holds secretToken, which only a create needs.
const streamDestinationSelection = `id
        name
        category
        active
        config
        eventTypeFilters
        namespaceFilters {
          id
          namespace {
            id
            fullPath
          }
        }`

// streamGroupSelection adds the group a group's destination is of.
const streamGroupSelection = streamDestinationSelection + `
        group {
          id
          fullPath
        }`

// The page of a connection, as both list documents select it.
const streamPageSelection = `pageInfo {
        hasNextPage
        hasPreviousPage
        endCursor
        startCursor
      }`

const queryStreamListGroup = `
query($fullPath: ID!, $first: Int, $after: String, $last: Int, $before: String) {
  group(fullPath: $fullPath) {
    externalAuditEventStreamingDestinations(first: $first, after: $after, last: $last, before: $before) {
      nodes {
        ` + streamGroupSelection + `
      }
      ` + streamPageSelection + `
    }
  }
}
`

const queryStreamListInstance = `
query($first: Int, $after: String, $last: Int, $before: String) {
  auditEventsInstanceStreamingDestinations(first: $first, after: $after, last: $last, before: $before) {
    nodes {
        ` + streamDestinationSelection + `
      }
      ` + streamPageSelection + `
  }
}
`

const mutationStreamCreateGroup = `
mutation($groupPath: ID!, $category: String!, $config: JSON!, $name: String, $secretToken: String) {
  groupAuditEventStreamingDestinationsCreate(input: {groupPath: $groupPath, category: $category, config: $config, name: $name, secretToken: $secretToken}) {
    errors
    externalAuditEventDestination {
        ` + streamGroupSelection + `
        secretToken
    }
  }
}
`

const mutationStreamCreateInstance = `
mutation($category: String!, $config: JSON!, $name: String, $secretToken: String) {
  instanceAuditEventStreamingDestinationsCreate(input: {category: $category, config: $config, name: $name, secretToken: $secretToken}) {
    errors
    externalAuditEventDestination {
        ` + streamDestinationSelection + `
        secretToken
    }
  }
}
`

const mutationStreamUpdateGroup = `
mutation($id: AuditEventsGroupExternalStreamingDestinationID!, $category: String, $config: JSON, $name: String, $secretToken: String, $active: Boolean) {
  groupAuditEventStreamingDestinationsUpdate(input: {id: $id, category: $category, config: $config, name: $name, secretToken: $secretToken, active: $active}) {
    errors
    externalAuditEventDestination {
        ` + streamGroupSelection + `
    }
  }
}
`

const mutationStreamUpdateInstance = `
mutation($id: AuditEventsInstanceExternalStreamingDestinationID!, $category: String, $config: JSON, $name: String, $secretToken: String, $active: Boolean) {
  instanceAuditEventStreamingDestinationsUpdate(input: {id: $id, category: $category, config: $config, name: $name, secretToken: $secretToken, active: $active}) {
    errors
    externalAuditEventDestination {
        ` + streamDestinationSelection + `
    }
  }
}
`

const mutationStreamDeleteGroup = `
mutation($id: AuditEventsGroupExternalStreamingDestinationID!) {
  groupAuditEventStreamingDestinationsDelete(input: {id: $id}) {
    errors
  }
}
`

const mutationStreamDeleteInstance = `
mutation($id: AuditEventsInstanceExternalStreamingDestinationID!) {
  instanceAuditEventStreamingDestinationsDelete(input: {id: $id}) {
    errors
  }
}
`

// gqlStreamNamespace is a group or a namespace as the documents select it.
type gqlStreamNamespace struct {
	ID       string `json:"id"`
	FullPath string `json:"fullPath"`
}

// gqlStreamNamespaceFilter is one namespace filter as the documents select it.
type gqlStreamNamespaceFilter struct {
	ID        string             `json:"id"`
	Namespace gqlStreamNamespace `json:"namespace"`
}

// gqlStreamDestination is [streamDestinationSelection].
type gqlStreamDestination struct {
	ID               string                     `json:"id"`
	Name             string                     `json:"name"`
	Category         string                     `json:"category"`
	Active           bool                       `json:"active"`
	Config           json.RawMessage            `json:"config"`
	EventTypeFilters []string                   `json:"eventTypeFilters"`
	NamespaceFilters []gqlStreamNamespaceFilter `json:"namespaceFilters"`
}

// gqlStreamGroupDestination is [streamGroupSelection].
type gqlStreamGroupDestination struct {
	gqlStreamDestination
	Group gqlStreamNamespace `json:"group"`
}

// gqlStreamCreatedDestination is the instance's destination a create
// answered, with its token.
type gqlStreamCreatedDestination struct {
	gqlStreamDestination
	SecretToken string `json:"secretToken"`
}

// gqlStreamCreatedGroupDestination is the group's destination a create
// answered, with its token.
type gqlStreamCreatedGroupDestination struct {
	gqlStreamGroupDestination
	SecretToken string `json:"secretToken"`
}

// streamNode is a destination in any of the shapes the documents select it
// in, published through one conversion.
type streamNode interface {
	publish() (StreamDestination, error)
}

// createdStreamNode is a destination a create answered.
type createdStreamNode interface {
	streamNode
	token() string
}

// publish converts what every document selects of a destination, less the
// header values.
func (d gqlStreamDestination) publish() (StreamDestination, error) {
	config, err := readStreamConfig(d.Config)
	if err != nil {
		return StreamDestination{}, fmt.Errorf("destination %s: %w", d.ID, err)
	}
	out := StreamDestination{
		ID:                      gidNumber(d.ID),
		GID:                     d.ID,
		Name:                    d.Name,
		Category:                d.Category,
		Active:                  d.Active,
		URL:                     publishedStreamURL(config.URL),
		Headers:                 config.publishedHeaders(),
		AccessKeyID:             config.AccessKeyID,
		BucketName:              config.BucketName,
		AWSRegion:               config.AWSRegion,
		GoogleProjectID:         config.GoogleProjectID,
		ClientEmail:             config.ClientEmail,
		LogID:                   config.LogID,
		EventTypeFilters:        append([]string{}, d.EventTypeFilters...),
		NamespaceFilters:        make([]StreamNamespaceFilter, 0, len(d.NamespaceFilters)),
		NamespaceFiltersUnknown: d.NamespaceFilters == nil,
	}
	for _, filter := range d.NamespaceFilters {
		out.NamespaceFilters = append(out.NamespaceFilters, filter.publish())
	}
	return out, nil
}

// publish adds the group to what every document selects.
func (d gqlStreamGroupDestination) publish() (StreamDestination, error) {
	out, err := d.gqlStreamDestination.publish()
	if err != nil {
		return StreamDestination{}, err
	}
	group := d.Group.publish()
	out.Group = &group
	return out, nil
}

func (d gqlStreamCreatedDestination) token() string { return d.SecretToken }

func (d gqlStreamCreatedGroupDestination) token() string { return d.SecretToken }

// publish converts a namespace.
func (n gqlStreamNamespace) publish() StreamNamespace {
	return StreamNamespace{ID: gidNumber(n.ID), GID: n.ID, FullPath: n.FullPath}
}

// publish converts a namespace filter.
func (f gqlStreamNamespaceFilter) publish() StreamNamespaceFilter {
	return StreamNamespaceFilter{ID: gidNumber(f.ID), GID: f.ID, Namespace: f.Namespace.publish()}
}

// gidNumber is the number a global ID ends in, or zero for one that is not a
// global ID, which GitLab never sends and the gid beside it would show.
func gidNumber(gid string) int64 {
	_, id, _ := toolutil.ParseGID(gid)
	return id
}

// streamID reads param, the number or the global ID of a record of model, and
// refuses, under op, anything else, a global ID of the other scope included:
// the two scopes number their records apart, so the number of one names
// another record in the other.
func streamID(op, param, model string, raw toolutil.StringOrInt) (string, error) {
	value := strings.TrimSpace(string(raw))
	if value == "" {
		return "", toolutil.ErrRequiredString(op, param)
	}
	if strings.HasPrefix(value, "gid://") {
		named, id, err := toolutil.ParseGID(value)
		if err != nil || named != model || id <= 0 {
			return "", fmt.Errorf("%s: %s %q is not a global ID of this scope (gid://gitlab/%s/<id>)", op, param, value, model)
		}
		return toolutil.FormatGID(model, id), nil
	}
	id, err := strconv.ParseInt(value, 10, 64)
	if err != nil || id <= 0 {
		return "", fmt.Errorf("%s: %s %q is not a positive number nor a global ID (gid://gitlab/%s/<id>)", op, param, value, model)
	}
	return toolutil.FormatGID(model, id), nil
}

// streamResourceUnavailable is the sentence GitLab's GraphQL API answers a
// field with when the caller lacks the permission it authorizes, or when the
// ID names nothing
// (Gitlab::Graphql::Authorize::AuthorizeResource::RESOURCE_ACCESS_ERROR).
const streamResourceUnavailable = "The resource that you are attempting to access does not exist or you don't have permission to perform this action"

// streamRefusal is [toolutil.GraphQLTopLevelError] with hint after the one
// refusal that names no cause. Any other is GitLab's own explanation and is
// passed on as it is, a fine-grained token's among them.
func streamRefusal(op, hint string, said []toolutil.GraphQLError) error {
	err := toolutil.GraphQLTopLevelError(op, said)
	unavailable := slices.ContainsFunc(said, func(one toolutil.GraphQLError) bool {
		return strings.TrimSpace(one.Message) == streamResourceUnavailable
	})
	if unavailable {
		return fmt.Errorf("%w. Suggestion: %s", err, hint)
	}
	return err
}

// gqlStreamPage is a page of destinations.
type gqlStreamPage[D streamNode] struct {
	Nodes    []*D                        `json:"nodes"`
	PageInfo toolutil.GraphQLRawPageInfo `json:"pageInfo"`
}

// publish converts the page GitLab answered with what it said beside it. A
// connection answered null is an error: read as a page, it would say there is
// no destination, while GitLab answers so a caller who may not see a group's.
// It answers a caller who may not see the instance's with an empty page, which
// is published with what it leaves open.
func (p *gqlStreamPage[D]) publish(list streamListing, said []toolutil.GraphQLError) (StreamListOutput, error) {
	if p == nil || p.Nodes == nil {
		if err := streamRefusal(list.op, list.hint, said); err != nil {
			return StreamListOutput{}, err
		}
		return StreamListOutput{}, fmt.Errorf("%s: GitLab answered the destinations as null, which is how it answers a caller who may not see them. Suggestion: %s", list.op, list.hint)
	}
	out := StreamListOutput{Destinations: make([]StreamDestination, 0, len(p.Nodes)), Pagination: toolutil.PageInfoToOutput(p.PageInfo)}
	nulled := 0
	for _, node := range p.Nodes {
		if node == nil {
			nulled++
			continue
		}
		destination, err := (*node).publish()
		if err != nil {
			return StreamListOutput{}, fmt.Errorf("%s: %w", list.op, err)
		}
		out.Destinations = append(out.Destinations, destination)
	}
	partial, err := toolutil.GraphQLPartialPage(list.op, said, len(out.Destinations), nulled)
	if err != nil {
		return StreamListOutput{}, err
	}
	out.partial = partial
	if len(out.Destinations) == 0 {
		out.unseen = list.unseen
	}
	return out, nil
}

// groupStreamPage reads one page of a group's destinations as GitLab answers
// it, and what it said beside it.
func groupStreamPage(ctx context.Context, client *gitlabclient.Client, op string, vars map[string]any) (*gqlStreamPage[gqlStreamGroupDestination], []toolutil.GraphQLError, error) {
	var resp struct {
		Data struct {
			Group *struct {
				Destinations *gqlStreamPage[gqlStreamGroupDestination] `json:"externalAuditEventStreamingDestinations"`
			} `json:"group"`
		} `json:"data"`
		Errors []toolutil.GraphQLError `json:"errors"`
	}
	//gitlab:request mandatory: an update reads the group's destinations on every call before it writes, since GitLab replaces the headers whole and has no read of one destination
	if _, err := client.GL().GraphQL.Do(gl.GraphQLQuery{Query: queryStreamListGroup, Variables: vars}, &resp, gl.WithContext(ctx)); err != nil {
		return nil, nil, toolutil.WrapErr(op, err)
	}
	if resp.Data.Group == nil {
		if err := streamRefusal(op, streamGroupHint, resp.Errors); err != nil {
			return nil, nil, err
		}
		return nil, nil, toolutil.WrapErrWithHint(op, gl.ErrNotFound, "GitLab answered no group at group_path, which it does for one that does not exist and for one you cannot see")
	}
	return resp.Data.Group.Destinations, resp.Errors, nil
}

// instanceStreamPage reads one page of the instance's destinations as GitLab
// answers it, and what it said beside it.
func instanceStreamPage(ctx context.Context, client *gitlabclient.Client, op string, vars map[string]any) (*gqlStreamPage[gqlStreamDestination], []toolutil.GraphQLError, error) {
	var resp struct {
		Data struct {
			Destinations *gqlStreamPage[gqlStreamDestination] `json:"auditEventsInstanceStreamingDestinations"`
		} `json:"data"`
		Errors []toolutil.GraphQLError `json:"errors"`
	}
	//gitlab:request mandatory: an update reads the instance's destinations on every call before it writes, since GitLab replaces the headers whole and has no read of one destination
	if _, err := client.GL().GraphQL.Do(gl.GraphQLQuery{Query: queryStreamListInstance, Variables: vars}, &resp, gl.WithContext(ctx)); err != nil {
		return nil, nil, toolutil.WrapErr(op, err)
	}
	return resp.Data.Destinations, resp.Errors, nil
}

// streamGroupPath reads the group_path every group action takes.
func streamGroupPath(op, raw string) (string, error) {
	path := strings.TrimSpace(raw)
	if path == "" {
		return "", toolutil.ErrRequiredString(op, "group_path")
	}
	return path, nil
}

// StreamListGroup lists the streaming destinations of a top-level group.
//
// Source: GitLab's GraphQL API, Group.externalAuditEventStreamingDestinations.
func StreamListGroup(ctx context.Context, client *gitlabclient.Client, input StreamListGroupInput) (StreamListOutput, error) {
	path, err := streamGroupPath(opStreamListGroup, input.GroupPath)
	if err != nil {
		return StreamListOutput{}, err
	}
	vars, err := input.Variables(queryStreamListGroup)
	if err != nil {
		return StreamListOutput{}, fmt.Errorf("%s: %w", opStreamListGroup, err)
	}
	vars["fullPath"] = path
	page, said, err := groupStreamPage(ctx, client, opStreamListGroup, vars)
	if err != nil {
		return StreamListOutput{}, err
	}
	return page.publish(groupStreams(opStreamListGroup, path), said)
}

// StreamListInstance lists the streaming destinations of the instance.
//
// Source: GitLab's GraphQL API,
// Query.auditEventsInstanceStreamingDestinations.
func StreamListInstance(ctx context.Context, client *gitlabclient.Client, input StreamListInstanceInput) (StreamListOutput, error) {
	vars, err := input.Variables(queryStreamListInstance)
	if err != nil {
		return StreamListOutput{}, fmt.Errorf("%s: %w", opStreamListInstance, err)
	}
	page, said, err := instanceStreamPage(ctx, client, opStreamListInstance, vars)
	if err != nil {
		return StreamListOutput{}, err
	}
	return page.publish(instanceStreams(opStreamListInstance), said)
}

// StreamCreateFields are what both creates take of the new destination.
type StreamCreateFields struct {
	Category    string  `json:"category"               jsonschema:"Kind of destination: http (any receiver of JSON), aws (an S3 bucket) or gcp (Google Cloud Logging),required"`
	Name        *string `json:"name,omitempty"         jsonschema:"Name of the destination, up to 72 characters and unique in its category. GitLab makes one up when omitted"`
	SecretToken *string `json:"secret_token,omitempty" secret:"true" jsonschema:"Secret of the destination. http: token of 16 to 24 characters GitLab sends in X-Gitlab-Event-Streaming-Token, generated and answered once when omitted. aws: the secret access key. gcp: the private key of the service account. Required for aws and gcp"`
	StreamSettings
	Headers []StreamHeaderInput `json:"headers,omitempty" jsonschema:"http: custom headers sent with every event, up to 20. X-Gitlab-Event-Streaming-Token cannot be one"`
}

// StreamCreateGroupInput is a new destination of a group.
type StreamCreateGroupInput struct {
	GroupPath string `json:"group_path" jsonschema:"Full path of the top-level group, for example my-group. GitLab refuses a subgroup,required"`
	StreamCreateFields
}

// StreamCreateInstanceInput is a new destination of the instance.
type StreamCreateInstanceInput struct {
	StreamCreateFields
}

// variables checks the new destination under op and returns what a create
// sends of it. What GitLab's schemas would refuse is refused here, before any
// request, and by the name of the parameter, less the two formats
// streaming_config.go leaves to GitLab.
func (f StreamCreateFields) variables(op string) (map[string]any, error) {
	if f.Category == "" {
		return nil, toolutil.ErrRequiredString(op, "category")
	}
	if err := errors.Join(checkStreamCategory(op, f.Category), checkStreamName(op, f.Name)); err != nil {
		return nil, err
	}
	if err := f.checkCategory(op, f.Category, true); err != nil {
		return nil, err
	}
	if err := f.check(op); err != nil {
		return nil, err
	}
	if f.SecretToken == nil && f.Category != streamCategoryHTTP {
		return nil, fmt.Errorf("%s: a destination of the %s category needs secret_token", op, f.Category)
	}
	if err := checkStreamSecret(op, f.Category, f.SecretToken); err != nil {
		return nil, err
	}
	config := streamConfig{}
	if err := f.newHeaders(op, &config); err != nil {
		return nil, err
	}
	f.apply(&config)
	vars := map[string]any{"category": f.Category, "config": config}
	if f.Name != nil {
		vars["name"] = *f.Name
	}
	if f.SecretToken != nil {
		vars["secretToken"] = *f.SecretToken
	}
	return vars, nil
}

// newHeaders checks the headers of a new destination and writes them in
// config, as an update of a destination that has none.
func (f StreamCreateFields) newHeaders(op string, config *streamConfig) error {
	if f.Headers == nil {
		return nil
	}
	if f.Category != streamCategoryHTTP {
		return fmt.Errorf("%s: headers is a setting of the %s category, and this destination's is %s: leave it out", op, streamCategoryHTTP, f.Category)
	}
	headers := make([]StreamHeaderUpdateInput, 0, len(f.Headers))
	for _, header := range f.Headers {
		headers = append(headers, StreamHeaderUpdateInput(header))
	}
	if err := checkStreamHeaders(op, headers); err != nil {
		return err
	}
	_, err := config.editHeaders(op, headers, nil)
	return err
}

// gqlStreamPayload is the payload of a create or an update.
type gqlStreamPayload[D any] struct {
	Errors      []string `json:"errors"`
	Destination *D       `json:"externalAuditEventDestination"`
}

// gqlStreamAnswer is an answer to a create or an update, its payload keyed by
// the mutation's root field so one shape decodes the four of them.
type gqlStreamAnswer[D any] struct {
	Data   map[string]*gqlStreamPayload[D] `json:"data"`
	Errors []toolutil.GraphQLError         `json:"errors"`
}

// writeRefusal is [streamRefusal] for the answer to a write. Errors that only
// say a null reached a position that cannot hold one are no refusal: GitLab
// writes them while it answers a mutation it already ran, about an object of
// the answer the caller may not read ([toolutil.GraphQLNullPropagated]).
func writeRefusal(op, hint string, said []toolutil.GraphQLError) error {
	messages := make([]string, 0, len(said))
	for _, one := range said {
		messages = append(messages, one.Message)
	}
	if toolutil.GraphQLNullPropagated(messages) {
		return nil
	}
	return streamRefusal(op, hint, said)
}

// unreadWrite is the error of a write GitLab answered without the object it
// returns and without refusing it. said is what GitLab wrote about the null,
// which it does only for a write it ran.
func unreadWrite(client *gitlabclient.Client, op, object string, said []toolutil.GraphQLError) error {
	unread := fmt.Errorf("%s: GitLab answered no error and no %s, so whether it was written is not known: list the destinations before sending it again", op, object)
	if nulled := toolutil.GraphQLTopLevelError(op, said); nulled != nil {
		unread = fmt.Errorf("%w. GitLab ran the write and could not show the %s it left, so it was probably made: list the destinations before sending it again", nulled, object)
	}
	return client.Authority().UnconfirmedWrite(op, object, unread)
}

// written is the destination an answer holds, once nothing in it is a
// refusal. sendErr is what sending the request returned and field the
// mutation's root field. A write refused by GitLab's rate limit answers the
// destination null with its reason in the payload's errors, so those are read
// before a destination that is missing is taken for one the credential may
// not read back. A destination answered beside a null GitLab explained is one
// whose namespace filters it could not show, and it is published as such.
func (a gqlStreamAnswer[D]) written(client *gitlabclient.Client, op, field, hint string, sendErr error) (D, error) {
	var none D
	if sendErr != nil {
		return none, toolutil.WrapErrWithMessage(op, sendErr)
	}
	if err := writeRefusal(op, hint, a.Errors); err != nil {
		return none, err
	}
	payload := a.Data[field]
	if payload == nil && len(a.Errors) == 0 {
		return none, fmt.Errorf("%s: GitLab answered neither the destination nor why. Suggestion: %s", op, hint)
	}
	if payload == nil {
		return none, unreadWrite(client, op, "destination", a.Errors)
	}
	if err := toolutil.GraphQLMutationError(op, payload.Errors); err != nil {
		return none, err
	}
	if payload.Destination == nil {
		return none, unreadWrite(client, op, "destination", a.Errors)
	}
	return *payload.Destination, nil
}

// created publishes the destination a create answered. The token is published
// only when GitLab generated it, which is when the call sent none: the caller
// holds the one it sent, and the receiver needs the one nobody has seen.
func created(op string, node createdStreamNode, sentToken bool) (StreamCreateOutput, error) {
	destination, err := node.publish()
	if err != nil {
		return StreamCreateOutput{}, fmt.Errorf("%s: the destination was created: %w", op, err)
	}
	out := StreamCreateOutput{Destination: destination}
	if !sentToken {
		out.SecretToken = node.token()
	}
	return out, nil
}

// StreamCreateGroup adds a streaming destination to a top-level group.
//
// Source: GitLab's GraphQL API,
// Mutation.groupAuditEventStreamingDestinationsCreate. From then on GitLab
// sends the group's audit trail to the address the call names, so the action
// is destructive, as adding a webhook is.
func StreamCreateGroup(ctx context.Context, client *gitlabclient.Client, input StreamCreateGroupInput) (StreamCreateOutput, error) {
	path, err := streamGroupPath(opStreamCreateGroup, input.GroupPath)
	if err != nil {
		return StreamCreateOutput{}, err
	}
	vars, err := input.variables(opStreamCreateGroup)
	if err != nil {
		return StreamCreateOutput{}, err
	}
	vars["groupPath"] = path
	var answer gqlStreamAnswer[gqlStreamCreatedGroupDestination]
	_, sendErr := client.GL().GraphQL.Do(gl.GraphQLQuery{Query: mutationStreamCreateGroup, Variables: vars}, &answer, gl.WithContext(ctx))
	node, err := answer.written(client, opStreamCreateGroup, "groupAuditEventStreamingDestinationsCreate", streamGroupHint, sendErr)
	if err != nil {
		return StreamCreateOutput{}, err
	}
	return created(opStreamCreateGroup, node, input.SecretToken != nil)
}

// StreamCreateInstance adds a streaming destination to the instance.
//
// Source: GitLab's GraphQL API,
// Mutation.instanceAuditEventStreamingDestinationsCreate. It is destructive
// for the reason [StreamCreateGroup] is.
func StreamCreateInstance(ctx context.Context, client *gitlabclient.Client, input StreamCreateInstanceInput) (StreamCreateOutput, error) {
	vars, err := input.variables(opStreamCreateInstance)
	if err != nil {
		return StreamCreateOutput{}, err
	}
	var answer gqlStreamAnswer[gqlStreamCreatedDestination]
	_, sendErr := client.GL().GraphQL.Do(gl.GraphQLQuery{Query: mutationStreamCreateInstance, Variables: vars}, &answer, gl.WithContext(ctx))
	node, err := answer.written(client, opStreamCreateInstance, "instanceAuditEventStreamingDestinationsCreate", streamInstanceHint, sendErr)
	if err != nil {
		return StreamCreateOutput{}, err
	}
	return created(opStreamCreateInstance, node, input.SecretToken != nil)
}

// StreamUpdateFields are what both updates take. One left out stays as it is.
type StreamUpdateFields struct {
	DestinationID toolutil.StringOrInt `json:"destination_id"         jsonschema:"ID of the destination: the number or the global ID the list of the same scope answers,required"`
	Name          *string              `json:"name,omitempty"         jsonschema:"New name, up to 72 characters and unique in its category"`
	Active        *bool                `json:"active,omitempty"       jsonschema:"Whether GitLab streams to the destination. The events that occur while it is off are never sent to it"`
	Category      *string              `json:"category,omitempty"     jsonschema:"New kind of destination: http, aws or gcp. A change needs every required setting of the new kind and secret_token in the same call"`
	SecretToken   *string              `json:"secret_token,omitempty" secret:"true" jsonschema:"New secret: the token of an http destination (16 to 24 characters), the secret access key of an aws one or the private key of a gcp one. It cannot be removed"`
	StreamSettings
	Headers       []StreamHeaderUpdateInput `json:"headers,omitempty"        jsonschema:"http: custom headers to add or change. Every header not named here keeps its value"`
	RemoveHeaders []string                  `json:"remove_headers,omitempty" jsonschema:"http: names of the custom headers to remove"`
	// Confirm is declared so the input schema advertises the reserved confirm
	// key and strict validation accepts it. Its value is never populated:
	// toolutil strips reserved keys before unmarshalling, so the guard reads
	// the caller's confirmation from the raw request instead.
	Confirm bool `json:"confirm,omitempty" jsonschema:"Confirms an update that sends the events to another address, bucket, log or account, changes the category, replaces the secret or the value of a header, or removes a header. Pass true only after the user approves that. Only required when the call does one of those. Without it, a client that supports elicitation is asked. With it, or when the server runs in YOLO mode, nobody is asked"`
}

// StreamUpdateGroupInput is a change to a destination of a group.
type StreamUpdateGroupInput struct {
	GroupPath string `json:"group_path" jsonschema:"Full path of the top-level group the destination is of. GitLab has no read of one destination, so it is found in the group's list,required"`
	StreamUpdateFields
}

// StreamUpdateInstanceInput is a change to a destination of the instance.
type StreamUpdateInstanceInput struct {
	StreamUpdateFields
}

// settings reports whether the update names anything GitLab keeps in config.
func (f StreamUpdateFields) settings() bool {
	return f.anyGiven() || f.Headers != nil || f.RemoveHeaders != nil
}

// check refuses, under op, everything about the update that can be judged
// without the destination.
func (f StreamUpdateFields) check(op string) error {
	if f.Name == nil && f.Active == nil && f.Category == nil && f.SecretToken == nil && !f.settings() {
		return fmt.Errorf("%s: nothing to change: send at least one of %s", op, strings.Join(streamUpdatable, ", "))
	}
	if f.Category != nil {
		if err := checkStreamCategory(op, *f.Category); err != nil {
			return err
		}
	}
	if err := checkStreamName(op, f.Name); err != nil {
		return err
	}
	if err := f.StreamSettings.check(op); err != nil {
		return err
	}
	if err := checkStreamHeaders(op, f.Headers); err != nil {
		return err
	}
	return checkRemovedHeaders(op, f.RemoveHeaders, f.Headers)
}

// storedStream is the destination an update changes, as GitLab holds it.
type storedStream struct {
	category string
	config   streamConfig
}

// variables returns what an update sends for the destination stored holds,
// and what about it a person has to agree to. The config is written whole
// over a copy of the stored one, since GitLab replaces it whole.
func (f StreamUpdateFields) variables(op, gid string, stored storedStream) (map[string]any, []i18n.Message, error) {
	category, config := stored.category, stored.config
	switched := f.Category != nil && *f.Category != stored.category
	if switched {
		category, config = *f.Category, streamConfig{}
		if f.SecretToken == nil {
			return nil, nil, fmt.Errorf("%s: changing the category from %s to %s needs secret_token, since the secret of one is no use to the other", op, stored.category, category)
		}
	}
	if err := f.checkCategory(op, category, switched); err != nil {
		return nil, nil, err
	}
	if err := checkStreamSecret(op, category, f.SecretToken); err != nil {
		return nil, nil, err
	}
	if category != streamCategoryHTTP && (f.Headers != nil || f.RemoveHeaders != nil) {
		return nil, nil, fmt.Errorf("%s: headers and remove_headers are settings of the %s category, and this destination's is %s: leave them out", op, streamCategoryHTTP, category)
	}
	edit, err := config.editHeaders(op, f.Headers, f.RemoveHeaders)
	if err != nil {
		return nil, nil, err
	}
	f.apply(&config)
	vars := map[string]any{"id": gid}
	// A changed category always brings settings, since checkCategory asked for
	// the required ones of the new kind.
	if f.settings() {
		vars["config"] = config
	}
	if f.Category != nil {
		vars["category"] = *f.Category
	}
	if f.Name != nil {
		vars["name"] = *f.Name
	}
	if f.SecretToken != nil {
		vars["secretToken"] = *f.SecretToken
	}
	if f.Active != nil {
		vars["active"] = *f.Active
	}
	change := streamChange{from: stored, to: storedStream{category: category, config: config}, headers: edit, secret: f.SecretToken != nil}
	return vars, change.describe(), nil
}

// streamPageSize is the page an update looks for its destination in. A group
// holds 50 at most, so one page finds it, and the instance has no limit.
const streamPageSize = 50

// findStream looks for the destination gid through the pages read answers,
// and returns it as GitLab holds it. The settings and the secrets GitLab
// holds are what an update has to be built on, so one that cannot be read
// ends the update rather than writing over what nobody saw. What GitLab says
// beside a page may be about another destination, so it ends the update only
// once no page has the one asked for.
func findStream[D streamNode](list streamListing, gid string, read func(vars map[string]any) (*gqlStreamPage[D], []toolutil.GraphQLError, error), raw func(D) gqlStreamDestination) (storedStream, error) {
	vars := map[string]any{"first": streamPageSize}
	shown, hidden := false, 0
	var refused error
	for {
		page, said, err := read(vars)
		if err != nil {
			return storedStream{}, err
		}
		if page == nil || page.Nodes == nil {
			_, nullErr := page.publish(list, said)
			return storedStream{}, nullErr
		}
		for _, node := range page.Nodes {
			if node == nil {
				hidden++
				continue
			}
			shown = true
			if destination := raw(*node); destination.ID == gid {
				config, readErr := readStreamConfig(destination.Config)
				if readErr != nil {
					return storedStream{}, fmt.Errorf("%s: destination %s: %w, so nothing was changed", list.op, gid, readErr)
				}
				return storedStream{category: destination.Category, config: config}, nil
			}
		}
		if refused == nil {
			refused = streamRefusal(list.op, list.hint, said)
		}
		if !page.PageInfo.HasNextPage || page.PageInfo.EndCursor == "" || page.PageInfo.EndCursor == vars["after"] {
			break
		}
		vars["after"] = page.PageInfo.EndCursor
	}
	if refused != nil {
		return storedStream{}, refused
	}
	return storedStream{}, list.missing(gid, shown, hidden)
}

// missing is the error of an update whose destination gid is in no page of
// the list, which showed a destination or none and hid that many. A list
// GitLab hid part of may hold it, and one that showed nothing may be a list
// the caller is not shown.
func (l streamListing) missing(gid string, shown bool, hidden int) error {
	if hidden > 0 {
		return fmt.Errorf("%s: destination %s is not among those GitLab showed, and it answered %d of them null, so nothing was changed", l.op, gid, hidden)
	}
	hint := "no destination " + gid + " in " + l.where
	if !shown && l.unseen != "" {
		return toolutil.WrapErrWithHint(l.op, gl.ErrNotFound, hint+", which is empty. "+l.unseen)
	}
	return toolutil.WrapErrWithHint(l.op, gl.ErrNotFound, hint+"; read its ID with the list of the same scope, since the two scopes number theirs apart")
}

// updated publishes the destination an update answered.
func updated(op string, node streamNode) (StreamDestinationOutput, error) {
	destination, err := node.publish()
	if err != nil {
		return StreamDestinationOutput{}, fmt.Errorf("%s: the destination was updated: %w", op, err)
	}
	return StreamDestinationOutput{Destination: destination}, nil
}

// StreamUpdateGroup changes a streaming destination of a top-level group.
//
// Source: GitLab's GraphQL API,
// Mutation.groupAuditEventStreamingDestinationsUpdate. It reads the group's
// destinations first, which is what tells an address that changes from one
// sent again and what keeps the headers the call does not name, and once more
// right before it writes the settings, as [streamUpdate.prepare] says.
func StreamUpdateGroup(ctx context.Context, client *gitlabclient.Client, input StreamUpdateGroupInput) (StreamDestinationOutput, error) {
	path, err := streamGroupPath(opStreamUpdateGroup, input.GroupPath)
	if err != nil {
		return StreamDestinationOutput{}, err
	}
	gid, err := streamID(opStreamUpdateGroup, "destination_id", streamGroupDestinationType, input.DestinationID)
	if err != nil {
		return StreamDestinationOutput{}, err
	}
	err = input.check(opStreamUpdateGroup)
	if err != nil {
		return StreamDestinationOutput{}, err
	}
	update := streamUpdate{op: opStreamUpdateGroup, gid: gid, target: toolutil.ConfirmTargetGroup(path), fields: input.StreamUpdateFields}
	vars, release, err := update.prepare(ctx, client, func() (storedStream, error) {
		return findStream(groupStreams(opStreamUpdateGroup, path), gid,
			func(vars map[string]any) (*gqlStreamPage[gqlStreamGroupDestination], []toolutil.GraphQLError, error) {
				vars["fullPath"] = path
				return groupStreamPage(ctx, client, opStreamUpdateGroup, vars)
			},
			func(node gqlStreamGroupDestination) gqlStreamDestination { return node.gqlStreamDestination })
	})
	if err != nil {
		return StreamDestinationOutput{}, err
	}
	defer release()
	var answer gqlStreamAnswer[gqlStreamGroupDestination]
	//gitlab:request mandatory: the update itself, sent once the read found the destination
	_, sendErr := client.GL().GraphQL.Do(gl.GraphQLQuery{Query: mutationStreamUpdateGroup, Variables: vars}, &answer, gl.WithContext(ctx))
	node, err := answer.written(client, opStreamUpdateGroup, "groupAuditEventStreamingDestinationsUpdate", streamGroupHint, sendErr)
	if err != nil {
		return StreamDestinationOutput{}, err
	}
	return updated(opStreamUpdateGroup, node)
}

// StreamUpdateInstance changes a streaming destination of the instance.
//
// Source: GitLab's GraphQL API,
// Mutation.instanceAuditEventStreamingDestinationsUpdate. It reads the
// instance's destinations first, for the reason [StreamUpdateGroup] reads the
// group's.
func StreamUpdateInstance(ctx context.Context, client *gitlabclient.Client, input StreamUpdateInstanceInput) (StreamDestinationOutput, error) {
	gid, err := streamID(opStreamUpdateInstance, "destination_id", streamInstanceDestinationType, input.DestinationID)
	if err != nil {
		return StreamDestinationOutput{}, err
	}
	err = input.check(opStreamUpdateInstance)
	if err != nil {
		return StreamDestinationOutput{}, err
	}
	update := streamUpdate{op: opStreamUpdateInstance, gid: gid, target: toolutil.ConfirmTargetInstance(), fields: input.StreamUpdateFields}
	vars, release, err := update.prepare(ctx, client, func() (storedStream, error) {
		return findStream(instanceStreams(opStreamUpdateInstance), gid,
			func(vars map[string]any) (*gqlStreamPage[gqlStreamDestination], []toolutil.GraphQLError, error) {
				return instanceStreamPage(ctx, client, opStreamUpdateInstance, vars)
			},
			func(node gqlStreamDestination) gqlStreamDestination { return node })
	})
	if err != nil {
		return StreamDestinationOutput{}, err
	}
	defer release()
	var answer gqlStreamAnswer[gqlStreamDestination]
	//gitlab:request mandatory: the update itself, sent once the read found the destination
	_, sendErr := client.GL().GraphQL.Do(gl.GraphQLQuery{Query: mutationStreamUpdateInstance, Variables: vars}, &answer, gl.WithContext(ctx))
	node, err := answer.written(client, opStreamUpdateInstance, "instanceAuditEventStreamingDestinationsUpdate", streamInstanceHint, sendErr)
	if err != nil {
		return StreamDestinationOutput{}, err
	}
	return updated(opStreamUpdateInstance, node)
}

// StreamDeleteInput names the destination to delete.
type StreamDeleteInput struct {
	DestinationID toolutil.StringOrInt `json:"destination_id" jsonschema:"ID of the destination: the number or the global ID the list of the same scope answers,required"`
}

// gqlStreamErrors is an answer to a mutation whose payload holds errors and
// nothing else, keyed by the mutation's root field.
type gqlStreamErrors struct {
	Data map[string]*struct {
		Errors []string `json:"errors"`
	} `json:"data"`
	Errors []toolutil.GraphQLError `json:"errors"`
}

// done returns the refusal an answer holds, or nil for a write that was made.
func (a gqlStreamErrors) done(op, field, hint string, sendErr error) error {
	if sendErr != nil {
		return toolutil.WrapErrWithMessage(op, sendErr)
	}
	if err := streamRefusal(op, hint, a.Errors); err != nil {
		return err
	}
	payload := a.Data[field]
	if payload == nil {
		return fmt.Errorf("%s: GitLab answered neither a result nor an error. Suggestion: %s", op, hint)
	}
	return toolutil.GraphQLMutationError(op, payload.Errors)
}

// StreamDeleteGroup deletes a streaming destination of a top-level group,
// with its filters.
//
// Source: GitLab's GraphQL API,
// Mutation.groupAuditEventStreamingDestinationsDelete.
func StreamDeleteGroup(ctx context.Context, client *gitlabclient.Client, input StreamDeleteInput) (toolutil.DeleteOutput, error) {
	gid, err := streamID(opStreamDeleteGroup, "destination_id", streamGroupDestinationType, input.DestinationID)
	if err != nil {
		return toolutil.DeleteOutput{}, err
	}
	var answer gqlStreamErrors
	_, sendErr := client.GL().GraphQL.Do(gl.GraphQLQuery{Query: mutationStreamDeleteGroup, Variables: map[string]any{"id": gid}}, &answer, gl.WithContext(ctx))
	err = answer.done(opStreamDeleteGroup, "groupAuditEventStreamingDestinationsDelete", streamGroupHint, sendErr)
	if err != nil {
		return toolutil.DeleteOutput{}, err
	}
	return toolutil.DeleteOutput{Status: "success", Message: fmt.Sprintf("Deleted audit event streaming destination %d of the group and its filters. GitLab sends it nothing more.", gidNumber(gid))}, nil
}

// StreamDeleteInstance deletes a streaming destination of the instance, with
// its filters.
//
// Source: GitLab's GraphQL API,
// Mutation.instanceAuditEventStreamingDestinationsDelete.
func StreamDeleteInstance(ctx context.Context, client *gitlabclient.Client, input StreamDeleteInput) (toolutil.DeleteOutput, error) {
	gid, err := streamID(opStreamDeleteInstance, "destination_id", streamInstanceDestinationType, input.DestinationID)
	if err != nil {
		return toolutil.DeleteOutput{}, err
	}
	var answer gqlStreamErrors
	_, sendErr := client.GL().GraphQL.Do(gl.GraphQLQuery{Query: mutationStreamDeleteInstance, Variables: map[string]any{"id": gid}}, &answer, gl.WithContext(ctx))
	err = answer.done(opStreamDeleteInstance, "instanceAuditEventStreamingDestinationsDelete", streamInstanceHint, sendErr)
	if err != nil {
		return toolutil.DeleteOutput{}, err
	}
	return toolutil.DeleteOutput{Status: "success", Message: fmt.Sprintf("Deleted audit event streaming destination %d of the instance and its filters. GitLab sends it nothing more.", gidNumber(gid))}, nil
}
