// Copyright (c) 2026 José M. Requena Plens
// SPDX-License-Identifier: MIT

// Package packageformats implements MCP tools for the routes each package
// manager's registry serves a file from: the Maven, npm, PyPI, NuGet,
// Composer, Conan, Debian, Go, Helm, RPM, RubyGems, Cargo and Terraform
// module downloads of a project, a group or the instance, the two downloads
// of the dependency proxy for packages, the NuGet feed's service indexes and
// OData documents, and the Conan ping.
//
// Every route here is one a package manager's own client speaks, and none is
// modeled by client-go, so each request is built through NewRequest with the
// caller's context. A download returns the file's bytes base64-encoded, read
// under the shared download ceiling ([toolutil.MaxDownloadBytes]) and refused
// whole above it, the way package.file_download reads a file by its ID.
//
// The formats authenticate differently, and the action sends what each route
// reads: the client's own header where the route takes PRIVATE-TOKEN, the
// token as a Bearer where it reads only that header (Cargo, the npm
// dependency proxy), and the token as the password of HTTP Basic where it
// reads only that (Conan, Helm, RubyGems), under the token owner's username
// where GitLab holds the username to the token (Debian, NuGet, RPM,
// Terraform). An OAuth access token is no personal access token, so the
// Basic routes refuse it.
//
// # GitLab API References
//
//   - https://docs.gitlab.com/api/packages/
package packageformats
