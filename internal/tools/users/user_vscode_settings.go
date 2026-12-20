// Copyright (c) 2026 José M. Requena Plens
// SPDX-License-Identifier: MIT

package users

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"slices"
	"strconv"
	"strings"
	"time"

	gl "gitlab.com/gitlab-org/api/client-go/v3"

	gitlabclient "github.com/jmrplens/gitlab-mcp-server/v3/internal/gitlab"
	"github.com/jmrplens/gitlab-mcp-server/v3/internal/toolutil"
)

// The VS Code Settings Sync routes (lib/api/vs_code/settings/vs_code_settings_sync.rb),
// the store the Web IDE and VS Code sync a user's settings through. Every
// route takes an optional settings context hash between settings_sync and
// v1, which scopes the extensions resource to one Web IDE context; GitLab
// keeps one record of every other resource whatever the hash. client-go has
// no method for any of them.
const (
	vscodeSettingsRoot   = "vscode/settings_sync"
	vscodeResourcePath   = "v1/resource/"
	opVSCodeManifest     = "user_vscode_settings_manifest"
	opVSCodeList         = "user_vscode_settings_list"
	opVSCodeGet          = "user_vscode_settings_get"
	opVSCodeUpdate       = "user_vscode_settings_update"
	opVSCodeDeleteAll    = "user_vscode_settings_delete_all"
	vscodeResourceHint   = "resource_name must be one of settings, extensions, globalState, machines, keybindings, snippets, tasks or profiles; the extensions resource needs a settings_context_hash"
	vscodeDefaultMachine = "machines"
)

// vscodeResourceNames are the resources GitLab stores
// (VsCode::Settings::SETTINGS_TYPES in lib/vs_code/settings.rb).
var vscodeResourceNames = []string{"settings", "extensions", "globalState", "machines", "keybindings", "snippets", "tasks", "profiles"}

// VSCodeContextInput holds the settings context hash the manifest and the
// delete take.
type VSCodeContextInput struct {
	SettingsContextHash string `json:"settings_context_hash,omitempty" jsonschema:"Settings context hash, which scopes the extensions resource to one Web IDE context. Left out, the routes without a context are used"`
}

// VSCodeResourceInput names a resource of the caller's synced settings.
type VSCodeResourceInput struct {
	ResourceName        string `json:"resource_name"                   jsonschema:"Name of the resource: settings, extensions, globalState, machines, keybindings, snippets, tasks or profiles,required"`
	SettingsContextHash string `json:"settings_context_hash,omitempty" jsonschema:"Settings context hash, which the extensions resource requires and the others ignore"`
}

// VSCodeResourceGetInput names one stored version of a resource.
type VSCodeResourceGetInput struct {
	ResourceName        string `json:"resource_name"                   jsonschema:"Name of the resource: settings, extensions, globalState, machines, keybindings, snippets, tasks or profiles,required"`
	ID                  string `json:"id"                              jsonschema:"ID of the stored version, the last segment of a reference url user.vscode_settings_list answers or the value the manifest maps the resource to. GitLab keeps one version of each resource and answers it whatever the ID,required"`
	SettingsContextHash string `json:"settings_context_hash,omitempty" jsonschema:"Settings context hash, which the extensions resource requires and the others ignore"`
}

// VSCodeResourceUpdateInput is the content to store for a resource.
type VSCodeResourceUpdateInput struct {
	ResourceName        string `json:"resource_name"                   jsonschema:"Name of the resource: settings, extensions, globalState, keybindings, snippets, tasks or profiles. GitLab stores nothing for machines,required"`
	Content             string `json:"content"                         jsonschema:"The resource's content as VS Code syncs it, usually a JSON document serialized as a string,required"`
	Version             int64  `json:"version"                         jsonschema:"Version of the resource's format as VS Code numbers it, such as 2 for settings,required"`
	SettingsContextHash string `json:"settings_context_hash,omitempty" jsonschema:"Settings context hash, which the extensions resource requires and the others ignore"`
}

// vscodeUpdateContentType is the Content-Type the POST is sent with. The
// settings_sync resource declares content_type :json twice, for
// application/json and then for text/plain, and Grape keeps one MIME type per
// format, the last, so it answers application/json with 415 and parses a
// text/plain body as JSON, which is what VS Code sends.
const vscodeUpdateContentType = "text/plain"

// vscodeUpdateBody is the JSON body of the POST. GitLab reads content and
// version from the params without declaring them, so the live record lists
// neither, and CreateOrUpdateService refuses a resource without both.
type vscodeUpdateBody struct {
	Content string `json:"content"`
	Version int64  `json:"version"`
}

// VSCodeManifestOutput is the manifest of the caller's synced settings,
// API::VsCode::Settings::Entities::VsCodeManifest: the latest stored version
// of each resource by name, and the session. Each version is published as the
// bare ID, whatever release spelled it (see [vscodeVersionID]).
type VSCodeManifestOutput struct {
	toolutil.HintableOutput
	Latest  map[string]string `json:"latest,omitempty"`
	Session string            `json:"session"`
}

// VSCodeReferenceOutput is a reference to a stored version of a resource,
// API::VsCode::Settings::Entities::VsCodeSettingReference: the URL it is
// read from and when it was stored, as Unix seconds.
type VSCodeReferenceOutput struct {
	URL     string `json:"url"`
	Created int64  `json:"created"`
}

// VSCodeReferenceListOutput holds the references to a resource's versions.
type VSCodeReferenceListOutput struct {
	toolutil.HintableOutput
	ResourceName string                  `json:"resource_name"`
	References   []VSCodeReferenceOutput `json:"references"`
}

// VSCodeMachineOutput is one machine of the machines resource.
type VSCodeMachineOutput struct {
	ID       int64  `json:"id"`
	Name     string `json:"name"`
	Platform string `json:"platform"`
}

// VSCodeSettingOutput is a stored resource,
// API::VsCode::Settings::Entities::VsCodeSetting. GitLab answers 204 with no
// body when the resource was never stored, which Found says.
type VSCodeSettingOutput struct {
	toolutil.HintableOutput
	ResourceName string                `json:"resource_name"`
	Found        bool                  `json:"found"`
	Content      string                `json:"content,omitempty"`
	Machines     []VSCodeMachineOutput `json:"machines,omitempty"`
	Version      int64                 `json:"version,omitempty"`
	MachineID    string                `json:"machine_id,omitempty"`
}

// vscodeSettingAnswer is the stored resource as GitLab spells it, machineId
// in the camel case the VS Code client reads.
type vscodeSettingAnswer struct {
	Content   string                `json:"content"`
	Machines  []VSCodeMachineOutput `json:"machines"`
	Version   int64                 `json:"version"`
	MachineID string                `json:"machineId"`
}

// VSCodeUpdateOutput is the result of storing a resource: GitLab answers
// "OK" and the stored version's UUID in the ETag header.
type VSCodeUpdateOutput struct {
	toolutil.HintableOutput
	ResourceName string `json:"resource_name"`
	Stored       bool   `json:"stored"`
	ETag         string `json:"etag,omitempty"`
}

// VSCodeDeleteAllOutput is the result of deleting every stored resource.
type VSCodeDeleteAllOutput struct {
	toolutil.HintableOutput
	Deleted bool `json:"deleted" jsonschema:"True once GitLab has deleted every synced VS Code setting of the caller"`
}

// vscodePath builds a Settings Sync path, with the context hash between the
// root and v1 when one is given.
func vscodePath(contextHash, rest string) string {
	if contextHash == "" {
		return vscodeSettingsRoot + "/" + rest
	}
	return vscodeSettingsRoot + "/" + gl.PathEscape(contextHash) + "/" + rest
}

// checkVSCodeResource refuses a resource name GitLab would refuse, before
// anything is sent.
func checkVSCodeResource(op, name string) error {
	if name == "" {
		return toolutil.WrapErrWithMessage(op, toolutil.ErrFieldRequired("resource_name"))
	}
	if !slices.Contains(vscodeResourceNames, name) {
		return toolutil.WrapErrWithMessage(op, fmt.Errorf("resource_name %q is not one GitLab stores: %s", name, strings.Join(vscodeResourceNames, ", ")))
	}
	return nil
}

// VSCodeSettingsManifest reads the manifest of the caller's synced settings
// (GET /vscode/settings_sync(/:settings_context_hash)/v1/manifest).
func VSCodeSettingsManifest(ctx context.Context, client *gitlabclient.Client, input VSCodeContextInput) (VSCodeManifestOutput, error) {
	if err := ctx.Err(); err != nil {
		return VSCodeManifestOutput{}, err
	}
	var out VSCodeManifestOutput
	if _, err := accountGet(ctx, client, vscodePath(input.SettingsContextHash, "v1/manifest"), nil, &out); err != nil {
		return VSCodeManifestOutput{}, toolutil.WrapErr(opVSCodeManifest, err)
	}
	for name, version := range out.Latest {
		out.Latest[name] = vscodeVersionID(version)
	}
	return out, nil
}

// vscodeVersionID reads the version ID out of an entity tag. GitLab wrote the
// bare UUID up to 19.6, both in the manifest and in the ETag header, and
// writes it as a weak tag, W/"uuid", from 19.7 (lib/vs_code/settings.rb).
// What the get action takes and a reference's URL ends with is the UUID at
// every release.
func vscodeVersionID(etag string) string {
	return strings.Trim(strings.TrimPrefix(etag, "W/"), `"`)
}

// VSCodeSettingsList lists the references to a resource's stored versions
// (GET /vscode/settings_sync(/:settings_context_hash)/v1/resource/:resource_name).
func VSCodeSettingsList(ctx context.Context, client *gitlabclient.Client, input VSCodeResourceInput) (VSCodeReferenceListOutput, error) {
	if err := ctx.Err(); err != nil {
		return VSCodeReferenceListOutput{}, err
	}
	if err := checkVSCodeResource(opVSCodeList, input.ResourceName); err != nil {
		return VSCodeReferenceListOutput{}, err
	}
	var refs []VSCodeReferenceOutput
	path := vscodePath(input.SettingsContextHash, vscodeResourcePath+gl.PathEscape(input.ResourceName))
	if _, err := accountGet(ctx, client, path, nil, &refs); err != nil {
		return VSCodeReferenceListOutput{}, toolutil.WrapErrWithStatusHint(opVSCodeList, err, http.StatusBadRequest, vscodeResourceHint)
	}
	if refs == nil {
		refs = []VSCodeReferenceOutput{}
	}
	return VSCodeReferenceListOutput{ResourceName: input.ResourceName, References: refs}, nil
}

// VSCodeSettingsGet reads a stored resource (GET
// /vscode/settings_sync(/:settings_context_hash)/v1/resource/:resource_name/:id).
func VSCodeSettingsGet(ctx context.Context, client *gitlabclient.Client, input VSCodeResourceGetInput) (VSCodeSettingOutput, error) {
	if err := ctx.Err(); err != nil {
		return VSCodeSettingOutput{}, err
	}
	if err := checkVSCodeResource(opVSCodeGet, input.ResourceName); err != nil {
		return VSCodeSettingOutput{}, err
	}
	if strings.TrimSpace(input.ID) == "" {
		return VSCodeSettingOutput{}, toolutil.WrapErrWithMessage(opVSCodeGet, toolutil.ErrFieldRequired("id"))
	}
	var answer vscodeSettingAnswer
	path := vscodePath(input.SettingsContextHash, vscodeResourcePath+gl.PathEscape(input.ResourceName)+"/"+gl.PathEscape(input.ID))
	resp, err := accountGet(ctx, client, path, nil, &answer)
	if err != nil {
		return VSCodeSettingOutput{}, toolutil.WrapErrWithStatusHint(opVSCodeGet, err, http.StatusBadRequest, vscodeResourceHint)
	}
	return VSCodeSettingOutput{
		ResourceName: input.ResourceName,
		Found:        resp == nil || resp.StatusCode != http.StatusNoContent,
		Content:      answer.Content, Machines: answer.Machines, Version: answer.Version, MachineID: answer.MachineID,
	}, nil
}

// VSCodeSettingsUpdate stores a resource, creating it or replacing its
// content (POST /vscode/settings_sync(/:settings_context_hash)/v1/resource/:resource_name).
func VSCodeSettingsUpdate(ctx context.Context, client *gitlabclient.Client, input VSCodeResourceUpdateInput) (VSCodeUpdateOutput, error) {
	if err := ctx.Err(); err != nil {
		return VSCodeUpdateOutput{}, err
	}
	if err := checkVSCodeResource(opVSCodeUpdate, input.ResourceName); err != nil {
		return VSCodeUpdateOutput{}, err
	}
	if input.ResourceName != vscodeDefaultMachine {
		if input.Content == "" {
			return VSCodeUpdateOutput{}, toolutil.WrapErrWithMessage(opVSCodeUpdate, toolutil.ErrFieldRequired("content"))
		}
		if input.Version <= 0 {
			return VSCodeUpdateOutput{}, toolutil.ErrRequiredInt64(opVSCodeUpdate, "version")
		}
	}
	path := vscodePath(input.SettingsContextHash, vscodeResourcePath+gl.PathEscape(input.ResourceName))
	var answer json.RawMessage
	resp, err := accountPostAs(ctx, client, path, vscodeUpdateContentType, vscodeUpdateBody{Content: input.Content, Version: input.Version}, &answer)
	if err != nil {
		return VSCodeUpdateOutput{}, toolutil.WrapErrWithStatusHint(opVSCodeUpdate, err, http.StatusBadRequest, vscodeResourceHint)
	}
	out := VSCodeUpdateOutput{ResourceName: input.ResourceName, Stored: true}
	if resp != nil {
		out.ETag = vscodeVersionID(resp.Header.Get("Etag"))
	}
	return out, nil
}

// VSCodeSettingsDeleteAll deletes every resource the caller stored (DELETE
// /vscode/settings_sync(/:settings_context_hash)/v1/collection), whatever
// the context hash names.
func VSCodeSettingsDeleteAll(ctx context.Context, client *gitlabclient.Client, input VSCodeContextInput) (VSCodeDeleteAllOutput, error) {
	if err := ctx.Err(); err != nil {
		return VSCodeDeleteAllOutput{}, err
	}
	var answer json.RawMessage
	if _, err := accountDelete(ctx, client, vscodePath(input.SettingsContextHash, "v1/collection"), nil, &answer); err != nil {
		return VSCodeDeleteAllOutput{}, toolutil.WrapErrWithMessage(opVSCodeDeleteAll, err)
	}
	return VSCodeDeleteAllOutput{Deleted: true}, nil
}

// FormatVSCodeManifestMarkdownString renders the manifest as a card listing
// the latest version of each resource.
func FormatVSCodeManifestMarkdownString(o VSCodeManifestOutput) string {
	var b strings.Builder
	card := toolutil.NewCard(&b, "VS Code Settings Sync Manifest")
	card.Field("Session", o.Session)
	if len(o.Latest) > 0 {
		names := make([]string, 0, len(o.Latest))
		for name := range o.Latest {
			names = append(names, name)
		}
		slices.Sort(names)
		table := card.Table("Latest versions", "Resource", "Version ID")
		for _, name := range names {
			table.Row(toolutil.EscapeMdTableCell(name), toolutil.MdCodeSpanCell(o.Latest[name]))
		}
	}
	card.End(toolutil.HintAction(actionUserVSCodeGet, "read a resource's stored content"))
	return b.String()
}

// FormatVSCodeReferenceListMarkdownString renders the references to a
// resource's stored versions.
func FormatVSCodeReferenceListMarkdownString(o VSCodeReferenceListOutput) string {
	if len(o.References) == 0 {
		return toolutil.EmptyMessage("stored versions of " + o.ResourceName)
	}
	var b strings.Builder
	toolutil.WriteListHeading(&b, "Stored versions of "+o.ResourceName, len(o.References), toolutil.PaginationOutput{})
	b.WriteString(toolutil.MarkdownTableHeader("URL", "Stored"))
	for _, ref := range o.References {
		stored := strconv.FormatInt(ref.Created, 10)
		if ref.Created > 0 {
			stored = time.Unix(ref.Created, 0).UTC().Format(time.RFC3339)
		}
		b.WriteString(toolutil.MarkdownTableRow(toolutil.MdCodeSpanCell(ref.URL), stored))
	}
	toolutil.WriteListFooter(&b, toolutil.PaginationOutput{}, false,
		toolutil.HintAction(actionUserVSCodeGet, "read the stored content"))
	return b.String()
}

// FormatVSCodeSettingMarkdownString renders a stored resource.
func FormatVSCodeSettingMarkdownString(o VSCodeSettingOutput) string {
	var b strings.Builder
	card := toolutil.NewCard(&b, "VS Code Setting: "+o.ResourceName)
	if !o.Found {
		card.Note("Nothing is stored for this resource.")
		card.End(toolutil.HintAction(actionUserVSCodeUpdate, "store the resource"))
		return b.String()
	}
	card.Int("Version", o.Version)
	card.Code("Machine ID", o.MachineID)
	if len(o.Machines) > 0 {
		table := card.Table("Machines", "ID", "Name", "Platform")
		for _, m := range o.Machines {
			table.Row(strconv.FormatInt(m.ID, 10), toolutil.EscapeMdTableCell(m.Name), toolutil.EscapeMdTableCell(m.Platform))
		}
	}
	if o.Content != "" {
		card.Fence("Content", "", o.Content)
	}
	card.End()
	return b.String()
}

// FormatVSCodeUpdateMarkdownString renders the store of a resource.
func FormatVSCodeUpdateMarkdownString(o VSCodeUpdateOutput) string {
	var b strings.Builder
	card := toolutil.NewCard(&b, "VS Code Setting Stored")
	card.Field("Resource", o.ResourceName)
	card.Bool("Stored", o.Stored)
	card.Code("Version ID", o.ETag)
	card.End(toolutil.HintAction(actionUserVSCodeManifest, "read the manifest of every stored resource"))
	return b.String()
}

// FormatVSCodeDeleteAllMarkdownString renders the delete of every resource.
func FormatVSCodeDeleteAllMarkdownString(o VSCodeDeleteAllOutput) string {
	var b strings.Builder
	card := toolutil.NewCard(&b, "VS Code Settings Deleted")
	card.Bool("Deleted", o.Deleted)
	card.End()
	return b.String()
}
