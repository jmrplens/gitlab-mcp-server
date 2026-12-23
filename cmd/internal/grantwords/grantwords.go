// Copyright (c) 2026 José M. Requena Plens
// SPDX-License-Identifier: MIT

package grantwords

import (
	"fmt"
	"slices"
	"strings"

	"github.com/jmrplens/gitlab-mcp-server/v3/internal/finegrained"
)

// Words is the wording of one language: the two column headings a table of
// requirements carries, and every phrase a requirement is written in.
type Words struct {
	// Needs and ServedEmpty head the columns of what an action needs and of
	// the parts of its answer a fine-grained token is served empty.
	Needs       string
	ServedEmpty string

	// notReachable opens the entry of an action no fine-grained token runs.
	notReachable string
	// oneOf opens the entry of an action with several ways of running.
	oneOf string
	// or separates ways, and the denials of the ways no token takes.
	or string
	// deniedWays leads into the ways no fine-grained token takes, after what
	// the others need.
	deniedWays string
	// optional leads into what the requests an action sends on some calls
	// only need, and optionalDenied into those of them no fine-grained token
	// passes, after every way.
	optional       string
	optionalDenied string
	// notJudged is a request GitLab leaves out of the grant check.
	notJudged string
	// noPermission is a way that needs nothing.
	noPermission string
	// at joins a need's permissions to its boundaries, and boundaryOr joins
	// the boundaries.
	at         string
	boundaryOr string
	// boundaries are the words a boundary is written in where they are not
	// GitLab's own; a boundary it does not hold is written as GitLab names it.
	boundaries map[string]string
	// offeredAt says at which boundaries, the first %s, GitLab's token
	// creation page offers a permission only under the conditions of the
	// second %s, which are each written in conditions and joined by
	// conditionAnd; offeredOnly says the same of every boundary the need
	// names, which it leaves out. A condition conditions does not hold is
	// written as GitLab names it.
	offeredAt    string
	offeredOnly  string
	conditions   map[string]string
	conditionAnd string
	// always and without say when a part of the answer is served empty:
	// always, or unless the grant holds what follows without. included comes
	// before either for a part only some calls ask for, its %s the name such
	// a call gives in its include input.
	always   string
	without  string
	included string

	// The denials, one format per cause; each %s is the element GitLab
	// names, and unresolvable's second %s is what GitLab does about it.
	mutationUndeclared string
	typeUndeclared     string
	payloadUndeclared  string
	unresolvable       string
	restTodo           string
	undeclared         string
	// The effects of a boundary that never resolves.
	effectRefused   string
	effectCommitted string
	effectNull      string
}

// English is the English wording.
func English() *Words {
	return &Words{
		Needs:          "Needs",
		ServedEmpty:    "Served empty",
		notReachable:   "Not reachable at this release: ",
		oneOf:          "one of: ",
		or:             " **or** ",
		deniedWays:     ". With an input that sends another request instead, not reachable at this release: ",
		optional:       ". Some calls also need: ",
		optionalDenied: ". Some calls also send a request no fine-grained token passes at this release: ",
		notJudged:      "a request GitLab does not judge by the grant",
		noPermission:   "no permission",
		at:             " at ",
		boundaryOr:     " or ",
		offeredAt:      "offered at %s only %s",
		offeredOnly:    "offered only %s",
		conditions: map[string]string{
			"admin":              "to administrators",
			"gitlab_team_member": "to GitLab team members",
			"saas":               "on GitLab.com",
			"self_managed":       "on GitLab Self-Managed",
		},
		conditionAnd:       " and ",
		always:             "always",
		without:            "without ",
		included:           "with `include: %s`, ",
		mutationUndeclared: "GitLab declares no fine-grained permission for the mutation %s, and refuses it",
		typeUndeclared:     "GitLab declares no fine-grained permission for %s, which the answer is made of",
		payloadUndeclared:  "GitLab declares no fine-grained permission for %s in the answer, so the write commits and its answer is lost",
		unresolvable:       "%s is declared at a boundary the object the action reaches never resolves to, %s",
		restTodo:           "GitLab marks %s as not yet supported for fine-grained tokens",
		undeclared:         "GitLab declares no fine-grained permission for %s",
		effectRefused:      "so GitLab refuses the write before it runs",
		effectCommitted:    "so the write commits and its answer is lost",
		effectNull:         "so GitLab answers it as null or leaves it out of the list",
	}
}

// Spanish is the Spanish wording. A boundary is written the way the Spanish
// fine-grained tokens guide names it.
func Spanish() *Words {
	return &Words{
		Needs:          "Necesita",
		ServedEmpty:    "Se sirve vacío",
		notReachable:   "No alcanzable en esta versión: ",
		oneOf:          "una de: ",
		or:             " **o** ",
		deniedWays:     ". Con una entrada que envía otra petición en su lugar, no alcanzable en esta versión: ",
		optional:       ". Algunas llamadas también necesitan: ",
		optionalDenied: ". Algunas llamadas también envían una petición que ningún token de grano fino supera en esta versión: ",
		notJudged:      "una petición que GitLab no juzga por la concesión",
		noPermission:   "ningún permiso",
		at:             " en ",
		boundaryOr:     " o ",
		boundaries: map[string]string{
			"project":  "proyecto",
			"group":    "grupo",
			"user":     "usuario",
			"instance": "instancia",
		},
		// The notes stay within a character or two of the English ones: the
		// site stacks a table on a phone by the length of its longest cell,
		// in each language apart, and its facts check fails when a page and
		// its twin disagree, which the plural "a administradores" made the
		// project alias table do.
		offeredAt:   "ofrecido en %s solo %s",
		offeredOnly: "ofrecido solo %s",
		conditions: map[string]string{
			"admin":              "al administrador",
			"gitlab_team_member": "al equipo de GitLab",
			"saas":               "en GitLab.com",
			"self_managed":       "en GitLab Self-Managed",
		},
		conditionAnd:       " y ",
		always:             "siempre",
		without:            "sin ",
		included:           "con `include: %s`, ",
		mutationUndeclared: "GitLab no declara ningún permiso de grano fino para la mutación %s, y la rechaza",
		typeUndeclared:     "GitLab no declara ningún permiso de grano fino para %s, del que está hecha la respuesta",
		payloadUndeclared:  "GitLab no declara ningún permiso de grano fino para %s en la respuesta, así que la escritura se confirma y su respuesta se pierde",
		unresolvable:       "%s se declara en un ámbito al que nunca se resuelve el objeto que alcanza la acción, %s",
		restTodo:           "GitLab marca %s como aún no admitido para tokens de grano fino",
		undeclared:         "GitLab no declara ningún permiso de grano fino para %s",
		effectRefused:      "así que GitLab rechaza la escritura antes de que se ejecute",
		effectCommitted:    "así que la escritura se confirma y su respuesta se pierde",
		effectNull:         "así que GitLab lo responde como null o lo deja fuera de la lista",
	}
}

// NeedsText is what the action needs, way by way, the ways no fine-grained
// token takes when some other way runs, and then what the requests it sends
// on some calls only need, and those of them no fine-grained token passes.
// The ways no token takes are alternatives to the others, so they are joined
// as ways are; the requests sent on some calls only are each a request of its
// own, so their needs are joined as one way's are, and so are their denials.
func (w *Words) NeedsText(description *finegrained.Description) string {
	if description.Denied != nil {
		return w.notReachable + w.denialText(description.Denied)
	}
	ways := make([]string, len(description.AnyOf))
	for i, way := range description.AnyOf {
		ways[i] = w.wayText(way)
	}
	text := strings.Join(ways, w.or)
	if len(ways) > 1 {
		text = w.oneOf + text
	}
	if len(description.DeniedWays) > 0 {
		text += w.deniedWays + w.denialsText(description.DeniedWays, w.or)
	}
	if len(description.OptionalNeeds) > 0 {
		needs := make([]string, len(description.OptionalNeeds))
		for i, need := range description.OptionalNeeds {
			needs[i] = w.needText(need)
		}
		text += w.optional + strings.Join(needs, needsSeparator)
	}
	if len(description.OptionalDenied) > 0 {
		text += w.optionalDenied + w.denialsText(description.OptionalDenied, needsSeparator)
	}
	return text
}

// needsSeparator joins the needs of one way, which a grant has to hold all
// of; it is a semicolon because a need's own permissions are joined by
// commas.
const needsSeparator = "; "

// denialsText says why no fine-grained token passes each of denials, joined
// by sep.
func (w *Words) denialsText(denials []finegrained.Denial, sep string) string {
	reasons := make([]string, len(denials))
	for i := range denials {
		reasons[i] = w.denialText(&denials[i])
	}
	return strings.Join(reasons, sep)
}

// wayText is what one way of running the action needs.
func (w *Words) wayText(way finegrained.Way) string {
	parts := make([]string, 0, len(way.Needs)+1)
	for _, need := range way.Needs {
		parts = append(parts, w.needText(need))
	}
	if way.NotJudged {
		parts = append(parts, w.notJudged)
	}
	if len(parts) == 0 {
		return w.noPermission
	}
	return strings.Join(parts, needsSeparator)
}

// needText is one need: every permission, at one of the boundaries, and in
// parentheses where GitLab's token creation page offers a permission there
// only under a condition.
func (w *Words) needText(need finegrained.Need) string {
	boundaries := make([]string, len(need.At))
	for i, boundary := range need.At {
		boundaries[i] = w.boundary(boundary)
	}
	return strings.Join(need.Permissions, ", ") + w.at + strings.Join(boundaries, w.boundaryOr) + w.offeredText(need)
}

// offeredText says, in parentheses with its leading space, where GitLab's
// token creation page offers a permission of need only under conditions, or
// is empty when it offers every one of them to anyone. The boundaries one
// permission is offered at under the same conditions are named together, and
// left out when they are every boundary the need names; a need of one
// permission leaves its name out, since the line names it just before.
func (w *Words) offeredText(need finegrained.Need) string {
	if len(need.OfferedOnly) == 0 {
		return ""
	}
	var offers []string
	for start := 0; start < len(need.OfferedOnly); {
		offer := need.OfferedOnly[start]
		end := start + 1
		for end < len(need.OfferedOnly) && need.OfferedOnly[end].Permission == offer.Permission &&
			slices.Equal(need.OfferedOnly[end].When, offer.When) {
			end++
		}
		at := make([]string, 0, end-start)
		for _, same := range need.OfferedOnly[start:end] {
			at = append(at, same.At)
		}
		offers = append(offers, w.offerText(need, offer, at))
		start = end
	}
	return " (" + strings.Join(offers, needsSeparator) + ")"
}

// offerText words one permission of need offered under the conditions of
// offer at the boundaries in at.
func (w *Words) offerText(need finegrained.Need, offer finegrained.Offer, at []string) string {
	conditions := make([]string, len(offer.When))
	for i, condition := range offer.When {
		conditions[i] = w.condition(condition)
	}
	when := strings.Join(conditions, w.conditionAnd)
	text := fmt.Sprintf(w.offeredOnly, when)
	if !slices.Equal(at, need.At) {
		boundaries := make([]string, len(at))
		for i, boundary := range at {
			boundaries[i] = w.boundary(boundary)
		}
		text = fmt.Sprintf(w.offeredAt, strings.Join(boundaries, w.boundaryOr), when)
	}
	if len(need.Permissions) > 1 {
		text = offer.Permission + " " + text
	}
	return text
}

// condition is one condition in the language's words.
func (w *Words) condition(name string) string {
	if word, ok := w.conditions[name]; ok {
		return word
	}
	return name
}

// boundary is one boundary in the language's words.
func (w *Words) boundary(name string) string {
	if word, ok := w.boundaries[name]; ok {
		return word
	}
	return name
}

// ServedEmptyText names the parts of the answer a fine-grained token may be
// served empty, or is empty when there is none: the ones of every answer
// first, then the ones only a call that names them in include asks for.
func (w *Words) ServedEmptyText(description *finegrained.Description) string {
	var parts []string
	for _, selection := range description.AlwaysEmpty {
		parts = append(parts, w.emptyPart(selection, "", nil))
	}
	for _, position := range description.EmptyWithout {
		parts = append(parts, w.emptyPart(position.Selection, "", position.Needs))
	}
	for _, position := range description.EmptyWhenIncluded {
		parts = append(parts, w.emptyPart(position.Selection, fmt.Sprintf(w.included, position.Include), position.Needs))
	}
	return strings.Join(parts, ", ")
}

// emptyPart words one part served empty: its selection and, in parentheses
// after condition, that it always is or the needs it is without.
func (w *Words) emptyPart(selection, condition string, needs []finegrained.Need) string {
	when := w.always
	if len(needs) > 0 {
		words := make([]string, len(needs))
		for i, need := range needs {
			words[i] = w.needText(need)
		}
		when = w.without + strings.Join(words, "; ")
	}
	return "`" + selection + "` (" + condition + when + ")"
}

// denialText says why no fine-grained token reaches an action.
func (w *Words) denialText(denial *finegrained.Denial) string {
	element := "`" + denial.Element + "`"
	switch denial.Cause {
	case finegrained.CauseMutationUndeclared:
		return fmt.Sprintf(w.mutationUndeclared, element)
	case finegrained.CauseTypeUndeclared:
		return fmt.Sprintf(w.typeUndeclared, element)
	case finegrained.CausePayloadUndeclared:
		return fmt.Sprintf(w.payloadUndeclared, element)
	case finegrained.CauseBoundaryUnresolvable:
		return fmt.Sprintf(w.unresolvable, element, w.unresolvedEffect(denial.Effect))
	case finegrained.CauseRESTTodo:
		return fmt.Sprintf(w.restTodo, element)
	default:
		return fmt.Sprintf(w.undeclared, element)
	}
}

// unresolvedEffect words what GitLab does where a boundary never resolves: a
// mutation's own check refuses it before anything runs, a write's answer is
// lost after the write commits, and a read answers null or leaves the object
// out of its list.
func (w *Words) unresolvedEffect(effect finegrained.Effect) string {
	switch effect {
	case finegrained.EffectRefused:
		return w.effectRefused
	case finegrained.EffectCommittedThenNull:
		return w.effectCommitted
	default:
		return w.effectNull
	}
}
