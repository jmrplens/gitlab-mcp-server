// Copyright (c) 2026 José M. Requena Plens
// SPDX-License-Identifier: MIT

package toolutil

import (
	"context"
	"fmt"
	"net/http"
	"slices"
	"strconv"
	"strings"

	"github.com/modelcontextprotocol/go-sdk/mcp"
	gl "gitlab.com/gitlab-org/api/client-go/v3"

	"github.com/jmrplens/gitlab-mcp-server/v3/internal/edition"
	gitlabclient "github.com/jmrplens/gitlab-mcp-server/v3/internal/gitlab"
)

// The write of a protected branch or a protected tag is one GitLab can answer
// 200 or 201 having dropped a part of it. A Community Edition instance declares
// only deploy keys in allowed_to_push and allowed_to_create, and Grape removes
// every param a route does not declare, so a user, a group, a role or an
// unprotect level asked for there is gone without a word. A protection rule is
// a security control, so what GitLab answers is compared with what the call
// asked for, and the answer says which part is not there.
//
// The comparison is written so that it neither misses a part that was dropped
// nor reports one that was stored:
//
//   - It judges only what the call named. The role GitLab adds where the call
//     named none is never a finding.
//   - A list is judged by containment, each stored entry answering for one
//     asked, whatever the order. GitLab keeps a level param and an entry of the
//     same list side by side. One asked for twice needs to be there once.
//   - An entry naming a user, a group, a deploy key or a custom role is
//     answered by the stored entry with that ID, whatever its access level: a
//     deploy key comes back at level 40, which is not the Maintainer role. A
//     role is answered only by a stored entry with no ID of another kind.
//   - GitLab answers null for the ID of a group or a deploy key the token
//     cannot read, described as "Group" or "Deploy key". An asked one with no
//     answer beside such an entry is not confirmed, which is not dropped.
//   - An entry of an update that names its id is judged at that id: gone with
//     _destroy, and holding the asked values without it.

// ProtectedRefWrite is what a call did to the rule its answer shows.
type ProtectedRefWrite int

// The three ways a call leaves a rule: it created it, it changed it, or the
// rule was there and the call changed nothing.
const (
	ProtectedRefCreated ProtectedRefWrite = iota
	ProtectedRefUpdated
	ProtectedRefExisting
)

// ProtectedRefEntry is one entry of an allowed_to_* list as a call asked for
// it. A nil field is one the call did not name.
type ProtectedRefEntry struct {
	ID, UserID, GroupID, DeployKeyID, MemberRoleID *int64
	AccessLevel                                    *int
	Destroy                                        bool
}

// ProtectedRefRow is one access level of a rule as GitLab answers it, with 0
// for an ID it sent null or left out.
type ProtectedRefRow struct {
	ID, UserID, GroupID, DeployKeyID, MemberRoleID int64
	AccessLevel                                    int
	Description                                    string
}

// ProtectedRefAccess is one access list of a rule: what the call asked for, by
// the param of one level and by the entries of the list, and what GitLab
// answers. EmptyLimitsNobody is set for the list of who may unprotect, whose
// absence leaves it to every Maintainer: a push, merge or create list with no
// entry left lets nobody.
type ProtectedRefAccess struct {
	Param             string
	LevelParam        string
	Level             *int
	Entries           []ProtectedRefEntry
	Rows              []ProtectedRefRow
	EmptyLimitsNobody bool
}

// ProtectedRefValue is one single value of a rule, such as a flag, as asked for
// and as GitLab answers it.
type ProtectedRefValue struct {
	Param, Asked, Answered string
}

// ProtectedRefFlag returns the value of a flag the call gave, and nothing for
// one it left out.
func ProtectedRefFlag(param string, asked *bool, answered bool) []ProtectedRefValue {
	if asked == nil {
		return nil
	}
	return []ProtectedRefValue{{Param: param, Asked: strconv.FormatBool(*asked), Answered: strconv.FormatBool(answered)}}
}

// ProtectedRefReport is what the comparison of a protected branch or tag with
// the call that wrote it found. The output of the write carries it beside the
// rule, unpublished, and its Markdown writes it. A nil report is a write whose
// rule holds all that was asked for, which has nothing to say.
type ProtectedRefReport struct {
	// Write is what the call did.
	Write ProtectedRefWrite
	// Missing is what was asked for and is not in the rule.
	Missing []string
	// Unconfirmed is what the answer does not show either way.
	Unconfirmed []string
	// Extra is what a rule that was already there holds beside what was asked
	// for, in the lists the call named.
	Extra []string
	// Reason says why GitLab leaves the missing part out, where the owner of
	// the action knows it.
	Reason string
	// NextStep is the one next step of a rule that misses a part. It never
	// removes the protection.
	NextStep string

	// missed are the params the missing parts belong to, and extraIDs the ids
	// of the entries Extra words, by the param of their list.
	missed   []string
	extraIDs map[string][]int64
	// judged are the parts Missing and Unconfirmed name.
	judged map[string]bool
}

// The descriptions GitLab gives an entry of a role
// (ProtectedRefAccess.human_access_levels), and the ones that stand for a group
// and a deploy key it hides from the caller. It writes all of them in English
// whatever the user's language is.
var protectedRefRoleDescriptions = []string{"Developers + Maintainers", "Maintainers", "Instance admins", "No one"}

const (
	hiddenGroupDescription     = "Group"
	hiddenDeployKeyDescription = "Deploy key"
)

// ProtectedRefNobody is what a list of who may push or merge with no entry says
// of the rule. GitLab asks whether any entry admits the user
// (app/models/concerns/protected_ref.rb), so a rule without one admits nobody,
// and an empty cell would read as nothing known.
const ProtectedRefNobody = "No one (the rule has no entry)"

// CompareProtectedRef compares a rule with the call that asked for it. It is
// nil when the rule was created or updated and holds everything; a rule that
// was already there always has a report, since its answer has to say that
// nothing was changed.
func CompareProtectedRef(write ProtectedRefWrite, lists []ProtectedRefAccess, values ...ProtectedRefValue) *ProtectedRefReport {
	report := &ProtectedRefReport{Write: write, extraIDs: map[string][]int64{}, judged: map[string]bool{}}
	for _, list := range lists {
		report.compareList(list)
	}
	for _, value := range values {
		if value.Asked != value.Answered {
			report.miss(value.Param, fmt.Sprintf("%s %s (GitLab answers %s)", value.Param, value.Asked, value.Answered))
		}
	}
	if write != ProtectedRefExisting && len(report.Missing) == 0 && len(report.Unconfirmed) == 0 {
		return nil
	}
	return report
}

// Contradicted reports whether the rule misses a part of what was asked for.
func (r *ProtectedRefReport) Contradicted() bool {
	return r != nil && len(r.Missing) > 0
}

// Missed reports whether a missing part belongs to one of params.
func (r *ProtectedRefReport) Missed(params ...string) bool {
	return r != nil && slices.ContainsFunc(params, func(param string) bool { return slices.Contains(r.missed, param) })
}

// ExtraIDs are the ids of the entries a rule that was already there holds in
// the list param beside what was asked for.
func (r *ProtectedRefReport) ExtraIDs(param string) []int64 {
	return r.extraIDs[param]
}

// miss records a part that is not in the rule and the param it belongs to.
func (r *ProtectedRefReport) miss(param, part string) {
	if !r.judge(part) {
		return
	}
	r.Missing = append(r.Missing, part)
	if !slices.Contains(r.missed, param) {
		r.missed = append(r.missed, param)
	}
}

// leaveOpen records a part the answer does not show either way.
func (r *ProtectedRefReport) leaveOpen(part string) {
	if r.judge(part) {
		r.Unconfirmed = append(r.Unconfirmed, part)
	}
}

// judge reports whether part is still to be recorded, and marks it. One asked
// for twice is one part of the rule, so what was found of it first stands: the
// hidden entry that may be a group is not free for the same group again.
func (r *ProtectedRefReport) judge(part string) bool {
	if r.judged[part] {
		return false
	}
	r.judged[part] = true
	return true
}

// refRows are the stored entries of one list, with those already taken as the
// answer to an asked one and who was found there, so that one asked for twice
// is not missed in a rule that holds it once.
type refRows struct {
	rows              []ProtectedRefRow
	taken             []bool
	found             map[string]bool
	emptyLimitsNobody bool
}

// letsNobodyElse reports whether the list lets nobody but the ones already
// found in it, so that it holds a No access that has no entry of its own:
// GitLab lets nobody push through a rule whose last push entry was removed.
func (s *refRows) letsNobodyElse() bool {
	return !s.emptyLimitsNobody && !slices.Contains(s.taken, false)
}

// take returns the first free entry match accepts and marks it as taken.
func (s *refRows) take(match func(ProtectedRefRow) bool) (ProtectedRefRow, bool) {
	for i, row := range s.rows {
		if !s.taken[i] && match(row) {
			s.taken[i] = true
			return row, true
		}
	}
	return ProtectedRefRow{}, false
}

// compareList compares one list. The entries that name an id are read first,
// since each has one stored entry and no choice, then the ones that name a
// user, a group, a deploy key or a custom role, and the roles last.
func (r *ProtectedRefReport) compareList(list ProtectedRefAccess) {
	stored := &refRows{rows: list.Rows, taken: make([]bool, len(list.Rows)), found: map[string]bool{}, emptyLimitsNobody: list.EmptyLimitsNobody}
	var roles []ProtectedRefEntry
	for _, entry := range list.Entries {
		if entry.ID != nil {
			r.compareEntryAtID(list.Param, entry, stored)
		}
	}
	for _, entry := range list.Entries {
		switch {
		case entry.ID != nil:
		case entry.namesGrantee():
			r.compareGrantee(list.Param, entry, stored)
		case entry.AccessLevel != nil:
			roles = append(roles, entry)
		}
	}
	if list.Level != nil {
		r.compareRole(list.LevelParam, *list.Level, stored)
	}
	for _, role := range roles {
		r.compareRole(list.Param, *role.AccessLevel, stored)
	}
	if r.Write != ProtectedRefExisting || list.Level == nil && len(list.Entries) == 0 {
		return
	}
	for i, row := range stored.rows {
		if !stored.taken[i] {
			r.Extra = append(r.Extra, list.Param+" "+row.grantee())
			r.extraIDs[list.Param] = append(r.extraIDs[list.Param], row.ID)
		}
	}
}

// compareEntryAtID judges an entry an update names by its id.
func (r *ProtectedRefReport) compareEntryAtID(param string, entry ProtectedRefEntry, stored *refRows) {
	at := fmt.Sprintf("%s entry %d", param, *entry.ID)
	row, found := stored.take(func(row ProtectedRefRow) bool { return row.ID == *entry.ID })
	switch {
	case entry.Destroy:
		if found {
			r.miss(param, at+" removed (it is still there)")
		}
	case !found:
		r.miss(param, at)
	case entry.namesGrantee():
		r.judgeGrantee(param, at+" as "+entry.grantee(), entry.answeredBy(row), entry.mayBeHiddenIn(row))
	case entry.AccessLevel != nil && row.AccessLevel != *entry.AccessLevel:
		r.miss(param, at+" as "+entry.grantee())
	}
}

// compareGrantee judges an entry that names a user, a group, a deploy key or a
// custom role. One the call repeats takes no hidden entry: the first was given
// the one that may be it, and a second would leave the next entry asked for,
// which may be there as well, without one.
func (r *ProtectedRefReport) compareGrantee(param string, entry ProtectedRefEntry, stored *refRows) {
	who := entry.grantee()
	_, there := stored.take(entry.answeredBy)
	if _, repeated := stored.found[who]; repeated {
		return
	}
	stored.found[who] = there
	hidden := false
	if !there {
		_, hidden = stored.take(entry.mayBeHiddenIn)
	}
	r.judgeGrantee(param, param+" "+who, there, hidden)
}

// judgeGrantee records an entry that is not there as missing, or as not
// confirmed when the rule holds one GitLab hides that may be it.
func (r *ProtectedRefReport) judgeGrantee(param, part string, there, hidden bool) {
	switch {
	case there:
	case hidden:
		r.leaveOpen(part)
	default:
		r.miss(param, part)
	}
}

// compareRole judges a role asked for by its level. A stored entry with no ID
// and a description no release of GitLab is known to give is not taken as the
// role, nor its absence as proved. No access is also held by a list that lets
// nobody else, whatever it lacks an entry for.
func (r *ProtectedRefReport) compareRole(param string, level int, stored *refRows) {
	who := roleName(level)
	part := param + " " + who
	atLevel := func(row ProtectedRefRow) bool { return row.AccessLevel == level && !row.namesGrantee() }
	if _, there := stored.take(func(row ProtectedRefRow) bool { return atLevel(row) && row.isRole() }); there || stored.found[who] {
		stored.found[who] = true
		return
	}
	if level == int(gl.NoPermissions) && stored.letsNobodyElse() {
		return
	}
	if _, unclear := stored.take(func(row ProtectedRefRow) bool { return atLevel(row) && !row.isHidden() }); unclear {
		r.leaveOpen(part)
		return
	}
	r.miss(param, part)
}

// namesGrantee reports whether the entry names somebody by an ID rather than a
// role.
func (e ProtectedRefEntry) namesGrantee() bool {
	return e.UserID != nil || e.GroupID != nil || e.DeployKeyID != nil || e.MemberRoleID != nil
}

// answeredBy reports whether row holds every ID the entry names.
func (e ProtectedRefEntry) answeredBy(row ProtectedRefRow) bool {
	holds := func(asked *int64, stored int64) bool { return asked == nil || *asked == stored }
	return holds(e.UserID, row.UserID) && holds(e.GroupID, row.GroupID) &&
		holds(e.DeployKeyID, row.DeployKeyID) && holds(e.MemberRoleID, row.MemberRoleID)
}

// mayBeHiddenIn reports whether row may be the entry with its ID hidden: a row
// with no ID that is described neither as a role nor as the other kind GitLab
// hides. A user is never hidden.
func (e ProtectedRefEntry) mayBeHiddenIn(row ProtectedRefRow) bool {
	if e.UserID != nil || row.namesGrantee() || row.isRole() {
		return false
	}
	switch row.Description {
	case hiddenGroupDescription:
		return e.GroupID != nil
	case hiddenDeployKeyDescription:
		return e.DeployKeyID != nil
	default:
		return true
	}
}

// grantee words who the entry is about.
func (e ProtectedRefEntry) grantee() string {
	var names []string
	for _, id := range []struct {
		kind string
		id   *int64
	}{{"user", e.UserID}, {"group", e.GroupID}, {"deploy key", e.DeployKeyID}, {"custom role", e.MemberRoleID}} {
		if id.id != nil {
			names = append(names, fmt.Sprintf("%s %d", id.kind, *id.id))
		}
	}
	if len(names) == 0 {
		return roleName(*e.AccessLevel)
	}
	return strings.Join(names, " and ")
}

// namesGrantee reports whether the stored entry carries the ID of somebody.
func (r ProtectedRefRow) namesGrantee() bool {
	return r.UserID != 0 || r.GroupID != 0 || r.DeployKeyID != 0 || r.MemberRoleID != 0
}

// isRole reports whether the description is one GitLab gives a role, or is not
// there.
func (r ProtectedRefRow) isRole() bool {
	return r.Description == "" || slices.Contains(protectedRefRoleDescriptions, r.Description)
}

// isHidden reports whether the description stands for a group or a deploy key
// the token cannot read.
func (r ProtectedRefRow) isHidden() bool {
	return r.Description == hiddenGroupDescription || r.Description == hiddenDeployKeyDescription
}

// grantee words who the stored entry is about: its ID, its role, or GitLab's
// description where it is neither.
func (r ProtectedRefRow) grantee() string {
	pointer := func(id int64) *int64 {
		if id == 0 {
			return nil
		}
		return &id
	}
	if !r.namesGrantee() && !r.isRole() {
		return r.Description
	}
	return ProtectedRefEntry{
		UserID: pointer(r.UserID), GroupID: pointer(r.GroupID), DeployKeyID: pointer(r.DeployKeyID),
		MemberRoleID: pointer(r.MemberRoleID), AccessLevel: &r.AccessLevel,
	}.grantee()
}

// roleName is the name of a role by its level.
func roleName(level int) string {
	return AccessLevelDescription(gl.AccessLevelValue(level))
}

// ProtectedRefCard starts the card of a protected branch or tag: its heading,
// then the report, ahead of the rule itself.
func ProtectedRefCard(b *strings.Builder, heading string, report *ProtectedRefReport) *Card {
	c := NewCard(b, heading)
	report.describe(c)
	return c
}

// ProtectedRefResult wraps the card of a protected branch or tag in a tool
// result, marked as an error when the rule misses a part of what was asked.
// The rule was written all the same, so the card carries it whole: a bare error
// reads as a write that did not happen, which a model repeats, or undoes by
// removing the protection.
func ProtectedRefResult(card string, report *ProtectedRefReport) *mcp.CallToolResult {
	if report.Contradicted() {
		return ErrorResultAnnotated(card, ContentMutate)
	}
	return ToolResultWithMarkdown(card)
}

// describe writes what the call did, what is not in the rule and why, and what
// the answer does not show. A nil report writes nothing.
func (r *ProtectedRefReport) describe(c *Card) {
	if r == nil {
		return
	}
	c.Warn(protectedRefOutcomes[r.Write], r.Contradicted())
	c.Flag("", "Already protected, so nothing was changed. This is the rule that was there", r.Write == ProtectedRefExisting && !r.Contradicted())
	c.Field("Not there", firstParts(r.Missing))
	c.Field("Why", r.Reason)
	c.Field("Not confirmed", firstParts(r.Unconfirmed))
	if len(r.Unconfirmed) > 0 {
		c.Field("Why not confirmed", "The rule holds an entry whose ID GitLab does not show, as it does for a group or a deploy key this token cannot read")
	}
	c.Field("Also in the rule", strings.Join(r.Extra, ", "))
}

// firstParts joins the first [nestedParamsNamed] parts and counts the rest: a
// call has room for hundreds of thousands of entries, and the answer is not to
// be as long as the call.
func firstParts(parts []string) string {
	if len(parts) <= nestedParamsNamed {
		return strings.Join(parts, ", ")
	}
	return fmt.Sprintf("%s and %d more", strings.Join(parts[:nestedParamsNamed], ", "), len(parts)-nestedParamsNamed)
}

// protectedRefOutcomes says, for each way a call leaves a rule, that the rule
// misses a part and that the call is not to be made again.
var protectedRefOutcomes = map[ProtectedRefWrite]string{
	ProtectedRefCreated:  "The rule was created without a part of what was asked. It is in force as shown here, so do not repeat this call",
	ProtectedRefUpdated:  "GitLab answered this update without applying a part of it. The rule is as shown here, so do not repeat this call",
	ProtectedRefExisting: "Already protected, so nothing was changed, and the rule that was there does not hold all that was asked. Do not repeat this call",
}

// Hints returns the next steps of the rule's card: the report's own one when
// the rule misses a part, confirm ahead of usual when a part is not confirmed,
// and usual otherwise.
func (r *ProtectedRefReport) Hints(confirm string, usual ...string) []string {
	switch {
	case r.Contradicted():
		return []string{r.NextStep}
	case r != nil && len(r.Unconfirmed) > 0:
		return append([]string{confirm}, usual...)
	default:
		return usual
	}
}

// ProtectedRefLevelInstead is what a refusal of an entry list says instead of
// the call without it ([ActionRoute.InsteadOfPruned]): levelParam names the
// role that may do verb on any instance, and a call that names nobody lets
// Maintainers.
func ProtectedRefLevelInstead(verb, levelParam string) string {
	return fmt.Sprintf("Name the role that may %s with %s, which every GitLab takes: 0 for nobody, 30 for Developer, 40 for Maintainer, 60 for Admin on GitLab Self-Managed. "+
		"Do not just leave the entry out: a rule that names nobody lets Maintainers %s.", verb, levelParam, verb)
}

// CheckProtectedRefEntries refuses, before anything is sent, an entry with
// _destroy and no id, which GitLab ignores: the caller would be told of a
// removal that never was.
func CheckProtectedRefEntries(op string, lists ...ProtectedRefAccess) error {
	for _, list := range lists {
		for _, entry := range list.Entries {
			if entry.Destroy && entry.ID == nil {
				return fmt.Errorf("%s: nothing was sent: an entry of %s with _destroy needs the id of the entry to remove, which the rule lists, and GitLab ignores one without it", op, list.Param)
			}
		}
	}
	return nil
}

// NewProtectedRefEntryHint says what an id or a _destroy given in an entry of a
// rule that does not exist yet is for, as an input that has neither field
// answers one ([UnknownFieldHinter]). updateAction is the action that changes a
// rule that is there. It is empty for any other field.
func NewProtectedRefEntryHint(field, updateAction string) string {
	if field != "id" && field != "_destroy" {
		return ""
	}
	return "An id and _destroy name an entry the rule already has, and a new rule has none. Leave both out, or change a rule that is there with " + updateAction
}

// ProtectedRefNotFoundHint explains the 404 of an update of a protected branch
// rule. GitLab answers the same for a rule that is not there and for an entry
// id the rule does not have, so a call that named one is told of both. The
// actions are the ones that read a rule and create one.
func ProtectedRefNotFoundHint(getAction, protectAction string, lists ...ProtectedRefAccess) string {
	for _, list := range lists {
		if slices.ContainsFunc(list.Entries, func(entry ProtectedRefEntry) bool { return entry.ID != nil }) {
			return "nothing was changed: either there is no rule of that name, or the rule has no entry with an id the call gives. Read the rule with " + getAction +
				" and take the ids from it. Only when it is not there either, create it with " + protectAction
		}
	}
	return "there may be no rule of that name. Create one with " + protectAction
}

// IsProtectedRefEntryTaken reports whether GitLab refused an update because the
// rule already has an entry it was given ("Push access levels access level has
// already been taken"). A name another rule has is refused in nearly the same
// words and is not one.
func IsProtectedRefEntryTaken(err error) bool {
	return IsHTTPStatus(err, http.StatusUnprocessableEntity) &&
		ContainsAny(err, "access levels") && ContainsAny(err, "has already been taken")
}

// ProtectedRefEntryTakenHint explains the refusal [IsProtectedRefEntryTaken]
// names. getAction is the action that reads the rule.
func ProtectedRefEntryTakenHint(getAction string) string {
	return "nothing was changed: an update adds the entries it is given, and the rule already has one of them. Read the rule with " + getAction + " and send only what is missing"
}

// The release from which Community Edition reads the entries of allowed_to_push
// and allowed_to_create, deploy keys alone. GitLab's documentation says 18.10,
// and no 18.10 release has it: the params are Enterprise Edition's there
// (lib/api/helpers/protected_branches_helpers.rb and protected_tags_helpers.rb
// at v18.10.8-ee and v18.11.0-ee).
const (
	communityReadsEntriesSinceMajor = 18
	communityReadsEntriesSinceMinor = 11
)

// The release from which Community Edition reads the id and _destroy of an
// entry of allowed_to_push. Before it the route declares deploy_key_id alone
// (lib/api/helpers/protected_branches_helpers.rb at v19.6.2-ee and v19.7.0-ee).
const (
	communityReadsEntryIDsSinceMajor = 19
	communityReadsEntryIDsSinceMinor = 7
)

// communityOlderThan reports whether client is a Community Edition instance
// known to run a release before major.minor. It asks GitLab nothing: an
// instance whose build or version is not known is not one.
func communityOlderThan(ctx context.Context, client *gitlabclient.Client, major, minor int) bool {
	return client.Build() == edition.BuildCommunity && client.Version() != "" && !client.AtLeast(ctx, major, minor)
}

// CommunityDropsEntryIDs reports whether client is a Community Edition instance
// known to drop the id and _destroy of an entry, so that it can neither change
// nor remove one.
func CommunityDropsEntryIDs(ctx context.Context, client *gitlabclient.Client) bool {
	return communityOlderThan(ctx, client, communityReadsEntryIDsSinceMajor, communityReadsEntryIDsSinceMinor)
}

// CheckCommunityReadsEntryIDs refuses, before anything is sent, an entry of a
// list that names one the rule has by its id, on an instance
// [CommunityDropsEntryIDs] is true of. wayOut is the sentence saying what the
// caller does instead.
func CheckCommunityReadsEntryIDs(ctx context.Context, client *gitlabclient.Client, op, wayOut string, list ProtectedRefAccess) error {
	named := slices.ContainsFunc(list.Entries, func(entry ProtectedRefEntry) bool { return entry.ID != nil })
	if !named || !CommunityDropsEntryIDs(ctx, client) {
		return nil
	}
	return fmt.Errorf("%s: nothing was sent: GitLab Community Edition reads the id and _destroy of an entry of %s from %d.%d, an older one drops both, and this instance reports %s. %s",
		op, list.Param, communityReadsEntryIDsSinceMajor, communityReadsEntryIDsSinceMinor, client.Version(), wayOut)
}

// CheckCommunityReadsEntries refuses, before anything is sent, the entries of a
// list on a Community Edition instance of a release that drops them and leaves
// the ref to every Maintainer. It asks GitLab nothing: an instance whose build
// or version is not known is let through, and the comparison of the answer
// tells what it dropped.
func CheckCommunityReadsEntries(ctx context.Context, client *gitlabclient.Client, op string, list ProtectedRefAccess) error {
	if len(list.Entries) == 0 || !communityOlderThan(ctx, client, communityReadsEntriesSinceMajor, communityReadsEntriesSinceMinor) {
		return nil
	}
	wayOut := "Leave it out"
	if list.LevelParam != "" {
		wayOut += " and name a role with " + list.LevelParam
	}
	return fmt.Errorf("%s: nothing was sent: GitLab Community Edition reads %s from %d.%d, an older one drops its entries, and this instance reports %s. %s",
		op, list.Param, communityReadsEntriesSinceMajor, communityReadsEntriesSinceMinor, client.Version(), wayOut)
}
