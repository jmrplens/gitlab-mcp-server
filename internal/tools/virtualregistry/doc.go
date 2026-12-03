// Copyright (c) 2026 José M. Requena Plens
// SPDX-License-Identifier: MIT

// Package virtualregistry implements the virtual registry actions: the
// container, Maven and npm virtual registries of a top-level group, their
// upstreams and the place each upstream holds in a registry, the caches and
// cache entries those upstreams fill, the test of an upstream's connection,
// the download of a Maven package file through a registry, and the group's
// virtual registry cleanup policy.
//
// Every route is GitLab's EE codebase's (ee/lib/api/virtual_registries) and
// client-go models none of them, so each request is built with NewRequest
// carrying the caller's context.
package virtualregistry
