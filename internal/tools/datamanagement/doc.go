// Copyright (c) 2026 José M. Requena Plens
// SPDX-License-Identifier: MIT

// Package datamanagement implements the admin actions of GitLab's data
// management API (ee/lib/api/admin/data_management.rb), the experiment
// GitLab Premium serves to administrators: the records of a data model Geo
// replicates and verifies, read by page or one at a time, and the
// recalculation of their checksums on a Geo primary site.
//
// client-go models none of these routes, so every request is built here
// through NewRequest.
package datamanagement
