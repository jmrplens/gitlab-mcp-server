// Copyright (c) 2026 José M. Requena Plens
// SPDX-License-Identifier: MIT

// Package envlimits unsets the OpenTelemetry limit variables that hold no
// number before the module that would print them reads them.
//
// go.opentelemetry.io/auto/sdk, which the OpenTelemetry API imports, reads
// eight limits from the environment while the process initializes its
// packages, telemetry on or off, and logs the value of each one that is not an
// integer. Whatever was pasted there is then on stderr before main runs, so
// nothing main does can take it out.
//
// This package does its work while it is initialized too, and it is first
// because of what it imports: Go initializes, of the packages whose imports
// are all initialized, the one whose path sorts first, and everything this one
// imports auto/sdk imports as well. It therefore imports the standard library
// only, and only what auto/sdk does.
package envlimits
