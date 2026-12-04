// Copyright (c) 2026 José M. Requena Plens
// SPDX-License-Identifier: MIT

// Package activecontext implements the admin actions of GitLab's ActiveContext
// API (ee/lib/api/admin/ai/active_context.rb), the index of code embeddings
// GitLab Duo's semantic code search reads: the connections to a vector store
// and which one is active, the options of a collection, the indexing state of
// a namespace, and the dead queue of items that failed to index.
//
// client-go models none of these routes, so every request is built here
// through NewRequest.
package activecontext
