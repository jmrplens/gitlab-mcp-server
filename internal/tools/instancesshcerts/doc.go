// Copyright (c) 2026 José M. Requena Plens
// SPDX-License-Identifier: MIT

// Package instancesshcerts implements the admin actions of the instance SSH
// certificate API (lib/api/admin/ssh_certificates.rb): the certificate
// authorities whose signed user certificates GitLab accepts over SSH for the
// whole instance, listed, added and deleted by an administrator. GitLab
// serves the API on self-managed instances while the beta feature flag
// instance_ssh_certificates is on, and answers 404 otherwise.
//
// client-go models only the group certificates, so every request is built
// here through NewRequest.
package instancesshcerts
