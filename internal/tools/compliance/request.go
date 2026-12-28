// Copyright (c) 2026 José M. Requena Plens
// SPDX-License-Identifier: MIT

package compliance

import (
	"context"
	"errors"
	"fmt"
	"strings"

	gl "gitlab.com/gitlab-org/api/client-go/v3"

	gitlabclient "github.com/jmrplens/gitlab-mcp-server/v3/internal/gitlab"
	"github.com/jmrplens/gitlab-mcp-server/v3/internal/toolutil"
)

// The model names GitLab builds the global IDs of this domain with.
const (
	gidFramework   = "ComplianceManagement::Framework"
	gidRequirement = "ComplianceManagement::ComplianceFramework::ComplianceRequirement"
	gidControl     = "ComplianceManagement::ComplianceFramework::ComplianceRequirementsControl"
	gidProject     = "Project"
)

// hintNamespace is what a caller can check when GitLab answers no namespace.
const hintNamespace = "verify namespace_path is the full path of a group. GitLab answers no namespace for a path that does not exist and for one the token cannot see"

// roleNote is who GitLab lets change a framework, for the hint of a refusal.
const roleNote = "changing compliance frameworks needs the Owner or Security Manager role in the top-level group, or a custom role with the admin_compliance_framework permission, and a license that includes them"

// answer is a GraphQL answer: what the document selects and what GitLab said
// beside it.
type answer[D any] struct {
	Data   D                       `json:"data"`
	Errors []toolutil.GraphQLError `json:"errors"`
}

// page is a page of a connection. A node GitLab could not resolve, or does not
// show the caller, is null.
type page[N any] struct {
	Nodes    []*N                        `json:"nodes"`
	PageInfo toolutil.GraphQLRawPageInfo `json:"pageInfo"`
}

// nodes is a connection read whole in one request, so nothing pages it.
type nodes[N any] struct {
	Nodes []*N `json:"nodes"`
}

// hidden counts what GitLab does not show of the connection: each entry it
// answered null, and one for a list, or a connection, that is null itself.
// Neither of those says that there is nothing, which GitLab answers as an
// empty list.
func (c *nodes[N]) hidden() int {
	if c == nil {
		return 1
	}
	return toolutil.HiddenNodes(c.Nodes)
}

// find returns the first entry that matches, or nil when none of the ones
// GitLab shows does.
func (c *nodes[N]) find(matches func(*N) bool) *N {
	if c == nil {
		return nil
	}
	for _, node := range c.Nodes {
		if node != nil && matches(node) {
			return node
		}
	}
	return nil
}

// payload is what every mutation of this package that returns an object
// answers, its fields renamed by the document so one type reads them all.
type payload[O any] struct {
	Object *O       `json:"object"`
	Errors []string `json:"errors"`
}

// mutationAnswer is the data of such a mutation. The payload is null when
// GitLab refused the call before running it.
type mutationAnswer[O any] struct {
	Payload *payload[O] `json:"payload"`
}

// deletionAnswer is the data of a mutation that deletes, which returns nothing
// but its errors.
type deletionAnswer struct {
	Payload *struct {
		Errors []string `json:"errors"`
	} `json:"payload"`
}

// read sends a query and returns its data with what GitLab said beside it.
//
// newer names the flags of the fields a supported release may not have yet, as
// [readServed] takes them.
func read[D any](ctx context.Context, client *gitlabclient.Client, op, document string, vars map[string]any, newer ...string) (D, []toolutil.GraphQLError, error) {
	data, said, _, err := readServed[D](ctx, client, op, document, vars, newer)
	return data, said, err
}

// readServed is [read] for a caller that has to tell a field this release does
// not have from one GitLab answered null: it also returns the flags of the
// document GitLab took.
//
// newer goes from the oldest release to the newest. All of them are asked for
// first, and the document is sent again without the newest one left each time
// GitLab answers that it has no such field, which it says before it runs
// anything. A release that has only some of them so keeps those.
func readServed[D any](ctx context.Context, client *gitlabclient.Client, op, document string, vars map[string]any, newer []string) (data D, said []toolutil.GraphQLError, served []string, err error) {
	served = newer
	got, err := query[D](ctx, client, op, document, vars, served)
	for len(served) > 0 && errors.Is(toolutil.GraphQLTopLevelError(op, got.Errors), toolutil.ErrGraphQLFieldNotServed) {
		served = served[:len(served)-1]
		got, err = query[D](ctx, client, op, document, vars, served)
	}
	return got.Data, got.Errors, served, err
}

// query sends a document once, with the selections the flags name.
func query[D any](ctx context.Context, client *gitlabclient.Client, op, document string, vars map[string]any, flags []string) (answer[D], error) {
	var got answer[D]
	_, err := client.GL().GraphQL.Do(gl.GraphQLQuery{
		Query:     toolutil.TrimGraphQLDocument(document, vars, flags...),
		Variables: vars,
	}, &got, gl.WithContext(ctx))
	if err != nil {
		return got, toolutil.WrapErr(op, err)
	}
	return got, nil
}

// write sends a mutation that returns an object, and returns the object with
// what GitLab said beside it. object is what the mutation returns in a
// reader's words and hint what a caller can check when GitLab refuses.
//
// A payload with no object is not a refusal: GitLab ran the write, and leaves
// out an object the credential may not read (issue 1103).
//
// The object GitLab answers beside the errors of a payload is returned with
// them, for the one mutation that stops part way through its work
// ([SetProjectFrameworks]). The others change nothing when they answer errors,
// and what they return then may be the change they refused.
func write[O any](ctx context.Context, client *gitlabclient.Client, op, object, hint, document string, input map[string]any) (*O, []toolutil.GraphQLError, error) {
	var got answer[mutationAnswer[O]]
	_, err := client.GL().GraphQL.Do(gl.GraphQLQuery{
		Query:     document,
		Variables: map[string]any{"input": input},
	}, &got, gl.WithContext(ctx))
	if err != nil {
		return nil, nil, toolutil.WrapErrWithMessage(op, err)
	}
	if got.Data.Payload == nil {
		return nil, nil, refusedWrite(op, hint, got.Errors)
	}
	if refused := toolutil.GraphQLMutationError(op, got.Data.Payload.Errors); refused != nil {
		return got.Data.Payload.Object, nil, toolutil.WrapErrWithHint(op, refused, hint)
	}
	if got.Data.Payload.Object == nil {
		said := toolutil.GraphQLTopLevelError(op, got.Errors)
		if said == nil {
			said = fmt.Errorf("%s: GitLab answered the write without the %s", op, object)
		}
		return nil, nil, client.Authority().UnconfirmedWrite(op, object, said)
	}
	return got.Data.Payload.Object, got.Errors, nil
}

// destroy sends a mutation that deletes the object of a global ID.
func destroy(ctx context.Context, client *gitlabclient.Client, op, hint, document, gid string) error {
	var got answer[deletionAnswer]
	_, err := client.GL().GraphQL.Do(gl.GraphQLQuery{
		Query:     document,
		Variables: map[string]any{"input": map[string]any{"id": gid}},
	}, &got, gl.WithContext(ctx))
	if err != nil {
		return toolutil.WrapErrWithMessage(op, err)
	}
	if got.Data.Payload == nil {
		return refusedWrite(op, hint, got.Errors)
	}
	if refused := toolutil.GraphQLMutationError(op, got.Data.Payload.Errors); refused != nil {
		return toolutil.WrapErrWithHint(op, refused, hint)
	}
	return nil
}

// refusedWrite is the error of a mutation GitLab answered without a payload:
// the refusal it wrote with the hint [refusalHint] chooses, or that it wrote
// none.
func refusedWrite(op, hint string, said []toolutil.GraphQLError) error {
	refused := toolutil.GraphQLTopLevelError(op, said)
	if refused == nil {
		return fmt.Errorf("%s: GitLab answered the mutation with no payload and no error, so whether it ran is unknown", op)
	}
	return toolutil.WrapErrWithHint(op, refused, refusalHint(op, hint, said))
}

// saidBeside is the warning of a write GitLab ran and said something beside,
// or none when it said nothing.
func saidBeside(op, object string, said []toolutil.GraphQLError) []string {
	refused := toolutil.GraphQLTopLevelError(op, said)
	if refused == nil {
		return nil
	}
	return []string{"GitLab wrote the " + object + " and said this beside it: " + refused.Error()}
}

// missing is the error of a read whose object GitLab answered null: what it
// said with the hint [refusalHint] chooses, or not found.
func missing(op, hint string, said []toolutil.GraphQLError) error {
	if refused := toolutil.GraphQLTopLevelError(op, said); refused != nil {
		return toolutil.WrapErrWithHint(op, refused, refusalHint(op, hint, said))
	}
	return toolutil.WrapErrWithHint(op, gl.ErrNotFound, hint)
}

// withheld is the error of a connection GitLab answered null, which is how it
// answers a caller who may not read it. Read as an empty list, it would say
// there is nothing. needs says who may.
func withheld(op, what, needs string, said []toolutil.GraphQLError) error {
	if refused := toolutil.GraphQLTopLevelError(op, said); refused != nil {
		return toolutil.WrapErrWithHint(op, refused, needs)
	}
	return fmt.Errorf("%s: GitLab answered null in place of %s, so they are unknown rather than none: %s", op, what, needs)
}

// requirePath trims a path and refuses an empty one by its field's name.
func requirePath(field, value string) (string, error) {
	path := strings.TrimSpace(value)
	if path == "" {
		return "", toolutil.ErrFieldRequired(field)
	}
	return path, nil
}

// requireIDs refuses a list holding an ID no GitLab object has.
func requireIDs(field string, ids []int64) error {
	for _, id := range ids {
		if id <= 0 {
			return fmt.Errorf("%s must hold positive numeric IDs, got %d", field, id)
		}
	}
	return nil
}

// gids writes the global IDs of the numeric ids of one model. It never
// returns nil, since GitLab reads null and an empty list as two things.
func gids(model string, ids []int64) []string {
	out := make([]string, 0, len(ids))
	for _, id := range ids {
		out = append(out, toolutil.FormatGID(model, id))
	}
	return out
}

// gidNumber is the number a global ID ends in, or zero for one that ends in
// none.
func gidNumber(gid string) int64 {
	_, id, _ := toolutil.ParseGID(gid)
	return id
}
