// Copyright (c) 2026 José M. Requena Plens
// SPDX-License-Identifier: MIT

package actioncatalog

import (
	"errors"
	"fmt"
	"reflect"
	"slices"
	"sort"
	"strings"

	"github.com/modelcontextprotocol/go-sdk/mcp"

	"github.com/jmrplens/gitlab-mcp-server/v3/internal/finegrained"
	gitlabclient "github.com/jmrplens/gitlab-mcp-server/v3/internal/gitlab"
	"github.com/jmrplens/gitlab-mcp-server/v3/internal/tools/actiongrants"
	"github.com/jmrplens/gitlab-mcp-server/v3/internal/toolutil"
)

const (
	errCatalogNil       = "action catalog is nil"
	errToolNameRequired = "tool name is required"
)

// ActionID is the stable dynamic identifier for one GitLab action.
type ActionID string

// Action describes one executable GitLab action in the canonical catalog.
type Action struct {
	ID                     ActionID
	ToolName               string
	Domain                 string
	Name                   string
	Route                  toolutil.ActionRoute
	SchemaURI              string
	Aliases                []string
	Tags                   []string
	Usage                  string
	RelatedActions         []string
	Compatibility          toolutil.CompatibilityPolicy
	ReadOnly               bool
	Edition                string
	GitLabDotComOnly       bool
	SelfManagedOnly        bool
	EnterpriseBuildOnly    bool
	RegistrationFeatures   bool
	OwnerPackage           string
	IndividualTool         toolutil.IndividualToolSpec
	ContentKind            string
	NotFoundPolicy         string
	EmbeddedResourcePolicy string
	EmbeddedResource       string
	RichResultPolicy       string
	SchemaValidationNotes  []string
	RuntimeValidationNotes []string
	SpecBacked             bool
	Destructive            bool
	Idempotent             bool
	OpenWorld              bool
	// FineGrained is what a fine-grained personal access token needs for the
	// action, read from the generated table by canonical ID when the action
	// joins a catalog; nil when the table holds no row for it. It points into
	// the one table, so every catalog shares it.
	FineGrained *finegrained.Requirement
}

// GroupOptions contains metadata for creating a catalog group.
type GroupOptions struct {
	ToolName               string
	Title                  string
	Description            string
	Icons                  []mcp.Icon
	ReadOnly               bool
	FormatResult           toolutil.FormatResultFunc
	BaseDomain             string
	EnterpriseOnly         bool
	GitLabDotComOnly       bool
	CapabilityRequirements []string
	OwnerPackage           string
	SurfaceKind            SurfaceKind
}

// FilterOptions describes catalog-level filtering inputs.
type FilterOptions struct {
	ExcludeTools     []string
	ReadOnlyOnly     bool
	AllowedToolNames []string
}

// Group describes all actions exposed through one logical meta-tool group.
type Group struct {
	ToolName               string
	Title                  string
	Description            string
	Icons                  []mcp.Icon
	ReadOnly               bool
	FormatResult           toolutil.FormatResultFunc
	BaseDomain             string
	EnterpriseOnly         bool
	GitLabDotComOnly       bool
	CapabilityRequirements []string
	OwnerPackage           string
	SurfaceKind            SurfaceKind
	Actions                map[string]Action
	ActionOrder            []string
}

// Catalog stores deterministic groups and action lookup indexes. A Catalog is
// intended to be mutated during single-threaded initialization and then shared
// read-only; concurrent mutation is not supported.
//
// # What a catalog shares
//
// Every accessor returns copies of the Group and Action values, so a caller
// may set fields and append to slices without reaching the catalog. What the
// copies do not include is the route metadata: the InputSchema, OutputSchema
// and ParameterGuidance maps of every route are frozen and shared, between
// the copies, the catalog, and every other catalog derived from it by
// filtering or binding. The accessors used to deep-copy them, and in the HTTP
// pool, where a catalog is consulted several times for each of a thousand
// credentials, those copies were half of the process's heap. A consumer that
// must change a schema derives its own through [toolutil.DeriveSchema].
//
// # Shared and bound catalogs
//
// A catalog built once per configuration and cached for the process is marked
// with [Catalog.MarkShared]; its handlers are bound to no credential. Each
// server gets [Catalog.BindTo] of it: the same groups and actions, with the
// handlers rebuilt for that server's client. A bound catalog remembers the
// shared one it came from as its origin, and consumers that build something
// client-independent from a catalog (the dynamic search index, the tool
// manifest, the telemetry identifier) key it on [Catalog.SharedOrigin] so
// every server of one configuration shares one.
type Catalog struct {
	groups  map[string]Group
	actions map[ActionID]Action
	// shared records that this catalog is the process-lived copy of its
	// configuration, whose identity may key caches.
	shared bool
	// origin is the shared catalog a bound catalog was rebound from.
	origin *Catalog
}

// NewCatalog creates an empty action catalog.
func NewCatalog() *Catalog {
	return &Catalog{
		groups:  make(map[string]Group),
		actions: make(map[ActionID]Action),
	}
}

// FromActionMaps converts legacy route maps into a canonical catalog.
func FromActionMaps(routes map[string]toolutil.ActionMap) *Catalog {
	catalog, err := FromActionMapsWithError(routes)
	if err != nil {
		panic(fmt.Errorf("FromActionMaps: %w", err))
	}
	return catalog
}

// FromActionMapsWithError converts legacy route maps into a canonical catalog
// and reports invalid groups instead of panicking.
func FromActionMapsWithError(routes map[string]toolutil.ActionMap) (*Catalog, error) {
	catalog := NewCatalog()
	var errs []error
	toolNames := make([]string, 0, len(routes))
	for toolName := range routes {
		toolNames = append(toolNames, toolName)
	}
	sort.Strings(toolNames)
	for _, toolName := range toolNames {
		actions := routes[toolName]
		group := NewGroup(GroupOptions{ToolName: toolName})
		actionNames := make([]string, 0, len(actions))
		for actionName := range actions {
			actionNames = append(actionNames, actionName)
		}
		sort.Strings(actionNames)
		for _, actionName := range actionNames {
			group.SetAction(Action{Name: actionName, Route: actions[actionName]})
		}
		if err := catalog.AddGroup(group); err != nil {
			errs = append(errs, fmt.Errorf("%s: %w", toolName, err))
		}
	}
	return catalog, errors.Join(errs...)
}

// ToActionMaps returns legacy route maps for compatibility with existing
// schema resources, audits, and registration paths.
func ToActionMaps(catalog *Catalog) map[string]toolutil.ActionMap {
	if catalog == nil {
		return nil
	}
	return catalog.ActionMaps()
}

// NewGroup creates an action group with initialized maps.
func NewGroup(opts GroupOptions) Group {
	surfaceKind := opts.SurfaceKind
	if surfaceKind == "" {
		surfaceKind = SurfaceKindMetaGroup
	}
	return Group{
		ToolName:               strings.TrimSpace(opts.ToolName),
		Title:                  strings.TrimSpace(opts.Title),
		Description:            opts.Description,
		Icons:                  cloneIcons(opts.Icons),
		ReadOnly:               opts.ReadOnly,
		FormatResult:           opts.FormatResult,
		BaseDomain:             strings.TrimSpace(opts.BaseDomain),
		EnterpriseOnly:         opts.EnterpriseOnly,
		GitLabDotComOnly:       opts.GitLabDotComOnly,
		CapabilityRequirements: cloneStrings(opts.CapabilityRequirements),
		OwnerPackage:           strings.TrimSpace(opts.OwnerPackage),
		SurfaceKind:            surfaceKind,
		Actions:                make(map[string]Action),
	}
}

// SetAction inserts or replaces an action in the group.
func (g *Group) SetAction(action Action) {
	if g.Actions == nil {
		g.Actions = make(map[string]Action)
	}
	actionName := strings.TrimSpace(action.Name)
	if actionName == "" {
		return
	}
	if !slices.Contains(g.ActionOrder, actionName) {
		g.ActionOrder = append(g.ActionOrder, actionName)
	}
	g.Actions[actionName] = action
}

// ActionsInOrder returns group actions in deterministic action-name order.
func (g *Group) ActionsInOrder() []Action {
	order := append([]string(nil), g.ActionOrder...)
	if len(order) == 0 {
		order = make([]string, 0, len(g.Actions))
		for actionName := range g.Actions {
			order = append(order, actionName)
		}
	}
	sort.Strings(order)
	actions := make([]Action, 0, len(order))
	seen := make(map[string]struct{}, len(order))
	for _, actionName := range order {
		if _, ok := seen[actionName]; ok {
			continue
		}
		seen[actionName] = struct{}{}
		action, ok := g.Actions[actionName]
		if !ok {
			continue
		}
		actions = append(actions, action)
	}
	return actions
}

// ActionMap returns a legacy route map for this group. The map is the
// caller's; the routes in it share their schemas with the group, as every
// accessor of this package does (see [Catalog]).
func (g *Group) ActionMap() toolutil.ActionMap {
	routes := make(toolutil.ActionMap, len(g.Actions))
	for _, action := range g.ActionsInOrder() {
		routes[action.Name] = toolutil.CloneActionRoute(action.Route)
	}
	return routes
}

// AddGroup adds a complete group to the catalog.
func (c *Catalog) AddGroup(group Group) error {
	if c == nil {
		return errors.New(errCatalogNil)
	}
	if c.groups == nil {
		c.groups = make(map[string]Group)
	}
	if c.actions == nil {
		c.actions = make(map[ActionID]Action)
	}
	normalized, err := normalizeGroup(group)
	if err != nil {
		return err
	}
	if _, exists := c.groups[normalized.ToolName]; exists {
		return fmt.Errorf("duplicate action group %q", normalized.ToolName)
	}
	seenIDs := make(map[ActionID]struct{}, len(normalized.Actions))
	for _, action := range normalized.ActionsInOrder() {
		if _, exists := seenIDs[action.ID]; exists {
			return fmt.Errorf("duplicate action id %q", action.ID)
		}
		seenIDs[action.ID] = struct{}{}
		if _, exists := c.actions[action.ID]; exists {
			return fmt.Errorf("duplicate action id %q", action.ID)
		}
	}
	c.groups[normalized.ToolName] = normalized
	for _, action := range normalized.ActionsInOrder() {
		c.actions[action.ID] = action
	}
	return nil
}

// AddAction adds one action to an existing or newly-created group. When the
// group does not exist, callers may provide GroupOptions so the synthesized
// group carries the same metadata as a normal catalog group.
func (c *Catalog) AddAction(toolName string, action Action, groupOptions ...GroupOptions) error {
	if c == nil {
		return errors.New(errCatalogNil)
	}
	if len(groupOptions) > 1 {
		return errors.New("at most one group options value is supported")
	}
	toolName = strings.TrimSpace(toolName)
	if toolName == "" {
		return errors.New(errToolNameRequired)
	}
	next := c.Clone()
	group, ok := next.groups[toolName]
	if !ok {
		var err error
		group, err = newAddActionGroup(toolName, groupOptions)
		if err != nil {
			return err
		}
	}
	group.SetAction(action)
	if ok {
		delete(next.groups, toolName)
		for id, existing := range next.actions {
			if existing.ToolName == toolName {
				delete(next.actions, id)
			}
		}
	}
	if err := next.AddGroup(group); err != nil {
		return err
	}
	c.groups = next.groups
	c.actions = next.actions
	return nil
}

func newAddActionGroup(toolName string, groupOptions []GroupOptions) (Group, error) {
	opts := GroupOptions{ToolName: toolName}
	if len(groupOptions) == 0 {
		return NewGroup(opts), nil
	}
	opts = groupOptions[0]
	opts.ToolName = strings.TrimSpace(opts.ToolName)
	if opts.ToolName == "" {
		opts.ToolName = toolName
	}
	if opts.ToolName != toolName {
		return Group{}, fmt.Errorf("group options tool name %q does not match %q", opts.ToolName, toolName)
	}
	return NewGroup(opts), nil
}

// Group returns a copy of one group by tool name, sharing the route schemas
// as described on [Catalog].
func (c *Catalog) Group(toolName string) (Group, bool) {
	if c == nil {
		return Group{}, false
	}
	group, ok := c.groups[toolName]
	if !ok {
		return Group{}, false
	}
	return cloneGroup(group), true
}

// Action returns a copy of one action by canonical ID, sharing the route
// schemas as described on [Catalog].
func (c *Catalog) Action(id ActionID) (Action, bool) {
	if c == nil {
		return Action{}, false
	}
	action, ok := c.actions[id]
	if !ok {
		return Action{}, false
	}
	return cloneAction(action), true
}

// Groups returns copies of all groups sorted by tool name, sharing the route
// schemas as described on [Catalog].
func (c *Catalog) Groups() []Group {
	if c == nil {
		return nil
	}
	names := make([]string, 0, len(c.groups))
	for name := range c.groups {
		names = append(names, name)
	}
	sort.Strings(names)
	groups := make([]Group, 0, len(names))
	for _, name := range names {
		groups = append(groups, cloneGroup(c.groups[name]))
	}
	return groups
}

// Actions returns copies of all actions sorted by canonical ID, sharing the
// route schemas as described on [Catalog].
func (c *Catalog) Actions() []Action {
	if c == nil {
		return nil
	}
	ids := make([]string, 0, len(c.actions))
	for id := range c.actions {
		ids = append(ids, string(id))
	}
	sort.Strings(ids)
	actions := make([]Action, 0, len(ids))
	for _, id := range ids {
		actions = append(actions, cloneAction(c.actions[ActionID(id)]))
	}
	return actions
}

// ActionMaps returns a legacy route snapshot keyed by tool and action. The
// maps are the caller's; the routes share their schemas with the catalog.
func (c *Catalog) ActionMaps() map[string]toolutil.ActionMap {
	if c == nil {
		return nil
	}
	routes := make(map[string]toolutil.ActionMap, len(c.groups))
	for _, group := range c.Groups() {
		routes[group.ToolName] = group.ActionMap()
	}
	return routes
}

// MarkShared records that this catalog is the process-lived copy of its
// configuration and registers every route schema in it with
// [toolutil.ShareSchema], so the transforms every server derives from them
// are built once. Call it only from a cache that keeps the catalog for the
// rest of the process: a registered schema is never collected, and a
// catalog's identity may key other caches from then on.
func (c *Catalog) MarkShared() {
	if c == nil {
		return
	}
	c.shared = true
	for _, action := range c.actions {
		toolutil.ShareSchema(action.Route.InputSchema)
		toolutil.ShareSchema(action.Route.OutputSchema)
	}
}

// SharedOrigin returns the shared catalog this one is, or was bound from,
// and nil for a catalog that is neither. It is the identity to key a
// client-independent derivation on: every server of one configuration binds
// the same shared catalog, and a catalog nobody shared has no identity worth
// caching under.
func (c *Catalog) SharedOrigin() *Catalog {
	if c == nil {
		return nil
	}
	if c.origin != nil {
		return c.origin
	}
	if c.shared {
		return c
	}
	return nil
}

// BindTo returns this catalog with every handler rebuilt for client, through
// [toolutil.ActionRoute.BindTo]. The groups, the actions and the route
// metadata are the same; only the handlers are new, which is the whole
// per-credential cost of a surface built from a shared catalog. The result
// remembers this catalog's [Catalog.SharedOrigin] as its own.
func (c *Catalog) BindTo(client *gitlabclient.Client) *Catalog {
	if c == nil {
		return nil
	}
	bound := &Catalog{
		groups:  make(map[string]Group, len(c.groups)),
		actions: make(map[ActionID]Action, len(c.actions)),
		origin:  c.SharedOrigin(),
	}
	for name, group := range c.groups {
		cloned := cloneGroup(group)
		for actionName, action := range cloned.Actions {
			action.Route = action.Route.BindTo(client)
			cloned.Actions[actionName] = action
			bound.actions[action.ID] = action
		}
		bound.groups[name] = cloned
	}
	return bound
}

// CountGroups returns the number of groups in the catalog.
func (c *Catalog) CountGroups() int {
	if c == nil {
		return 0
	}
	return len(c.groups)
}

// CountActions returns the number of actions in the catalog.
func (c *Catalog) CountActions() int {
	if c == nil {
		return 0
	}
	return len(c.actions)
}

// Clone returns a copy of the catalog that may be added to and filtered
// without reaching the original, sharing the route schemas as described on
// [Catalog]. The copy is a new catalog with no shared origin: what is added
// to it afterwards makes it a different action set.
func (c *Catalog) Clone() *Catalog {
	if c == nil {
		return nil
	}
	clone := NewCatalog()
	for _, group := range c.Groups() {
		mustAddCatalogGroup(clone, group, "clone catalog")
	}
	return clone
}

func mustAddCatalogGroup(catalog *Catalog, group Group, operation string) {
	// AddGroup should not fail while cloning/filtering already-validated groups;
	// panic here so future catalog invariant drift is caught immediately.
	if err := catalog.AddGroup(group); err != nil {
		panic(fmt.Sprintf("%s: %v", operation, err))
	}
}

// Validate verifies that the catalog has a consistent, executable action index.
func (c *Catalog) Validate() error {
	if c == nil {
		return errors.New(errCatalogNil)
	}
	seenAliases := make(map[string]ActionID)
	for _, group := range c.Groups() {
		if err := validateCatalogGroup(group, seenAliases); err != nil {
			return err
		}
	}
	return nil
}

func validateCatalogGroup(group Group, seenAliases map[string]ActionID) error {
	if strings.TrimSpace(group.ToolName) == "" {
		return errors.New(errToolNameRequired)
	}
	for _, action := range group.ActionsInOrder() {
		if err := validateCatalogAction(group, action, seenAliases); err != nil {
			return err
		}
	}
	return nil
}

// requiresRouteBinder reports whether a group's actions must carry a binder.
//
// Every action that reaches GitLab must: a catalog is built once per
// configuration with a credential-less client and rebound per credential, so a
// route with no binder keeps whatever client its closure captured, which for
// the shared copy is the unbound one. That action would then refuse every call
// for every credential, and no domain test would see it, because the domain
// builds its route with a real client.
//
// The dynamic controller tools are the exception and the only one: gitlab_find_action
// and gitlab_execute_action close over the registry rather than a client, so
// they have no client to bind and nothing for a rebind to rebuild.
func requiresRouteBinder(group Group) bool {
	return group.SurfaceKind != SurfaceKindDynamicController
}

func validateCatalogAction(group Group, action Action, seenAliases map[string]ActionID) error {
	if strings.TrimSpace(action.Name) == "" {
		return fmt.Errorf("action name is required for tool %q", group.ToolName)
	}
	if action.Route.Handler == nil {
		return fmt.Errorf("action %q has nil handler", action.ID)
	}
	if action.Route.InputSchema == nil {
		return fmt.Errorf("action %q has nil input schema", action.ID)
	}
	if requiresRouteBinder(group) && action.Route.Bind == nil {
		return fmt.Errorf("action %q has no binder: build the route with a constructor that takes the client (RouteAction, RouteVoidAction, RouteActionWithRequest, DestructiveAction and the rest) or with ActionRoute.WithBoundHandler, so a shared catalog can rebuild its handler for each credential", action.ID)
	}
	if err := toolutil.ValidateRouteBinding(action.Route); err != nil {
		return fmt.Errorf("action %q: %w", action.ID, err)
	}
	if tool, actionName := toolutil.ParseMetaSchemaURI(action.SchemaURI); tool != action.ToolName || actionName != action.Name {
		return fmt.Errorf("action %q has malformed schema URI %q", action.ID, action.SchemaURI)
	}
	for _, alias := range action.Aliases {
		if err := recordCatalogAlias(seenAliases, action.ID, alias); err != nil {
			return err
		}
	}
	return nil
}

func recordCatalogAlias(seenAliases map[string]ActionID, actionID ActionID, alias string) error {
	alias = strings.TrimSpace(strings.ToLower(alias))
	if alias == "" {
		return nil
	}
	if existing, ok := seenAliases[alias]; ok && existing != actionID {
		return fmt.Errorf("alias %q maps to both %q and %q", alias, existing, actionID)
	}
	seenAliases[alias] = actionID
	return nil
}

// FilterReadOnlyGroups returns a cloned catalog containing only read-only groups.
func (c *Catalog) FilterReadOnlyGroups() *Catalog {
	if c == nil {
		return nil
	}
	filtered := NewCatalog()
	for _, group := range c.Groups() {
		if !group.ReadOnly {
			continue
		}
		mustAddCatalogGroup(filtered, group, "filter read-only groups")
	}
	return filtered
}

// FilterReadOnlyActions returns a cloned catalog containing only read-only
// actions, filtered at action granularity rather than group granularity.
//
// A group that mixes reads and writes keeps its read-only actions instead of
// disappearing entirely, which is what read-only mode promises: mutating
// operations are removed, reads keep working. Groups left without a single
// read-only action are dropped, and every surviving group is marked ReadOnly so
// derived tool annotations agree with the actions the group actually exposes
// (otherwise read-only tool pruning would remove the very tools this filter
// just built).
func (c *Catalog) FilterReadOnlyActions() *Catalog {
	if c == nil {
		return nil
	}
	filtered := NewCatalog()
	for _, group := range c.Groups() {
		readOnlyGroup := NewGroup(GroupOptions{
			ToolName:               group.ToolName,
			Title:                  group.Title,
			Description:            group.Description,
			Icons:                  group.Icons,
			ReadOnly:               true,
			FormatResult:           group.FormatResult,
			BaseDomain:             group.BaseDomain,
			EnterpriseOnly:         group.EnterpriseOnly,
			GitLabDotComOnly:       group.GitLabDotComOnly,
			CapabilityRequirements: group.CapabilityRequirements,
			OwnerPackage:           group.OwnerPackage,
			SurfaceKind:            group.SurfaceKind,
		})
		for _, action := range group.ActionsInOrder() {
			if !action.ReadOnly {
				continue
			}
			readOnlyGroup.SetAction(action)
		}
		if len(readOnlyGroup.Actions) == 0 {
			continue
		}
		mustAddCatalogGroup(filtered, readOnlyGroup, "filter read-only actions")
	}
	return filtered
}

// WithSafeModePreviews returns a cloned catalog in which every mutating action
// is replaced by a handler returning a [toolutil.SafeModePreview] naming that
// action, leaving read-only actions untouched.
//
// Safe Mode is a per-action policy, but dispatcher surfaces (meta-tools and the
// dynamic execute tool) expose one tool covering many actions, so intercepting
// at the tool level would block that tool's reads too. Rewriting the catalog
// instead keeps the interception exactly as granular as the policy: reads
// execute, writes preview, and the preview names the action rather than the
// dispatcher. Destructive is cleared on rewritten actions because nothing is
// executed, so there is nothing to confirm.
func (c *Catalog) WithSafeModePreviews() *Catalog {
	if c == nil {
		return nil
	}
	previewed := NewCatalog()
	for _, group := range c.Groups() {
		safeGroup := NewGroup(GroupOptions{
			ToolName:               group.ToolName,
			Title:                  group.Title,
			Description:            group.Description,
			Icons:                  group.Icons,
			ReadOnly:               group.ReadOnly,
			FormatResult:           group.FormatResult,
			BaseDomain:             group.BaseDomain,
			EnterpriseOnly:         group.EnterpriseOnly,
			GitLabDotComOnly:       group.GitLabDotComOnly,
			CapabilityRequirements: group.CapabilityRequirements,
			OwnerPackage:           group.OwnerPackage,
			SurfaceKind:            group.SurfaceKind,
		})
		for _, action := range group.ActionsInOrder() {
			if !action.ReadOnly {
				// Both halves of the route, so that binding the previewed
				// catalog to a client keeps the preview: a binder left in
				// place would rebuild the real handler.
				action.Route = action.Route.WithBoundHandler(nil, safeModeBinder(string(action.ID), action.Route.InputType))
				action.Route.Destructive = false
				action.Destructive = false
			}
			safeGroup.SetAction(action)
		}
		mustAddCatalogGroup(previewed, safeGroup, "apply safe mode previews")
	}
	return previewed
}

// safeModeBinder builds the preview handler for an action whatever client it
// is bound to: a preview executes nothing and needs none. inputType is the
// action's input type, whose secret fields the preview redacts.
func safeModeBinder(actionID string, inputType reflect.Type) func(*gitlabclient.Client) toolutil.ActionFunc {
	return func(*gitlabclient.Client) toolutil.ActionFunc {
		return toolutil.SafeModeActionFunc(actionID, inputType)
	}
}

// FilterAllowedToolNames returns a cloned catalog with only explicitly allowed tools.
func (c *Catalog) FilterAllowedToolNames(toolNames []string) *Catalog {
	if c == nil {
		return nil
	}
	if len(toolNames) == 0 {
		return c.Clone()
	}
	allowed := make(map[string]struct{}, len(toolNames))
	for _, toolName := range toolNames {
		allowed[toolName] = struct{}{}
	}
	filtered := NewCatalog()
	for _, group := range c.Groups() {
		if _, ok := allowed[group.ToolName]; !ok {
			continue
		}
		mustAddCatalogGroup(filtered, group, "filter allowed tool names")
	}
	return filtered
}

// Filter applies all catalog-level filters in a deterministic order.
//
// Its exclusion step is [Catalog.FilterExcludedTools], whose warning is
// computed against this catalog alone, so it is not how the server applies
// or reports --exclude-tools; see that method for why. The server calls
// tools.ExcludeFromCatalog instead.
func (c *Catalog) Filter(opts FilterOptions) *Catalog {
	if c == nil {
		return nil
	}
	filtered := c.FilterExcludedTools(opts.ExcludeTools)
	if opts.ReadOnlyOnly {
		filtered = filtered.FilterReadOnlyGroups()
	}
	// An empty allow-list keeps everything, which FilterAllowedToolNames
	// already answers on its own, so it is not asked here first.
	return filtered.FilterAllowedToolNames(opts.AllowedToolNames)
}

// DomainFromToolName returns the canonical dynamic domain for a meta-tool name.
func DomainFromToolName(toolName string) string {
	return strings.TrimPrefix(toolName, "gitlab_")
}

func normalizeGroup(group Group) (Group, error) {
	toolName := strings.TrimSpace(group.ToolName)
	if toolName == "" {
		return Group{}, errors.New(errToolNameRequired)
	}
	normalized := NewGroup(GroupOptions{
		ToolName:               toolName,
		Title:                  group.Title,
		Description:            group.Description,
		Icons:                  group.Icons,
		ReadOnly:               group.ReadOnly,
		FormatResult:           group.FormatResult,
		BaseDomain:             group.BaseDomain,
		EnterpriseOnly:         group.EnterpriseOnly,
		GitLabDotComOnly:       group.GitLabDotComOnly,
		CapabilityRequirements: group.CapabilityRequirements,
		OwnerPackage:           group.OwnerPackage,
		SurfaceKind:            group.SurfaceKind,
	})
	for _, action := range group.ActionsInOrder() {
		normalizedAction, err := normalizeAction(toolName, normalized.BaseDomain, action)
		if err != nil {
			return Group{}, err
		}
		normalized.SetAction(normalizedAction)
	}
	return normalized, nil
}

func normalizeAction(toolName, baseDomain string, action Action) (Action, error) {
	action.Name = strings.TrimSpace(action.Name)
	if action.Name == "" {
		return Action{}, fmt.Errorf("action name is required for tool %q", toolName)
	}
	action.ToolName = strings.TrimSpace(action.ToolName)
	if action.ToolName == "" {
		action.ToolName = toolName
	}
	if action.ToolName != toolName {
		return Action{}, fmt.Errorf("action %q belongs to tool %q, want %q", action.Name, action.ToolName, toolName)
	}
	action.Domain = strings.TrimSpace(action.Domain)
	if action.Domain == "" {
		action.Domain = strings.TrimSpace(baseDomain)
	}
	if action.Domain == "" {
		action.Domain = DomainFromToolName(action.ToolName)
	}
	expectedID := ActionID(action.Domain + "." + action.Name)
	if action.ID == "" {
		action.ID = expectedID
	} else if action.ID != expectedID {
		return Action{}, fmt.Errorf("action %q has id %q, want %q", action.Name, action.ID, expectedID)
	}
	if action.SchemaURI == "" {
		action.SchemaURI = toolutil.MetaSchemaURI(action.ToolName, action.Name)
	}
	if len(action.Aliases) == 0 {
		action.Aliases = action.Route.Aliases
	}
	if len(action.Tags) == 0 {
		action.Tags = action.Route.Tags
	}
	if action.Usage == "" {
		action.Usage = action.Route.Usage
	}
	if len(action.RelatedActions) == 0 {
		action.RelatedActions = action.Route.RelatedActions
	}
	action.Aliases = cloneStrings(action.Aliases)
	action.Tags = cloneStrings(action.Tags)
	action.RelatedActions = cloneStrings(action.RelatedActions)
	action.Compatibility = toolutil.CloneCompatibilityPolicy(action.Compatibility)
	action.SchemaValidationNotes = cloneStrings(action.SchemaValidationNotes)
	action.RuntimeValidationNotes = cloneStrings(action.RuntimeValidationNotes)
	// Set here rather than where the catalog is built, because the standalone
	// actions join a catalog after it is built and pass through here too.
	if action.FineGrained == nil {
		action.FineGrained = actiongrants.Requirement(string(action.ID))
	}
	// The route carries the ID for the dispatchers, which see the route and
	// not the action, and decide by it what a fine-grained session may run.
	action.Route.ActionID = string(action.ID)
	return cloneAction(action), nil
}

func cloneGroup(group Group) Group {
	cloned := Group{
		ToolName:               group.ToolName,
		Title:                  group.Title,
		Description:            group.Description,
		Icons:                  cloneIcons(group.Icons),
		ReadOnly:               group.ReadOnly,
		FormatResult:           group.FormatResult,
		BaseDomain:             group.BaseDomain,
		EnterpriseOnly:         group.EnterpriseOnly,
		GitLabDotComOnly:       group.GitLabDotComOnly,
		CapabilityRequirements: cloneStrings(group.CapabilityRequirements),
		OwnerPackage:           group.OwnerPackage,
		SurfaceKind:            group.SurfaceKind,
		Actions:                make(map[string]Action, len(group.Actions)),
		ActionOrder:            cloneStrings(group.ActionOrder),
	}
	for name, action := range group.Actions {
		cloned.Actions[name] = cloneAction(action)
	}
	return cloned
}

// cloneAction copies an action so the caller owns its slices and its
// individual-tool and compatibility metadata, while the route keeps sharing
// its frozen schema maps (see [Catalog]).
func cloneAction(action Action) Action {
	action.Route = toolutil.CloneActionRoute(action.Route)
	action.IndividualTool = toolutil.CloneIndividualToolSpec(action.IndividualTool)
	action.Compatibility = toolutil.CloneCompatibilityPolicy(action.Compatibility)
	action.Aliases = cloneStrings(action.Aliases)
	action.Tags = cloneStrings(action.Tags)
	action.RelatedActions = cloneStrings(action.RelatedActions)
	action.SchemaValidationNotes = cloneStrings(action.SchemaValidationNotes)
	action.RuntimeValidationNotes = cloneStrings(action.RuntimeValidationNotes)
	return action
}

func cloneIcons(icons []mcp.Icon) []mcp.Icon {
	return append([]mcp.Icon(nil), icons...)
}

func cloneStrings(values []string) []string {
	return append([]string(nil), values...)
}
