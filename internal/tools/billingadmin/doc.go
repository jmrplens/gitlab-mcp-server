// Copyright (c) 2026 José M. Requena Plens
// SPDX-License-Identifier: MIT

// Package billingadmin implements the admin actions of the namespace billing
// routes GitLab's subscription portal drives (ee/lib/api/gitlab_subscriptions/,
// ee/lib/api/ci/minutes.rb, ee/lib/ee/api/namespaces.rb) and the credit card
// validation of a user (lib/api/users.rb): a namespace's subscription, its
// plan settings, its purchased compute minutes, its add-on purchases, its
// storage limit exclusion, and the record of a user's validated card.
//
// Every route but the card validation is mounted only by GitLab's Enterprise
// Edition codebase and answers administrators only, and the storage limit
// exclusions only on GitLab.com. client-go models none of them, so every
// request is built here through NewRequest. A card's holder data is sent to
// GitLab and never published: GitLab answers only the user and the moment
// the card was validated.
package billingadmin
