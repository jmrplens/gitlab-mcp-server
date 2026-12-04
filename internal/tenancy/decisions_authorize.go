// Copyright (c) 2026 José M. Requena Plens
// SPDX-License-Identifier: MIT

package tenancy

// authorizeDecisions are the rows that answer "what may it do?" (spec:
// The five questions): the surface a credential's scopes, the instance's tier
// and the operator's configuration leave, the local files a stdio process may
// reach, the destinations a client may dial, the response profile and cache
// hints a session is given, which subscriptions may be made at all, and what a
// fine-grained token is withheld, whatever its grant (AUT-007) or for want of
// one (AUT-008).
//
// Authority is the credential's own, which is why most of these are class C:
// two credentials of one tenant may carry different scopes and so be served
// different surfaces. A narrowed surface says why (Withheld), a tier narrowing
// included since issue 956 answered F-10.
//
//nolint:maintidx // one table of data, cyclomatic complexity 1: its length is the number of decisions it declares.
func authorizeDecisions() []Decision {
	// One sentence for every surface that answers a withheld call: the
	// dynamic registry in execute, and the meta surface before the SDK
	// validates the action argument (issue 1282), which the call middleware
	// enforces.
	withheld := refuse(pkgActionCatalog, "Withheld.Message")
	metaWithheld := enforce(pkgVisibility, "NarrowedCallMiddleware")
	filter := refuse(pkgTools, "FilterActionCatalog")
	narrowed := func(answer Answer) []Refusal {
		return []Refusal{
			{Methods: []string{"tools/call"}, Channel: Withheld, Answer: answer, At: withheld},
			{Methods: []string{"tools/list"}, Channel: Absent, Answer: answer, At: filter},
		}
	}
	notSubscribable := refuse(pkgSubscriptions, "ErrNotSubscribable")
	inaccessible := refuse(pkgSubscriptions, "ErrInaccessible")
	wire := refuse(pkgServer, "wireSubscribeError")

	return []Decision{
		{
			// What read_api reaches is not the read-only surface: it is decided
			// per action from the requests the action sends, which the
			// generated table carries (ADR-0026), so a read GitLab refuses
			// read_api is withheld and a write GitLab accepts from it (one
			// authenticated by another credential the caller passes, one that
			// writes a file on the server's machine) is served. The operator's
			// read-only (AUT-004) is a separate narrowing applied before this
			// one.
			//
			// A fine-grained token is the exception, and why F-17 left this row:
			// its scope list is the single value granular, which says nothing
			// about what it may do, so it is unknown authority (INV-008) and
			// never narrowed by that list; the operator's read-only (AUT-004)
			// still applies to it. GitLab judges its writes per call against
			// the permissions it was granted (issue 952, ADR-0024).
			ID: "AUT-001", Question: Authorize, Kind: Rule, Class: ClassC, Disposition: Ruled,
			Resource: "the actions a credential carrying read_api and not api is served: those GitLab accepts from read_api, derived per action from what it sends; a fine-grained token excepted",
			Key:      KeyEntry, StdioKey: KeyProcess,
			Decided:  []string{"ADR-0018", "ADR-0024", "ADR-0026", "issue 952"},
			Refusals: narrowed(WidenScope),
			Sites: []Site{
				enforce(pkgGitLab, "FineGrained"),
				enforce(pkgGitLab, "WriteCapable"),
				enforce(pkgGitLab, "NarrowToTokenScope"),
				enforce(pkgTools, "FilterActionCatalog"),
				enforce(pkgActionCatalog, "Catalog.FilterReachableWith"),
				enforce(pkgVisibility, "Apply"),
				metaWithheld,
				withheld,
			},
		},
		{
			// A fine-grained token's list is read as unknown here too
			// (CatalogScopes), by the filter and by the key that names its
			// catalog alike, so no group is removed on the strength of a legacy
			// scope such a token cannot carry.
			ID: "AUT-002", Question: Authorize, Kind: Rule, Class: ClassC, Disposition: Ruled,
			Resource: "the catalog groups a credential without admin_mode loses whole",
			Key:      KeyEntry, StdioKey: KeyProcess,
			Refusals: narrowed(WidenScope),
			Sites: []Site{
				enforce(pkgGitLab, "CatalogScopes"),
				enforce(pkgTools, "FilterScopeFilteredCatalog"),
				metaWithheld,
				withheld,
			},
		},
		{
			// A tier neither the license, a namespace plan nor, on GitLab.com,
			// a group membership answers for is Free, the one place unknown
			// authority resolves narrow (INV-008
			// resolves it high everywhere else, ADM-003's scopes included).
			// Issue 952 kept it and recorded it as that invariant's exception,
			// which is why F-09 left this row: Free is the truth on a CE build
			// and on an unlicensed enterprise one. Every enterprise build that
			// reaches Free this way warns, naming GITLAB_MCP_TIER and --tier
			// (issue 900), an unlicensed one included: only an administrator
			// may read the license, so the server cannot tell it from a
			// licensed instance whose license the caller may not read, which
			// is the case the warning is for.
			//
			// On GitLab.com a third question is asked when the license gave no
			// answer and no namespace plan answered Ultimate (issue 1224): the
			// top-level groups the caller reaches, each with whether its plan
			// carries a Premium and an Ultimate feature, since GitLab.com shows
			// a plan only to a caller who administers the namespace while it
			// serves a licensed feature to every member. A license answer is
			// final and nothing else is asked after it; otherwise the higher of
			// the namespace and membership answers wins, and the pages are
			// bounded as the namespace pages are.
			//
			// Issue 1782 told a step GitLab answered from one it did not. A
			// refusal, an empty page, a fine-grained token's null nodes and the
			// page bound are answers. No status at all (a deadline, a network
			// failure, a body that does not decode), a redirect not followed,
			// 408, 429, a 5xx after the retries, a membership answer with no
			// groups connection, and a document refused, or a page with a
			// group null, for anything but the caller's permission
			// are not: such a step lowers nothing (the asymmetry INV-008 records)
			// and leaves the tier provisional, the best known so far, which
			// the build warns about, unless it is already Ultimate. The tier
			// is asked when an entry is built; a provisional one is asked
			// again until a probe answers it whole (AUT-010), and one answered
			// whole is kept while the entry lives (POL-007), as a namespace
			// plan always was, so a plan or a membership that changes reaches
			// a caller when the entry is next built, after it goes unused
			// (POL-004) or is evicted. A stdio process asks its own provisional
			// tier again on the same schedule and moves the catalog in place
			// when a probe resolves another (AUT-010, issue 1822).
			ID: "AUT-003", Question: Authorize, Kind: Rule, Class: ClassE, Disposition: Valued,
			Resource: "the licensing tier, and the namespace and top-level group pages read to detect it",
			Key:      KeyEntry, StdioKey: KeyProcess,
			Values: []string{"TierNamespacePageSize", "TierNamespaceMaxPages", "TierMembershipPageSize", "TierMembershipMaxPages", "TierMembershipTimeout"},
			Source: Constant, Zero: ZeroNotApplicable,
			Fixed: "the pages bound what detecting the tier costs at every entry build and re-detection, and a caller " +
				"past them resolves lower than it should, which --tier answers, while a warning says so only when an " +
				"enterprise instance falls back to Free; the membership step's clock bounds the one step the " +
				"others could starve, and a step it ends is left unread, so the tier is provisional, warned " +
				"about and asked again (AUT-010): the operator's lever is the tier itself rather than the pages " +
				"read to guess it",
			Flags: []string{"--tier"}, Envs: []string{"GITLAB_MCP_TIER"}, Malformed: RefuseStartup,
			// Issue 956 answered F-10: the actions the tier filter removed are
			// recorded beside the scope and operator narrowings, so a call for
			// one is answered as existing and needing a higher tier, and a
			// cross-link to one is published like any withheld action's. The
			// answer is Ask the operator: the caller cannot change the license,
			// and an operator can pin the tier when detection was wrong, which
			// the answer says where the tier was detected rather than pinned.
			// An action the operator excluded by name is never recorded, so
			// no answer names one (AUT-004).
			// Issue 1239: a param of a served action that the tier pruned
			// from its schema is refused with the tier it needs before
			// anything is sent, by every dispatcher and, ahead of the SDK's
			// validation, by the call middleware, rather than sent through
			// the meta surface or refused as unknown. The answer is the
			// tier's, Ask the operator, and allows a detected tier may be
			// wrong.
			// Issue 1491: from GitLab 19.6 the version answer carries the
			// plan the instance is licensed for, told to every caller that
			// may read the metadata, and it is the probe's first question.
			// A recognized plan, free included, settles the tier and nothing
			// else is asked, so a non-administrator on a licensed instance
			// resolves the license's tier and free is an answer, not this
			// row's exception; a null plan, subscriptions held per
			// namespace, skips the license; an absent key, a value outside
			// the four plans, a release before 19.6 and a version the token
			// was refused ask the questions above as before. The membership
			// step is asked besides GitLab.com where a null plan says
			// subscriptions are held per namespace and on an enterprise
			// build from 18.11 with no recognized plan, whose groups answer
			// from the instance license (true licensed, false unlicensed,
			// both answers); a first pass that returned no group asks the
			// groups themselves without topLevelOnly, under the same page
			// size and bound.
			Decided: []string{"issue 900", "issue 952", "issue 1224", "issue 956", "issue 1239", "issue 1782", "issue 1491"},
			Refusals: []Refusal{
				{Methods: []string{"tools/call"}, Channel: Withheld, Answer: AskOperator, At: withheld},
				{
					Methods: []string{"tools/list"}, Channel: Absent, Answer: AskOperator,
					At: refuse(pkgTools, "filterActionSpecGroupsByTier"),
				},
				{
					Methods: []string{"tools/call"}, Channel: ToolError, Answer: AskOperator,
					At: refuse(pkgToolutil, "TierPrunedParamsRefusal"),
				},
			},
			Sites: []Site{
				alias(pkgGitLab, "namespacePlanPageSize", "TierNamespacePageSize"),
				alias(pkgGitLab, "namespacePlanMaxPages", "TierNamespaceMaxPages"),
				alias(pkgGitLab, "membershipPageSize", "TierMembershipPageSize"),
				alias(pkgGitLab, "membershipMaxPages", "TierMembershipMaxPages"),
				alias(pkgGitLab, "membershipTimeout", "TierMembershipTimeout"),
				enforce(pkgGitLab, "membershipContext"),
				enforce(pkgGitLab, "Client.DetectTier"),
				enforce(pkgGitLab, "Client.ResolveTier"),
				enforce(pkgGitLab, "Client.tierFromInstancePlan"),
				enforce(pkgGitLab, "Client.membershipStepApplies"),
				enforce(pkgGitLab, "tierReadUnresolved"),
				enforce(pkgServer, "warnStdioProvisionalTier"),
				enforce(pkgTools, "TierWithheld"),
				refuse(pkgTools, "filterActionSpecGroupsByTier"),
				enforce(pkgTools, "pruneSpecFieldsByTier"),
				enforce(pkgToolutil, "TierPrunedFields"),
				enforce(pkgToolutil, "TierPrunedParams"),
				enforce(pkgVisibility, "ToolActions.TierPrunedRefusal"),
				refuse(pkgToolutil, "TierPrunedParamsRefusal"),
				metaWithheld,
				withheld,
			},
		},
		{
			ID: "AUT-004", Question: Authorize, Kind: Rule, Class: ClassP, Disposition: Ruled,
			Resource: "the operator's exclusions, read-only mode and safe-mode previews",
			Key:      KeyDeployment, StdioKey: KeyDeployment,
			Source: Configurable, Flags: []string{"--read-only", "--safe-mode", "--exclude-tools"},
			Envs:   []string{"GITLAB_MCP_READ_ONLY", "GITLAB_MCP_SAFE_MODE", "GITLAB_MCP_EXCLUDE_TOOLS"},
			Config: []string{"ReadOnly", "SafeMode", "ExcludeTools"}, Malformed: RefuseStartup,
			Refusals: narrowed(AskOperator),
			Sites: []Site{
				enforce(pkgTools, "FilterActionCatalog"),
				enforce(pkgVisibility, "Apply"),
				metaWithheld,
				withheld,
			},
		},
		{
			// AUTOPILOT sets it too, as the alias IsYOLOMode consults only when
			// GITLAB_MCP_YOLO_MODE is unset. It is left out of Envs on purpose:
			// it is a convention other agent tooling sets, one of the three
			// groups deliberately kept bare, and Envs holds the variables this
			// project defines, which carry the prefix and are read through
			// internal/config (INV-017, G14).
			ID: "AUT-005", Question: Authorize, Kind: Rule, Class: ClassP, Disposition: Ruled,
			Resource: "whether a destructive action asks for confirmation",
			Key:      KeyProcess, StdioKey: KeyProcess,
			Source: Configurable, Flags: []string{"--yolo-mode"}, Envs: []string{"GITLAB_MCP_YOLO_MODE"},
			Malformed: AcceptsAny,
			Sites:     []Site{enforce(pkgToolutil, "IsYOLOMode")},
		},
		{
			ID: "AUT-006", Question: Authorize, Kind: Rule, Class: ClassP, Disposition: Ruled,
			Resource: "the local directories a stdio tool may read from or write to",
			Key:      KeyProcess, StdioKey: KeyProcess,
			// Only stdio reads the three lists: each is consulted once a
			// caller-supplied local path is admitted, and a server reached
			// over HTTP refuses every such path first (RQB-008), so they have
			// no flag and INV-017's, which it asks of a setting in HTTP mode,
			// would configure nothing (issue 957).
			Source: StdioEnvOnly,
			Envs: []string{
				"GITLAB_MCP_ALLOWED_UPLOAD_DIRS", "GITLAB_MCP_ALLOWED_DOWNLOAD_DIRS", "GITLAB_MCP_ALLOWED_IMPORT_DIRS",
			},
			// A directory that does not resolve is skipped with a warning and
			// the rest of the list is kept, rather than refusing startup
			// (issue 957): each entry widens what a tool may touch, so one
			// that names nothing widens nothing, and the list is read when a
			// tool resolves a path, after the server has started.
			Malformed: SkipEntry, MalformedBy: "issue 957",
			Decided: []string{"issue 957"},
			Refusals: []Refusal{
				{
					Methods: []string{"tools/call"}, Channel: ToolError, Answer: AskOperator,
					At: refuse(pkgToolutil, "outsideAllowedDirsError"),
				},
			},
			Sites: []Site{
				enforce(pkgToolutil, "allowedLocalDirs"),
				enforce(pkgToolutil, "UploadDirAllowlistEnv"),
				enforce(pkgToolutil, "DownloadDirAllowlistEnv"),
				enforce(pkgToolutil, "ImportArchiveAllowlistEnv"),
				refuse(pkgToolutil, "outsideAllowedDirsError"),
			},
		},
		{
			// Phase A of issue 952: the actions no fine-grained token can reach
			// at the GitLab version the table was recorded from, because the
			// GraphQL types or mutations they read declare no fine-grained
			// permission there, are withheld from a fine-grained session with
			// the reason, the version and the way out, never answered as
			// unknown. The authority is computed per pool entry (per process on
			// stdio) and carried by the entry's client, which the pool already
			// bounds and evicts, so the row has no capacity of its own and
			// keys nothing on the credential: the shape, catalog and manifest
			// keys stay what they were (INV-010), the listing varies with the
			// authorization on the request alone (INV-009), and a withheld call
			// charges no failure budget (INV-007) while it spends its token of
			// the credential's rate bucket like every other refused call. An
			// action the table has no row for is unknown authority and served
			// (INV-008). The refusal the call middleware makes of a registered
			// tool's call is a tool result built before the SDK's dispatcher,
			// and go-sdk (since v1.9.0) gives it the resultType its revision
			// requires as it does every result, the rate limiter's included,
			// so the row carries no F-20; the one dynamic execute makes in its
			// handler is labeled by the dispatcher like any served call.
			ID: "AUT-007", Question: Authorize, Kind: Rule, Class: ClassC, Disposition: Ruled,
			Resource: "the actions no fine-grained token can reach at the GitLab release the table was recorded from",
			Key:      KeyEntry, StdioKey: KeyProcess,
			Decided: []string{"ADR-0024", "issue 952"},
			Refusals: []Refusal{
				{
					Methods: []string{"tools/call"}, Channel: Withheld, Answer: WidenScope,
					Prefix: "exists but is not available to a fine-grained personal access token",
					At:     refuse(pkgFinegrained, "Authority.WithheldText"),
				},
				{
					Methods: []string{"tools/list"}, Channel: Absent, Answer: WidenScope,
					At: refuse(pkgVisibility, "ToolActions.Filter"),
				},
			},
			Sites: []Site{
				enforce(pkgFinegrained, "Authority.Decide"),
				enforce(pkgFinegrained, "Authority.Lists"),
				enforce(pkgActiongrants, "Build"),
				enforce(pkgVisibility, "CallMiddleware"),
				enforce(pkgToolutil, "FineGrainedRefusal"),
				enforce(pkgVisibility, "ListingMiddleware"),
				refuse(pkgFinegrained, "Authority.WithheldText"),
				refuse(pkgVisibility, "ToolActions.Filter"),
			},
		},
		{
			// Phase B of issue 952: a fine-grained token whose grant the server
			// can read (the token holds Personal Access Token: Read) is served
			// only the actions that grant reaches at the instance's GitLab
			// version, and a call to any other is withheld naming the
			// permissions GitLab declares for it. What one scope covers before
			// the call's target is known is CoverableAt, the rule this row
			// promotes; Evaluate applies it to every scope of the grant once
			// per entry build or revalidation, and the authority it returns is
			// carried by the entry's client like AUT-007's, so the row has no
			// capacity of its own and keys nothing on the grant: the grant is a
			// value its caller mints, and it never reaches a shape, catalog or
			// manifest key (INV-010), nor does the version an instance reports,
			// which a caller names under --allow-any-gitlab-url. The listing
			// varies with the authorization on the request alone (INV-009), so
			// a re-read that did not answer keeps the authority in place
			// rather than falling back. An HTTP entry is re-read on each
			// accepted revalidation, at ADM-009's interval and off with it, and
			// the stdio process on a timer at the same setting's interval and
			// off with it too, which ADM-009 declares on stdio: stdio used to
			// re-read at the default whatever the setting said, and issue 1171
			// gave it the setting. What the timer costs is the version read and
			// one grant read, once per interval, of the one token the process
			// serves; the grant read is the route the start read it from, the
			// self route on an instance whose self answer carries it (issue
			// 1400) and the read by id otherwise. A token whose kind
			// nothing has told yet (the self endpoint did not answer, or the
			// OAuth verifier's scopes are its assumption) is asked its kind on
			// those same rounds instead, and on stdio once a degraded start
			// recovers, and is given its authority the round GitLab answers; it
			// is served as a classic token until then. A withheld call
			// charges no failure budget (INV-007) and spends its token of the
			// credential's rate bucket like every other refused call. A call
			// GitLab would serve on a public project or group, permission by
			// permission, is passed to GitLab even when the listing leaves the
			// action out. The bounds on the read itself are a request bound,
			// RQB-011, and the build's reads take POL-006's probe slots,
			// which that row declares: the self answer the token is described
			// with, and so the grant it carries from GitLab 19.5, under the
			// slot the credential probe took, given back before the tier
			// (issue 1863), and after the tier, under a slot of their own, the
			// version, and the grant by id when the self answer did not carry
			// it. The call middleware's refusal carries the resultType its
			// revision requires, which go-sdk adds, as AUT-007 says, so the
			// row carries no F-20.
			ID: "AUT-008", Question: Authorize, Kind: Rule, Class: ClassC, Disposition: Ruled,
			Resource: "the actions a fine-grained token's grant cannot reach",
			Key:      KeyEntry, StdioKey: KeyProcess,
			Decided:   []string{"ADR-0024", "issue 952"},
			Functions: []string{"CoverableAt"},
			Refusals: []Refusal{
				{
					Methods: []string{"tools/call"}, Channel: Withheld, Answer: WidenScope,
					Prefix: "exists but this fine-grained personal access token was not granted",
					At:     refuse(pkgFinegrained, "Authority.notGrantedText"),
				},
				{
					Methods: []string{"tools/list"}, Channel: Absent, Answer: WidenScope,
					At: refuse(pkgVisibility, "ToolActions.Filter"),
				},
			},
			Sites: []Site{
				enforce(pkgFinegrained, "Evaluate"),
				enforce(pkgFinegrained, "Judge"),
				enforce(pkgFinegrained, "Rejudge"),
				enforce(pkgFinegrained, "Authority.Decide"),
				enforce(pkgFinegrained, "Authority.Lists"),
				enforce(pkgActiongrants, "Build"),
				enforce(pkgGitLab, "Client.RefreshAuthority"),
				enforce(pkgPool, "ServerPool.fineGrainedAuthority"),
				enforce(pkgPool, "ServerPool.refreshAuthority"),
				enforce(pkgPool, "ServerPool.redetectKind"),
				enforce(pkgServer, "stdioAuthority"),
				enforce(pkgServer, "refreshStdioAuthority"),
				enforce(pkgServer, "redetectStdioToken"),
				enforce(pkgVisibility, "CallMiddleware"),
				enforce(pkgToolutil, "FineGrainedRefusal"),
				enforce(pkgVisibility, "ListingMiddleware"),
				refuse(pkgFinegrained, "Authority.notGrantedText"),
				refuse(pkgVisibility, "ToolActions.Filter"),
			},
		},
		{
			// Issue 1238: GitLab refuses an OAuth access token, whatever
			// scopes it carries, on the routes that act on the calling token
			// itself, on the model registry's package files and on the
			// package registry routes that read a personal access token only
			// where a package manager sends one (issues 1615 and 1616), which
			// the generated table marks from the generator's declarations. A
			// session the OAuth verifier knows to be authenticated by one is
			// not served an action every way of which sends such a route,
			// and a call for one is answered with the credential's kind and
			// the way out, a personal access token, which is the caller's to
			// use. The kind is one bit of the entry's configuration and so of
			// the shape and catalog keys, as AUT-001's read_api narrowing is:
			// at most two catalogs per narrowing, and only in OAuth mode. A
			// kind nothing described is served everything (INV-008), and the
			// personal token read keeps its no-id way and GitLab's 400 with
			// it. stdio sends PRIVATE-TOKEN, which GitLab reads as a personal
			// access token only, so the decision does not exist there.
			//
			// The kind is the cause whatever scope the credential lacks
			// besides, filed before the read_api narrowing and from the
			// admin_mode one, since reauthorizing an OAuth token yields
			// another, and the answer names those scopes as what the
			// personal access token must carry. Where ADM-004's pin is set
			// the door refuses every personal access token, so no credential
			// the deployment admits runs the action and the answer is Ask
			// the operator; the pin is the deployment's, one bit of the shape
			// key that splits no deployment.
			ID: "AUT-009", Question: Authorize, Kind: Rule, Class: ClassC, Disposition: Ruled,
			Resource: "the actions GitLab refuses to an OAuth access token on every way: the calling token's own revocation and rotations, the model registry's package file download, and the package registry routes that read a personal access token only through HTTP Basic or PRIVATE-TOKEN (the Conan, Debian, Helm, NuGet, RPM, RubyGems and Terraform module downloads, and the Debian distributions)",
			Key:      KeyEntry, StdioKey: KeyNone,
			Decided:  []string{"issue 1238"},
			Refusals: append(narrowed(Reauthorize), Refusal{Methods: []string{"tools/call"}, Channel: Withheld, Answer: AskOperator, At: withheld}),
			Sites: []Site{
				enforce(pkgOAuth, "admitToken"),
				enforce(pkgServer, "verifiedFacts"),
				enforce(pkgConfig, "Config.ServerConfig"),
				enforce(pkgPool, "ServerPool.entryConfig"),
				enforce(pkgTools, "narrowForCredentialKind"),
				enforce(pkgActionCatalog, "Action.OAuthRefused"),
				enforce(pkgFinegrained, "Table.OAuthRefusal"),
				metaWithheld,
				withheld,
			},
		},
		{
			// Issue 1782: a tier one step of the probe could not read is
			// provisional (AUT-003), the highest tier any step answered, which
			// a later probe may raise and a transient failure must not keep
			// (INV-008). A pool entry built on one is asked again by a sweep of
			// its own, after TierProvisionalRetry and then twice as long each
			// time up to TierProvisionalRetryMax, each ask on the sweep's tick
			// nearest the end of its wait, so neither a request, the
			// revalidation sweep nor an open subscription decides when: an
			// entry serving nothing but a subscriptions/listen made no request
			// through the pool, and --revalidate-interval 0 switched the
			// revalidation off, which were the two ways a wrong tier used to
			// be kept for the entry's life. The asks take a credential probe
			// slot without waiting (POL-006) and wait for the next tick when
			// none is free. The same tier answered whole clears the mark; a
			// higher tier, or another one answered whole, replaces the entry on
			// the shape of that tier, with its client, identity and credential
			// age, under an owner of its own, so its listens are told
			// credential_reset and its stateful sessions get ADM-007's 404; a
			// provisional answer no higher than the entry's keeps it, so an
			// entry changes at most twice. An instance that keeps failing the
			// probe costs GitLab at most one probe per provisional entry per
			// wait, and the pool bounds the entries. Stdio asks its own
			// provisional tier again on the same schedule (issue 1822): the
			// process serves one credential, so the key on stdio is the process,
			// and [refreshStdioTier] moves the catalog in place when a probe
			// resolves another tier, re-registering the tier-dependent surface
			// ([serverShell.reregister]) and telling the client through the
			// list-changed notifications the server already declares, rather than
			// replacing an entry no stdio session has. The same rule holds: a
			// provisional answer no higher is kept and asked again, a tier
			// answered whole is kept and not asked again, and under
			// GITLAB_MCP_TIER nothing is asked.
			ID: "AUT-010", Question: Authorize, Kind: Lifetime, Class: ClassE, Disposition: Valued,
			Resource: "how long a provisional tier is served before it is asked again",
			Key:      KeyEntry, StdioKey: KeyProcess,
			Values: []string{"TierProvisionalRetry", "TierProvisionalRetryMax"},
			Source: OptionOnly, Zero: ZeroSelectsDefault,
			Fixed: "the operator's lever is the tier itself, --tier or GITLAB_MCP_TIER, and these bound what an " +
				"instance that keeps failing the probe costs it rather than what a caller is served; only the tests " +
				"set the pool's option or the stdio var, and no operator reaches either",
			// A zero reaches the value only as an option a test passes, which
			// selects the default rather than asking on every tick: off would
			// leave a provisional tier served for the entry's life, which is
			// what the row exists to end.
			ZeroBy:  "issue 1782",
			Decided: []string{"issue 1782", "issue 1822"},
			Refusals: []Refusal{
				listenEnd("credential_reset", StartOver, refuse(pkgServer, "endOfCredentialReset")),
			},
			Sites: []Site{
				alias(pkgPool, "tierProvisionalRetry", "TierProvisionalRetry"),
				alias(pkgPool, "tierProvisionalRetryMax", "TierProvisionalRetryMax"),
				enforce(pkgPool, "WithTierRetry"),
				enforce(pkgPool, "tierRedetectDelay"),
				enforce(pkgPool, "ServerPool.StartTierRedetection"),
				enforce(pkgPool, "ServerPool.redetectDueTiers"),
				enforce(pkgPool, "ServerPool.settleTier"),
				enforce(pkgPool, "ServerPool.replaceTier"),
				enforce(pkgServer, "watchEndForCause"),
				alias(pkgServer, "stdioTierRetry", "TierProvisionalRetry"),
				enforce(pkgServer, "stdioTierRedetectDelay"),
				enforce(pkgServer, "refreshStdioTier"),
				enforce(pkgServer, "settleStdioTier"),
				enforce(pkgServer, "moveStdioTier"),
				enforce(pkgServer, "serverShell.reregister"),
			},
		},
		{
			ID: "POL-007", Question: Authorize, Kind: Rule, Class: ClassC, Disposition: Ruled,
			// The scope half is class C, the tier half class E (spec:
			// Alignment classes); the row carries the stricter of the two.
			Resource: "tier and scopes, detected per entry with its own credential; a provisional tier is asked again (AUT-010)",
			Key:      KeyEntry, StdioKey: KeyProcess,
			// Issue 1782: an entry whose provisional tier resolves to another
			// is replaced on the shape of that tier rather than kept, which is
			// the only way an entry's tier changes after its build, at most
			// twice (AUT-010).
			Decided: []string{"issue 1782"},
			Sites:   []Site{enforce(pkgPool, "ServerPool.entryConfig"), enforce(pkgPool, "ServerPool.replaceTier")},
		},
		{
			ID: "DST-003", Question: Authorize, Kind: Rule, Class: ClassC, Disposition: Ruled,
			Resource: "the destinations a client may dial",
			Key:      KeyEntry, StdioKey: KeyProcess,
			Source: Configurable, Flags: []string{"--allow-private-instances"},
			Envs: []string{"GITLAB_MCP_ALLOW_PRIVATE_INSTANCES"},
			// A value the variable does not parse as a boolean reads as off,
			// which leaves tier B on, rather than refusing startup (issue
			// 957): the variable turns a guard off, and a typo that did so
			// would be the one failure nobody notices (DST-003 stays
			// fail-safe). The flag writes the variable before anything reads
			// it (cmd/server:applyEnvBackedFlags), so a flag value that does
			// not parse reads as off too.
			Malformed: ReadsAsOff, MalformedBy: "issue 957",
			Decided: []string{"ADR-0022", "issue 957"},
			Refusals: []Refusal{
				{
					Methods: []string{"tools/call"}, Channel: ToolError,
					Prefix: "this server refused to connect to that address", Answer: AskOperator,
					At: refuse(pkgToolutil, "DestinationRefusedMessage"),
				},
			},
			Sites: []Site{
				enforce(pkgGitLab, "destinationPolicy.coversInstance"),
				refuse(pkgToolutil, "DestinationRefusedMessage"),
			},
		},
		{
			ID: "IDN-012", Question: Authorize, Kind: Rule, Class: ClassC, Disposition: Ruled,
			Resource: "the cache scope and lifetime of a result",
			Key:      KeyCredential, StdioKey: KeyProcess,
			// The three lifetimes are declared for existence and not moved:
			// they say how long a client may keep a surface narrowed or widened
			// for an authorization that has since changed.
			Sites: []Site{
				enforce(pkgCacheHints, "applyHints"),
				enforce(pkgCacheHints, "Middleware"),
				enforce(pkgCacheHints, "staticListTTLMs"),
				enforce(pkgCacheHints, "detectedListTTLMs"),
				enforce(pkgCacheHints, "staticReadTTLMs"),
			},
		},
		{
			ID: "IDN-013", Question: Authorize, Kind: Rule, Class: ClassQ, Disposition: Ruled,
			Resource: "the response profile chosen from a session's self-reported clientInfo, or a request's User-Agent where it has none",
			Key:      KeySession, StdioKey: KeyProcess,
			Source: Configurable, Flags: []string{"--client-compat"}, Envs: []string{"GITLAB_MCP_CLIENT_COMPAT"},
			Malformed: AcceptsAny,
			// Choosing a response from the self-reported clientInfo goes
			// against MCP 2026-07-28, which says implementations SHOULD NOT
			// use it "to change the behavior of the client or server" (F-33).
			// Issue 959 keeps it as a deliberate deviation: it changes only
			// how a priority is written, never who a caller is or what it may
			// do (INV-001), GITLAB_MCP_CLIENT_COMPAT=off removes it, and it
			// retires with the Codex defect it works around
			// (https://github.com/openai/codex/issues/38979). The match is Codex's own two
			// spellings, a codex-mcp-client name prefix or a title of exactly
			// Codex, so an openai-mcp client, which needs no profile, is not
			// caught by a label that carries the word.
			//
			// Keyed on the session, it reads the clientInfo whenever the
			// session has one. A request at 2025-11-25 or earlier over
			// stateless HTTP belongs to a session that never saw initialize
			// and so has none; issue 1043 decided that such a request falls
			// back to a codex-mcp-client/ prefix of its User-Agent. That is a
			// second self-reported label, read for the same one number and
			// only where the clientInfo is absent, so the deviation widens to
			// the request header without reaching identity or authority; the
			// session there is the POST, so the key is unchanged. It retires
			// with the profile.
			Decided: []string{"issue 959", "issue 1043"},
			Sites: []Site{
				enforce(pkgClientCompat, "profileFromClientInfo"),
				enforce(pkgClientCompat, "profileFromUserAgent"),
				enforce(pkgClientCompat, "profileForRequest"),
				enforce(pkgClientCompat, "Middleware"),
				enforce(pkgClientCompat, "Enabled"),
			},
		},
		{
			ID: "HLD-005", Question: Authorize, Kind: Rule, Class: ClassQ, Disposition: Ruled,
			Resource: "the resource kinds that may be subscribed",
			Key:      KeyRequest, StdioKey: KeyRequest,
			Refusals: []Refusal{
				{
					Methods: subscribeMethods(), Channel: RPC, Code: codeInvalidParams,
					Prefix: "subscriptions: resource is not subscribable", Answer: FixRequest,
					At: notSubscribable, Via: wire,
				},
			},
			Sites: []Site{enforce(pkgSubscriptions, "Classify"), notSubscribable, wire},
		},
		{
			ID: "HLD-006", Question: Authorize, Kind: Rule, Class: ClassC, Disposition: Ruled,
			Resource: "the first read of a watch, made with the subscriber's own client",
			Key:      KeyEntry, StdioKey: KeyProcess,
			Refusals: []Refusal{
				{
					Methods: subscribeMethods(), Channel: RPC, Code: codeInvalidParams,
					Prefix: "subscriptions: resource inaccessible", Answer: FixRequest,
					At: inaccessible, Via: wire,
				},
			},
			Sites: []Site{enforce(pkgSubscriptions, "Manager.Subscribe"), inaccessible, wire},
		},
		{
			ID: "HLD-008", Question: Authorize, Kind: Rule, Class: ClassQ, Disposition: Ruled,
			Resource: "a session-era subscribe on the stateless transport",
			Key:      KeyRequest, StdioKey: KeyNone,
			Refusals: []Refusal{
				{
					Methods: []string{"resources/subscribe"}, Era: EraLegacy, Channel: RPC, Code: codeInvalidRequest,
					Prefix: "resources/subscribe cannot be honored in stateless HTTP mode", Answer: FixRequest,
					At: refuse(pkgServer, "errStatelessSubscribe"),
				},
			},
			Sites: []Site{
				enforce(pkgServer, "sessionBridge.subscribeUnlessStateless"),
				refuse(pkgServer, "errStatelessSubscribe"),
			},
		},
		{
			ID: "HLD-009", Question: Authorize, Kind: Rule, Class: ClassP, Disposition: Ruled,
			Resource: "whether subscriptions are offered at all",
			Key:      KeyDeployment, StdioKey: KeyDeployment,
			Source: Configurable, Flags: []string{"--capability-surface"},
			Envs: []string{"GITLAB_MCP_CAPABILITY_SURFACE"}, Config: []string{"CapabilitySurface"},
			Malformed: RefuseStartup,
			Sites:     []Site{enforce(pkgServer, "newSubscriptionShape")},
		},
	}
}
