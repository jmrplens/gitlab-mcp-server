// Copyright (c) 2026 José M. Requena Plens
// SPDX-License-Identifier: MIT

// Package dotenv reads the .env file at the repository root for the commands
// that take a credential or a setting from it, so a make target can run them
// as one command line instead of sourcing the file in a shell first.
//
// A target that sourced .env in a brace group needed a POSIX shell, which
// cmd.exe and PowerShell are not (issue 2040). A command that reads the file
// itself runs the same from any shell: [Read] returns what the file sets, in
// the form [os.Environ] uses, and [Layer] puts it behind the process
// environment, so a value the make command line or the environment gives
// still wins over the file, as it did when the recipe sourced it.
//
// The parser's own error is never shown, because it quotes the file from where
// it stopped and the file holds tokens. Only an error of the file itself, which
// names no more than the file, is.
package dotenv
