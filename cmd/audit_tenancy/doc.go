// Copyright (c) 2026 José M. Requena Plens
// SPDX-License-Identifier: MIT

// Command audit_tenancy holds the tenant policy register, internal/tenancy,
// to the code that enforces it.
//
// # Why this needs a gate of its own
//
// The register declares every decision this server makes about who a caller
// is and what it may hold, spend or be told (issue 565, ADR-0023): one row per
// requirement of docs/development/tenant-policy-spec.md, with the symbols
// that decide, enforce, refuse and state it. A declaration nothing checks
// drifts from the code the day the code moves, and the register's own
// validator cannot see the code at all, since the register imports nothing.
// This command is what binds the two: each row's sites still exist and do
// what the row says, and nothing shaped like a limit, in a shape the tripwire
// reads, exists outside a row or a reasoned exemption (What it cannot see,
// below, lists the shapes it does not read).
//
// # The rules
//
// Each rule answers one way the register and the code can disagree.
//
//   - G1 resolve. Every site of every row, key derivation and failure, and
//     every exemption, names exactly one declaration, and no exemption is also
//     a site.
//   - G2 alias. An Alias site's initializer is a reference to the register
//     constant it names, or to another declared alias of it, and a const
//     keeps the constant's typedness; for a composite literal every element
//     is declared and is one.
//   - G3 arg. Inside an Arg site's function, the calls to the callee it names
//     pass the register constant at its index, exactly as many times as it
//     says.
//   - G4 pin. A Pin site keeps its own literal, and that literal folds to the
//     register constant's value and type. No row declares one since issue 958
//     made the pool's second statements of three defaults aliases.
//   - G5 references. An Enforce site that names what it reads refers to it,
//     and every register function a row names is called from one of its
//     Enforce sites.
//   - G6 orphans. Every exported constant of the register's value and code
//     files is read by a declared Alias or Arg site and by something outside
//     the register; every declared Alias is read by code other than an alias
//     initializer, directly or through a chain of aliases, so an alias whose
//     every reader has gone back to a literal fails; every exported function
//     of its rule files is named by a row. A reader that goes back to a
//     literal while another still reads the alias passes G6. Another rule
//     fails it only where it writes the literal straight into a listed limit
//     constructor's arguments or a listed options literal (G10, declared site
//     or not), is itself a declared Alias (G2), changed a call a declared Arg
//     names at the index it names (G3), or is an Enforce site declared to read
//     that constant (G5, which none is today). Anywhere else it passes, as
//     config.Load going back to a literal burst does, although Load is a
//     declared Arg for the rate.
//   - G7 charges. Every refusal the authentication failure table's functions
//     return is matched to one row by its status, its text and whether it
//     carries a challenge, read from its headers, which it reports when it
//     cannot read them; it is charged exactly when a call of the charge helper
//     precedes it in its own block or in a block enclosing it; the calls that
//     spend a budget are made only from the charge helpers; and each failure
//     agrees with its row's gate refusal of the same status, prefix and
//     challenge, which names a budget exactly when the failure is charged.
//   - G8 refusal. Every refusal's stable text begins a string its code folds
//     (a format read up to its first verb), and the literal that carries it
//     has the row's status, code, Retry-After source and challenge; a JSON-RPC
//     refusal whose code is a local variable has the row's code among the
//     constants assigned to it, which, where its holder switches on its
//     sentinel, are those assigned in one case body: the first case naming
//     the sentinel, in the last switch whose such case assigns the code. A
//     tool-error refusal's result is flagged as an error. Every gate literal
//     of a function that holds a declared gate refusal is carried exactly by
//     one of them, so a sibling of the same status cannot stand in for a
//     literal that drifted.
//   - G9 reason. Every quoted reason still appears in the doc comment of the
//     declaration it names, or of the block around it.
//   - G10 tripwire. A limit constructor or a literal of a limit's options
//     type sits in a declared Enforce site, with no literal or undeclared
//     package value among its inputs; a refusal literal that reads as a
//     limit's, and a 429 or 503 written with http.Error or WriteHeader, is
//     the refusal a row declares in its function, by code or by status; and a
//     package-level name that reads as a limit, in a package that holds an
//     Alias, Arg, Pin or Enforce site of a row that is not a request bound,
//     is a declared site. Each is otherwise answered by the exemption table.
//   - G11 validate. The register's own validators accept it.
//   - G12 leaf. The register imports only the packages the server already
//     imports and declares no package-level variable and no init function,
//     the conditions the code-identity proof rests on.
//   - G13 share words. A number on a key a caller can mint is not described
//     as fair, a quota or an entitlement, unless its row carries the finding
//     that records it.
//   - G14 config. Every variable a row names is on the configuration
//     package's list of prefixed names and read by nothing else, unless its
//     row carries the finding that records it; every variable carrying the
//     prefix that the program reads directly is answered, by the row that
//     names it or by a declaration (issue 957); and every name without the
//     prefix that config.Getenv reads bare, because the list does not hold
//     it, is declared as somebody else's. A variable is read directly by
//     os.Getenv, os.LookupEnv, their syscall twins and a template
//     os.ExpandEnv expands, and by any function that hands one of its own
//     parameters on to one of those as the name, config.Getenv among them
//     for a name outside its list, which it reads verbatim. Each parameter
//     is followed on its own, so a function that hands two of its parameters
//     to readers reads through both.
//
// Where a finding excuses a rule (G13, G14), a row carrying that finding
// while the rule would pass has a finding that no longer describes the tree,
// and that is reported too.
//
// # Declarations
//
// declarations.go holds what the rules match the code against and the tables
// a reviewer judges. notADecision is the exemption table: each entry names a
// declaration shaped like a limit that decides nothing about a caller, keyed
// `package:Name` the way the register names a site, with a category and a
// reason. readAroundConfig and readBare are G14's: an entry of the first
// names a variable carrying the prefix that the server reads directly and no
// row names, and one of the second a name without the prefix that the server
// reads bare through config.Getenv, each with why. A declaration that answers
// nothing is a finding on the terms every declaration table here is held to:
// an exemption nothing needed, one naming a category nobody defined, a
// variable nothing reads directly any more, one a row names, which is its
// row's to answer, and a name nothing reads bare any more. Every rule applies
// to every row; the deferral of G2, G3 and G6 that the migration of issue 565
// needed while the values moved into the register is gone, so from the day a
// row is written an alias that is not a reference to its constant, an Arg
// call that does not pass it and an alias nothing but alias initializers
// read are findings. A layer that reads the row's value as a literal
// somewhere else, while its alias is still read, is a finding only where a
// rule reads that place: a literal written straight into a listed limit
// constructor or options literal (G10), a declared Alias (G2), the call a
// declared Arg names for that constant (G3), or an Enforce site declared to
// read it (G5).
//
// # What it reads, and what it cannot see
//
// ./cmd/server and ./internal/..., loaded through cmd/internal/goprogram
// without test files, with the test-support packages the server never links
// left out. A refusal-shaped literal in those answers no caller of the
// server. The load names linux/amd64 whatever the host is, so the verdict is
// the same on every machine that runs it; a file constrained to another
// platform is not read.
//
// It is a gate, not a proof. A new limit escapes G10, and only review sees it,
// when it uses none of the listed constructors or options types; makes no
// refusal part (b) holds to a row, because it refuses not at all, or through
// none of the three literal types and no 429 or 503 status write, or through
// such a literal or write in a function that already holds a declared refusal
// of its code or status, or by calling a function whose refusal a row already
// declares, from anywhere (a new counter inside the rate-limit middleware that
// returns the -42900 the declared rateLimitedError builds is one: part (b)
// reads the literals a function writes, never the refusals it obtains from a
// call); and is named in a way part (c) does not read: with no lexicon word,
// in a package that holds no value or enforcing site of a row that is not a
// request bound (a package named only by a row's Refuse, Reason, Charge or
// Derive sites, or only by request bounds, is not read: internal/completions
// and internal/tools/dynamic are two), or as a value local to a function,
// which part (c) never reads (revalidateAll's ten seconds a probe is one,
// stated in ADM-009 and bound by no row value).
//
// A layer that stops reading a register value in one place while another
// place still reads its alias passes G6, and fails only where G10, G2, G3 or
// G5 reads that place, as the G6 rule above lists; config.Load going back to
// a literal burst while the --rate-limit-burst default and the HTTP overlay
// still read config.DefaultRateLimitBurst passes, although Load is a declared
// Arg for the rate. Of those four, G2 judges every declared Alias and G3
// every call a declared Arg names, so each holds every place it names; G5
// fails an Enforce site declared to read the constant only once nothing in
// its body refers to the constant or a declared alias of it, so it holds the
// last such reference and not each one.
//
// G8 reads a code held in a local variable as a set of constants, with no
// control flow. Where no switch of the holder names the refusal's sentinel,
// the set is every constant the holder assigns the variable. Where one does,
// the set is every constant assigned in one case body, the first case naming
// the sentinel in the last switch whose such case assigns the code, and
// nothing assigned outside that case is read: a second assignment in the
// case joins the set rather than replacing the first, and an assignment
// after the switch, plain or under an if naming the sentinel, is not read at
// all, so a code changed in any of those three ways passes. A case whose
// condition adds more than the sentinel is still taken as the one that
// matches it, an earlier case that matches the sentinel's error without
// naming it (by its text or its type) is not seen, and neither is a return,
// a branch or a loop that keeps a later switch from running for the
// sentinel.
//
// G14 cannot trace a variable read through a name that does not fold: one
// built at run time or taken from a loop over a list. Nor does it follow a
// read made through a function value, or a name handed to a reader by a
// function literal's own parameter rather than by a declared function's.
// Whether a name read bare is somebody else's, rather than a setting the
// list left out, is the declaration's to say: G14 holds only that one says
// it, and a name read bare with no reader of the configuration package in
// between carries no prefix to attribute it by.
//
// G7 binds a charge to a return by position, so a charge moved into a helper
// the table does not name fails rather than passing, and the finding names
// the position rather than the policy. A rule row's logic is declared by
// symbol, so G1 fails when the symbol disappears and nothing fails when its
// logic changes; that is what promoting a rule into the register exists for.
//
// # Code identity
//
// -compare-binaries A B is the other half of a change that moves a value into
// the register: it reads two ELF binaries and exits non-zero unless every
// allocated section but the line table, .gopclntab, is byte-identical.
// -compare-base <ref> does the whole of it: it exports the ref with git
// archive into a temporary directory, builds ./cmd/server there and in the
// working tree for linux/amd64 without cgo, with -trimpath, no VCS stamp and
// no build ID, whatever the host, and compares the two binaries.
// -compare-base-tree <dir> builds an exported tree instead of a ref.
// `make tenancy-code-identity BASE=<ref>` runs the first and BASE_TREE=<dir>
// the second, so the target needs no shell.
//
// Which base the change is compared against is the whole of the proof. A
// change that inserts no line into the server's source and gives the register
// no new importer is compared against its parent as it is. A change that
// imports the register into a file is not, because the import alone moves
// sections: the inserted lines resize the line table, which can move what the
// linker lays out after it, and a new importer changes where the linker
// places content-addressed data. Such a change is compared against its parent
// with the same import lines added as blank imports at the same positions,
// passed as BASE_TREE; each value layer of issue 565 was byte-identical to
// that base as a whole file, while every one of them failed against its
// parent. A change to the register itself is the third case: rows, text and
// code the server never reaches still change the package's object, and the
// linker lays out content-addressed data and duplicated closures differently,
// so the comparison against the parent fails with every symbol the same size.
// Such a change is compared against its parent with the register replaced by
// its own, which proves nothing outside the register moved; that the linked
// code of the register did not change is its oracle tests' and value pins'.
//
// A rule promoted into the register is not proved by the binary at all: a
// layer calls it, and the compiler may lay its callers out differently. Its
// proof is an oracle test and a fuzz target holding it to a verbatim copy of
// the code it replaced, with its allocations pinned.
//
// Usage:
//
//	go run ./cmd/audit_tenancy/                    # report
//	go run ./cmd/audit_tenancy/ -check             # fail on a finding (CI gate)
//	go run ./cmd/audit_tenancy/ -v                 # also list what the exemption table answered
//	go run ./cmd/audit_tenancy/ -compare-binaries A B
//	go run ./cmd/audit_tenancy/ -compare-base origin/main
//	go run ./cmd/audit_tenancy/ -compare-base-tree /tmp/base
package main
