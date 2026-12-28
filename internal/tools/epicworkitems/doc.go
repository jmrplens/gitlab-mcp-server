// Copyright (c) 2026 José M. Requena Plens
// SPDX-License-Identifier: MIT

// Package epicworkitems is the home for the shared GraphQL helpers used by
// the epic-family sub-packages (epics, epicnotes, epicdiscussions,
// epicissues). The exported functions in work_items.go (ResolveEpicGID,
// ResolveWorkItemGID) translate a (group_path, iid) pair into the work item's
// global ID for use in subsequent GraphQL mutations, and CheckNoteOnEpic
// holds a note write to a note of the epic the caller named, since GitLab
// addresses a note by its global ID alone. RequireEpic, ResolveEpicForNote,
// RequireNoteOnEpic and EpicNotAnswered are the checks and the refusals the
// epicnotes and epicdiscussions handlers share, so each is written once.
// Widgets reads the one connection a document asks of a work item's widgets,
// and tells one GitLab answered null from a widget the work item lacks.
//
// See ADR-0004 (catalog-first registration) for the broader context.
package epicworkitems
