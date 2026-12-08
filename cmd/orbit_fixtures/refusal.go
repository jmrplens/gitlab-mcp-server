// Copyright (c) 2026 José M. Requena Plens
// SPDX-License-Identifier: MIT

package main

import (
	"errors"
	"fmt"
	"io"
	"net/http"
	"strings"
)

// errUndone is what a run that left steps undone ends with when nothing else
// stopped it: every step GitLab refused the token for lack of permission, and
// every step that depends on one, was passed over and listed, and the process
// reports it with exit code 3, or 0 under -allow-refused.
var errUndone = errors.New("steps were left undone, listed above: GitLab refused them to this token for lack of permission, or they depend on one it refused")

// undone is one step a run did not make, as its summary lists it.
type undone struct {
	// project is the full path of the project the step is about.
	project string
	// step says what was not done, as a clause after "to".
	step string
	// reason says why: GitLab's refusal and the permission the step takes,
	// or the refused step this one depends on.
	reason string
}

// refusal is GitLab refusing the token one step of the run for lack of
// permission. A setup run as a Developer on projects somebody else created
// meets it where a step takes more (creating a project, setting its
// visibility, pushing to or merging into a protected main), and it is the one
// failure a run passes over: it records the step as undone with the
// permission it takes and goes on with what does not depend on it.
type refusal struct {
	// project is the full path of the project the step is about.
	project string
	// step says what GitLab refused, as a clause after "to".
	step string
	// needs is the permission the step takes, and what to ask for.
	needs string
	// answer is GitLab's answer: the HTTP status with its body, or git's
	// words for a push.
	answer string
}

// Error names the step, the project, GitLab's answer and the permission.
func (r *refusal) Error() string {
	return fmt.Sprintf("GitLab refused to %s in %s (%s): it takes %s", r.step, r.project, r.answer, r.needs)
}

// permissionRefused reports whether GitLab answered a request with a refusal
// of the token's permission: 403, or 401, which GitLab answers a merge the
// token may not make with. Every other failure says something else, and
// stops the run as it did before.
func permissionRefused(got answer) bool {
	return got.status == http.StatusForbidden || got.status == http.StatusUnauthorized
}

// namespaceRefused reports whether GitLab answered a project creation with the
// 400 it gives an account that may not create a project in the namespace
// named: a validation error on the namespace itself (Projects::CreateService
// adds it when the account's role is below the group's project creation
// level), which GitLab renders as {"message":{"namespace":[...]}}. Any other
// 400, a name already taken among them, is not this.
func namespaceRefused(got answer) bool {
	if got.status != http.StatusBadRequest {
		return false
	}
	var validation struct {
		Message struct {
			Namespace []string `json:"namespace"`
		} `json:"message"`
	}
	return got.decode(&validation) && len(validation.Message.Namespace) > 0
}

// refusedFor returns the refusal of step in the fixture project path when
// GitLab answered got with one ([permissionRefused]), and nil otherwise.
func (p *provisioner) refusedFor(got answer, path, step, needs string) error {
	if !permissionRefused(got) {
		return nil
	}
	return &refusal{
		project: p.namespace + "/" + path,
		step:    step,
		needs:   needs,
		answer:  fmt.Sprintf("HTTP %d: %s", got.status, strings.TrimSpace(got.String())),
	}
}

// gitPermissionRefusals are what git prints when GitLab refuses a push or a
// clone for lack of permission: GitLab's own words on a push to a branch the
// token may not push to, or to a project it may not push to at all, and the
// 403 git reports for a refused request. A token GitLab does not accept
// ("HTTP Basic: Access denied") is not among them, since that is the token
// refused rather than one of its permissions, and stops the run.
var gitPermissionRefusals = []string{"not allowed to push code", "The requested URL returned error: 403"}

// gitRefusedFor returns the refusal of step in the fixture project path when
// err is git reporting GitLab refusing it for lack of permission, and err
// itself otherwise.
func (p *provisioner) gitRefusedFor(err error, path, step, needs string) error {
	if err == nil {
		return nil
	}
	for _, words := range gitPermissionRefusals {
		if strings.Contains(err.Error(), words) {
			return &refusal{project: p.namespace + "/" + path, step: step, needs: needs, answer: "git: " + strings.TrimSpace(strings.TrimPrefix(err.Error(), "    ✗ "))}
		}
	}
	return err
}

// withhold records err as an undone step and says so when it is a
// [refusal], and reports whether it was one: the caller goes on with what
// does not depend on the step, and stops on any other error.
func (p *provisioner) withhold(err error) bool {
	var refused *refusal
	if !errors.As(err, &refused) {
		return false
	}
	fmt.Fprintf(p.errOut, "    ✗ %v; carrying on with what does not depend on it\n", refused)
	p.undone = append(p.undone, undone{
		project: refused.project,
		step:    refused.step,
		reason:  fmt.Sprintf("GitLab refused it (%s); it takes %s", refused.answer, refused.needs),
	})
	return true
}

// skipDependent records step in the fixture project path as undone without
// attempting it, because it depends on a step GitLab refused.
func (p *provisioner) skipDependent(path, step, because string) {
	project := p.namespace + "/" + path
	fmt.Fprintf(p.errOut, "    - not attempted: to %s in %s, since %s\n", step, project, because)
	p.undone = append(p.undone, undone{project: project, step: step, reason: "not attempted, since " + because})
}

// reportUndone writes every step the run left undone, with its project and
// reason, so the run's own output says what did not happen.
func (p *provisioner) reportUndone(w io.Writer) {
	fmt.Fprintf(w, "\nNot done (%d):\n", len(p.undone))
	for _, step := range p.undone {
		fmt.Fprintf(w, "  - %s: to %s: %s\n", step.project, step.step, step.reason)
	}
}
