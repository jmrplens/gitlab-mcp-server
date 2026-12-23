// Copyright (c) 2026 José M. Requena Plens
// SPDX-License-Identifier: MIT

// flag_parse.go reads the command line without repeating it.
//
// The flag package quotes what it refuses: the value that did not parse, and
// the argument that is no flag, which is what a token pasted with a dash in
// front of it or left on the wrong side of a space is. Its errors are plain
// text, so nothing can be taken out of one, and they go to stderr, which an
// MCP client keeps in a log file.

package main

import (
	"errors"
	"flag"
	"fmt"
	"io"
	"strings"

	"github.com/jmrplens/gitlab-mcp-server/v3/internal/config"
)

// watchedValue is a flag's value that remembers being refused one, which is
// what tells whose value the flag package's error is about.
type watchedValue struct {
	flag.Value
	name    string
	refused *refusedFlag
}

// refusedFlag is the flag whose value did not parse, and why.
type refusedFlag struct {
	name string
	err  error
}

func (v *watchedValue) Set(value string) error {
	err := v.Value.Set(value)
	if err != nil {
		*v.refused = refusedFlag{name: v.name, err: err}
	}
	return err
}

// IsBoolFlag keeps a boolean flag with no value meaning true.
func (v *watchedValue) IsBoolFlag() bool {
	boolean, ok := v.Value.(interface{ IsBoolFlag() bool })
	return ok && boolean.IsBoolFlag()
}

// parseCommandLine parses args into set and reports what is wrong with them
// by the flag's name, or by the argument's place when it names no flag. The
// set's own error handling, output and usage are out of the way while it
// parses, since each of them prints the argument.
func parseCommandLine(set *flag.FlagSet, args []string) error {
	var refused refusedFlag
	values := map[string]flag.Value{}
	set.VisitAll(func(f *flag.Flag) {
		values[f.Name] = f.Value
		f.Value = &watchedValue{Value: f.Value, name: f.Name, refused: &refused}
	})
	output, usage, handling := set.Output(), set.Usage, set.ErrorHandling()
	set.SetOutput(io.Discard)
	set.Usage = func() {
		// Prints nothing: Parse calls it for a flag it refuses, and what is
		// wrong is said below instead, without the argument.
	}
	set.Init(set.Name(), flag.ContinueOnError)

	err := set.Parse(args)

	set.Init(set.Name(), handling)
	set.Usage = usage
	set.SetOutput(output)
	set.VisitAll(func(f *flag.Flag) { f.Value = values[f.Name] })

	if err == nil {
		return nil
	}
	if refused.name != "" {
		return fmt.Errorf("invalid value for --%s %s: %w", refused.name, config.NotShown, flagCause(refused.err))
	}
	if name, found := strings.CutPrefix(err.Error(), "flag needs an argument: "); found {
		return fmt.Errorf("--%s needs a value", strings.TrimLeft(name, "-"))
	}
	place := len(args) - set.NArg()
	if strings.HasPrefix(err.Error(), "bad flag syntax: ") {
		// The one refusal made before the argument is taken off the list.
		place++
	}
	return fmt.Errorf("argument %d is not a flag this server has %s", place, config.NotShown)
}

// flagCause is [config.CauseOf] for what a flag's value answers. The flag
// package has two reasons of its own, neither of which is exported nor about
// the value.
func flagCause(err error) error {
	if text := err.Error(); text == "parse error" || text == "value out of range" {
		return errors.New(text)
	}
	return config.CauseOf(err)
}
