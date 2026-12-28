// Copyright (c) 2026 José M. Requena Plens
// SPDX-License-Identifier: MIT

package branchrules

import (
	"context"
	"errors"
	"fmt"
	"strconv"

	gl "gitlab.com/gitlab-org/api/client-go/v3"

	gitlabclient "github.com/jmrplens/gitlab-mcp-server/v3/internal/gitlab"
	"github.com/jmrplens/gitlab-mcp-server/v3/internal/toolutil"
)

// BranchRuleItem represents a branch rule summary.
//
// A field the Community document cannot select is a pointer or a slice that
// stays empty on a Community instance, so a caller told nothing about code
// owners reads the field as absent rather than as false. The tier tags name
// the licensed feature each field reports on; GitLab's schema declares none,
// so they come from the feature table the GitLab release licenses
// (ee/app/models/gitlab_subscriptions/features.rb).
type BranchRuleItem struct {
	ID                    string                `json:"id,omitempty"`
	Name                  string                `json:"name"`
	IsDefault             bool                  `json:"is_default"`
	IsProtected           bool                  `json:"is_protected"`
	MatchingBranchesCount int                   `json:"matching_branches_count"`
	CreatedAt             string                `json:"created_at,omitempty"`
	UpdatedAt             string                `json:"updated_at,omitempty"`
	IsGroupLevel          *bool                 `json:"is_group_level,omitempty" tier:"premium" jsonschema:"Whether the rule was created on a group rather than on this project, from GitLab 19.3"`
	SquashOption          string                `json:"squash_option,omitempty" jsonschema:"What squashing is set to on a merge request into these branches: Do not allow, Allow, Encourage or Require, in the token user's language. On the rule for all branches, which GitLab lists beside the branch rules, it is the project's own setting. On any other rule (Premium and Ultimate) it is that rule's override of the project's setting, absent when the rule sets none"`
	BranchProtection      *BranchProtection     `json:"branch_protection,omitempty"`
	ApprovalRules         []ApprovalRule        `json:"approval_rules,omitempty" tier:"premium"`
	ExternalStatusChecks  []ExternalStatusCheck `json:"external_status_checks,omitempty" tier:"ultimate"`

	// How many of the rule's approval rules and status checks GitLab answered
	// null, which the lists above leave out and the card names.
	approvalRulesNulled int
	statusChecksNulled  int

	// Whether GitLab answered the whole list null where the document asked for
	// it, which is how it answers a credential that may not read the list
	// (update_merge_request_setting for the approval rules,
	// read_external_status_check for the checks; neither asks for a license)
	// and a list it could not resolve. The list above is empty for it and the
	// card says so, since a rule that asks for no approval is another answer.
	approvalRulesHidden bool
	statusChecksHidden  bool
}

// BranchProtection holds protection settings for a branch rule: who may push,
// merge and unprotect, and the flags that decide what a push may do. The four
// security-policy flags are absent rather than false on a release older than
// 18.8, which is not asked about them (see [List]).
type BranchProtection struct {
	AllowForcePush                        bool         `json:"allow_force_push"`
	CodeOwnerApprovalRequired             *bool        `json:"code_owner_approval_required,omitempty" tier:"premium"`
	ModificationBlockedByPolicy           *bool        `json:"modification_blocked_by_policy,omitempty" tier:"ultimate"`
	ProtectedFromPushBySecurityPolicy     *bool        `json:"protected_from_push_by_security_policy,omitempty" tier:"ultimate"`
	WarnModificationBlockedByPolicy       *bool        `json:"warn_modification_blocked_by_policy,omitempty" tier:"ultimate"`
	WarnProtectedFromPushBySecurityPolicy *bool        `json:"warn_protected_from_push_by_security_policy,omitempty" tier:"ultimate"`
	PushAccessLevels                      []PushAccess `json:"push_access_levels,omitempty"`
	MergeAccessLevels                     []Access     `json:"merge_access_levels,omitempty"`
	UnprotectAccessLevels                 []Access     `json:"unprotect_access_levels,omitempty" tier:"premium"`

	// How many grants of each kind GitLab answered null, which the lists above
	// leave out and the card names.
	pushNulled      int
	mergeNulled     int
	unprotectNulled int
}

// Access is one grant on a protected branch: a role, and on Premium and above
// a specific user or group, allowed to merge into, push to or unprotect the
// branches the rule matches. The description is GitLab's own reading of the
// grant: the role's name, or the user's or the group's.
type Access struct {
	AccessLevel            int          `json:"access_level"`
	AccessLevelDescription string       `json:"access_level_description"`
	User                   *UserRef     `json:"user,omitempty" tier:"premium"`
	Group                  *AccessGroup `json:"group,omitempty" tier:"premium"`
	MemberRole             string       `json:"member_role,omitempty" tier:"ultimate" jsonschema:"Name of the custom role the grant is given to, from GitLab 19.2"`
}

// PushAccess is a push grant, the one kind that may name a deploy key.
type PushAccess struct {
	Access
	DeployKey *AccessDeployKey `json:"deploy_key,omitempty"`
}

// UserRef identifies a user a grant, a deploy key or an approval rule names.
// The id is the user's numeric id as a string wherever the user appears: a
// grant's user and a deploy key's user carry it bare, and an eligible
// approver, which GitLab identifies by a global ID (gid://gitlab/User/21), is
// read back to the same number, so one user matches itself across the
// response.
type UserRef struct {
	ID          string `json:"id"`
	Username    string `json:"username"`
	Name        string `json:"name"`
	PublicEmail string `json:"public_email,omitempty"`
	AvatarURL   string `json:"avatar_url,omitempty"`
	WebURL      string `json:"web_url"`
	WebPath     string `json:"web_path"`
}

// AccessGroup identifies a group a grant names. Its parent is not selected:
// the chain is recursive, so a document could only select it to a depth fixed
// in advance, and the group's web URL already spells its whole path.
type AccessGroup struct {
	ID        string `json:"id"`
	Name      string `json:"name"`
	WebURL    string `json:"web_url"`
	AvatarURL string `json:"avatar_url,omitempty"`
}

// AccessDeployKey is the deploy key a push grant names, with the user it is
// assigned to.
type AccessDeployKey struct {
	ID        string  `json:"id"`
	Title     string  `json:"title"`
	ExpiresAt string  `json:"expires_at,omitempty"`
	User      UserRef `json:"user"`
}

// ApprovalRule represents an approval rule associated with a branch rule.
type ApprovalRule struct {
	ID                       string    `json:"id"`
	Name                     string    `json:"name"`
	ApprovalsRequired        int       `json:"approvals_required"`
	Type                     string    `json:"type,omitempty"`
	CoverageMinimumThreshold *float64  `json:"coverage_minimum_threshold,omitempty" jsonschema:"Coverage percentage below which a coverage rule asks for approval, from GitLab 19.2"`
	EligibleApprovers        []UserRef `json:"eligible_approvers,omitempty"`

	// approversNulled is how many eligible approvers GitLab answered null,
	// which EligibleApprovers leaves out and the card names.
	approversNulled int
}

// ExternalStatusCheck represents an external status check on a branch rule.
// Whether an HMAC secret signs its requests is absent rather than false on a
// release older than 18.8, which is not asked (see [List]).
type ExternalStatusCheck struct {
	ID          string `json:"id"`
	Name        string `json:"name"`
	ExternalURL string `json:"external_url"`
	HMAC        *bool  `json:"hmac,omitempty"`
}

// GraphQL query.
//
// The selections a document repeats are spelled once below and concatenated,
// so the three grant lists and the two user positions cannot drift apart.
// Every Enterprise field is one GitLab adds in ee/, so on a Community instance
// the whole document would be refused rather than the field answered empty:
// that is why the Community document is a document of its own.
//
// The same refusal makes the newest field a document selects the oldest
// release it works on. Measured against GitLab's versioned GraphQL references
// (16.11, the oldest read, to 19.4), every field the base Community document
// and the base Enterprise document select is served from 16.11, while five the
// 18.8 Enterprise document adds are newer: an external status check's hmac
// (17.3), modificationBlockedByPolicy (18.0),
// protectedFromPushBySecurityPolicy (18.7) and the two warn-mode flags (18.8).
//
// The newest document of each edition adds what GitLab marks as an experiment
// (a rule's squashOption from 17.9, a grant's memberRole from 19.2 and a rule's
// isGroupLevel from 19.3) and the approval rule's coverageMinimumThreshold
// (19.2). GitLab may rename or remove an experiment, and would then refuse the
// newest document alone: the instance is asked again with the next one, which
// selects none, so what is lost is those fields and never the listing. See
// [List] for the order.
//
// GitLab also charges each document a complexity it refuses above 250 for an
// authenticated caller, and branchRules multiplies what one rule costs by the
// page size. Measured on GitLab.com on 2026-09-26, the 18.8 Enterprise document
// scores 137 at the default page of 20 and 226 at the largest of 100, the base
// Enterprise one 126 and 208, and the base Community one 49 and 80, 3 of each
// being the queryComplexity selection that asked for the figure. Selecting
// each group's parent as well cost 256 at a page of 100, which GitLab refuses,
// and is why no grant selects it. The newest Enterprise document is estimated
// at 243, so it leaves out what says least for its cost: a custom role's id
// and the sentence GitLab explains a squash option with.

// userRefSelection is every field AccessLevelUser offers, which is also what a
// user reference is published as wherever this package names one.
const userRefSelection = `id
            username
            name
            publicEmail
            avatarUrl
            webUrl
            webPath`

// accessGroupSelection is every field AccessLevelGroup offers but its parent.
const accessGroupSelection = `id
              name
              webUrl
              avatarUrl`

// accessLevelSelectionCE is what every edition reports about a grant.
const accessLevelSelectionCE = `accessLevel
              accessLevelDescription`

// accessLevelSelection is a grant as the Enterprise document selects it,
// with the user or group it names.
const accessLevelSelection = accessLevelSelectionCE + `
              user {
                ` + userRefSelection + `
              }
              group {
                ` + accessGroupSelection + `
              }`

// accessLevelRoleSelection is a grant as the newest Enterprise document
// selects it, with the custom role it may be given to.
const accessLevelRoleSelection = accessLevelSelection + `
              memberRole {
                name
              }`

// deployKeySelection is the deploy key a push grant may name.
const deployKeySelection = `deployKey {
                id
                title
                expiresAt
                user {
                  ` + userRefSelection + `
                }
              }`

// grantListsSelection is the three grant lists of a protection as both
// Enterprise documents select them.
const grantListsSelection = `pushAccessLevels {
            nodes {
              ` + accessLevelSelection + `
              ` + deployKeySelection + `
            }
          }
          mergeAccessLevels {
            nodes {
              ` + accessLevelSelection + `
            }
          }
          unprotectAccessLevels {
            nodes {
              ` + accessLevelSelection + `
            }
          }`

// approvalRulesSelection is a rule's approval rules with the users each lets
// approve, as the two older Enterprise documents select them.
const approvalRulesSelection = `approvalRules {
          nodes {
            id
            name
            approvalsRequired
            type
            eligibleApprovers {
              nodes {
                ` + userRefSelection + `
              }
            }
          }
        }`

// squashOptionSelection is what a rule asks of the squash of a merge request,
// the one field of the newest documents every edition serves.
const squashOptionSelection = `squashOption {
          option
        }`

// queryListBranchRulesEELatest is the Enterprise document GitLab 19.3 and
// later answer: the 18.8 one with who created a rule, its squash option, the
// custom role of a grant and the coverage an approval rule asks for.
const queryListBranchRulesEELatest = `
query($projectPath: ID!, $first: Int!, $after: String) {
  project(fullPath: $projectPath) {
    branchRules(first: $first, after: $after) {
      nodes {
        id
        name
        isDefault
        isProtected
        isGroupLevel
        matchingBranchesCount
        createdAt
        updatedAt
        ` + squashOptionSelection + `
        branchProtection {
          allowForcePush
          codeOwnerApprovalRequired
          modificationBlockedByPolicy
          protectedFromPushBySecurityPolicy
          warnModificationBlockedByPolicy
          warnProtectedFromPushBySecurityPolicy
          pushAccessLevels {
            nodes {
              ` + accessLevelRoleSelection + `
              ` + deployKeySelection + `
            }
          }
          mergeAccessLevels {
            nodes {
              ` + accessLevelRoleSelection + `
            }
          }
          unprotectAccessLevels {
            nodes {
              ` + accessLevelRoleSelection + `
            }
          }
        }
        approvalRules {
          nodes {
            id
            name
            approvalsRequired
            coverageMinimumThreshold
            type
            eligibleApprovers {
              nodes {
                ` + userRefSelection + `
              }
            }
          }
        }
        externalStatusChecks {
          nodes {
            id
            name
            externalUrl
            hmac
          }
        }
      }
      pageInfo {
        hasNextPage
        endCursor
      }
    }
  }
}
`

// queryListBranchRulesEE includes Enterprise-only fields (codeOwnerApprovalRequired,
// approvalRules, externalStatusChecks, the security-policy flags). A licensed
// instance is sent it once it has refused queryListBranchRulesEELatest, which
// is how GitLab 18.8 to 19.2 answers.
const queryListBranchRulesEE = `
query($projectPath: ID!, $first: Int!, $after: String) {
  project(fullPath: $projectPath) {
    branchRules(first: $first, after: $after) {
      nodes {
        id
        name
        isDefault
        isProtected
        matchingBranchesCount
        createdAt
        updatedAt
        branchProtection {
          allowForcePush
          codeOwnerApprovalRequired
          modificationBlockedByPolicy
          protectedFromPushBySecurityPolicy
          warnModificationBlockedByPolicy
          warnProtectedFromPushBySecurityPolicy
          ` + grantListsSelection + `
        }
        ` + approvalRulesSelection + `
        externalStatusChecks {
          nodes {
            id
            name
            externalUrl
            hmac
          }
        }
      }
      pageInfo {
        hasNextPage
        endCursor
      }
    }
  }
}
`

// queryListBranchRulesEEBase is the Enterprise document without the five
// fields GitLab added after 16.11: the four security-policy flags and a status
// check's hmac. A licensed instance is sent it only once it has refused
// queryListBranchRulesEE for naming a field it does not have.
const queryListBranchRulesEEBase = `
query($projectPath: ID!, $first: Int!, $after: String) {
  project(fullPath: $projectPath) {
    branchRules(first: $first, after: $after) {
      nodes {
        id
        name
        isDefault
        isProtected
        matchingBranchesCount
        createdAt
        updatedAt
        branchProtection {
          allowForcePush
          codeOwnerApprovalRequired
          ` + grantListsSelection + `
        }
        ` + approvalRulesSelection + `
        externalStatusChecks {
          nodes {
            id
            name
            externalUrl
          }
        }
      }
      pageInfo {
        hasNextPage
        endCursor
      }
    }
  }
}
`

// communityHead and communityTail are the two halves of both Community
// documents, which use only fields GitLab defines outside ee/.
const (
	communityHead = `
query($projectPath: ID!, $first: Int!, $after: String) {
  project(fullPath: $projectPath) {
    branchRules(first: $first, after: $after) {
      nodes {
        id
        name
        isDefault
        isProtected
        matchingBranchesCount
        createdAt
        updatedAt
        `
	communityTail = `
        branchProtection {
          allowForcePush
          pushAccessLevels {
            nodes {
              ` + accessLevelSelectionCE + `
              ` + deployKeySelection + `
            }
          }
          mergeAccessLevels {
            nodes {
              ` + accessLevelSelectionCE + `
            }
          }
        }
      }
      pageInfo {
        hasNextPage
        endCursor
      }
    }
  }
}
`
)

const (
	// queryListBranchRulesCELatest is the Community document GitLab 17.9 and
	// later answer, with a rule's squash option.
	queryListBranchRulesCELatest = communityHead + squashOptionSelection + communityTail

	// queryListBranchRulesCE is the one every release from 16.11 answers.
	queryListBranchRulesCE = communityHead + communityTail
)

// GraphQL response structs.
//
// Each document selects a shape of its own, so there is a node type per
// document rather than one node carrying fields an older or a Community
// document can never fill: a decoder declaring a field its document does not
// select holds a value that is always empty, which make check-graphql-shapes
// refuses. The same holds one level down, which is why a grant has a
// Community, an Enterprise and a newest Enterprise decoder too.

// gqlNodes is a connection read through its nodes alone: the lists a branch
// rule carries are short, and none of them is paged by this action. The nodes
// are pointers because the schema lets each be null, which GitLab answers for
// one it could not resolve.
type gqlNodes[T any] struct {
	Nodes []*T `json:"nodes"`
}

// gqlUserRef decodes a user reference: an AccessLevelUser, or an approval
// rule's eligible approver, which is a UserCore selected for the same fields.
type gqlUserRef struct {
	ID          string `json:"id"`
	Username    string `json:"username"`
	Name        string `json:"name"`
	PublicEmail string `json:"publicEmail"`
	AvatarURL   string `json:"avatarUrl"`
	WebURL      string `json:"webUrl"`
	WebPath     string `json:"webPath"`
}

// gqlAccessGroup decodes a group a grant names.
type gqlAccessGroup struct {
	ID        string `json:"id"`
	Name      string `json:"name"`
	WebURL    string `json:"webUrl"`
	AvatarURL string `json:"avatarUrl"`
}

// gqlDeployKey decodes the deploy key a push grant names.
type gqlDeployKey struct {
	ID        string     `json:"id"`
	Title     string     `json:"title"`
	ExpiresAt string     `json:"expiresAt"`
	User      gqlUserRef `json:"user"`
}

// gqlAccessLevelCE is a grant as every edition reports it.
type gqlAccessLevelCE struct {
	AccessLevel            int    `json:"accessLevel"`
	AccessLevelDescription string `json:"accessLevelDescription"`
}

// gqlPushAccessLevelCE is a Community push grant, which may name a deploy key.
type gqlPushAccessLevelCE struct {
	gqlAccessLevelCE
	DeployKey *gqlDeployKey `json:"deployKey"`
}

// gqlAccessLevel is a grant as the Enterprise document selects it.
type gqlAccessLevel struct {
	gqlAccessLevelCE
	User  *gqlUserRef     `json:"user"`
	Group *gqlAccessGroup `json:"group"`
}

// gqlPushAccessLevel is an Enterprise push grant.
type gqlPushAccessLevel struct {
	gqlAccessLevel
	DeployKey *gqlDeployKey `json:"deployKey"`
}

// gqlMemberRole decodes the custom role a grant is given to.
type gqlMemberRole struct {
	Name string `json:"name"`
}

// gqlRoleAccessLevel is a grant as the newest Enterprise document selects it.
type gqlRoleAccessLevel struct {
	gqlAccessLevel
	MemberRole *gqlMemberRole `json:"memberRole"`
}

// gqlRolePushAccessLevel is a push grant as the newest Enterprise document
// selects it.
type gqlRolePushAccessLevel struct {
	gqlRoleAccessLevel
	DeployKey *gqlDeployKey `json:"deployKey"`
}

// accessConverter and pushAccessConverter are what a protection decodes its
// grants as: the shape its document selects.
type accessConverter interface {
	access() Access
}

type pushAccessConverter interface {
	pushAccess() PushAccess
}

// gqlBranchProtectionCE is the protection every edition reports.
type gqlBranchProtectionCE struct {
	AllowForcePush    bool                            `json:"allowForcePush"`
	PushAccessLevels  *gqlNodes[gqlPushAccessLevelCE] `json:"pushAccessLevels"`
	MergeAccessLevels *gqlNodes[gqlAccessLevelCE]     `json:"mergeAccessLevels"`
}

// gqlBranchProtectionEEBase is the protection every Enterprise document
// selects, which every release from 16.11 serves, with its grants decoded as
// the document selects them.
type gqlBranchProtectionEEBase[P pushAccessConverter, A accessConverter] struct {
	AllowForcePush            bool         `json:"allowForcePush"`
	CodeOwnerApprovalRequired bool         `json:"codeOwnerApprovalRequired"`
	PushAccessLevels          *gqlNodes[P] `json:"pushAccessLevels"`
	MergeAccessLevels         *gqlNodes[A] `json:"mergeAccessLevels"`
	UnprotectAccessLevels     *gqlNodes[A] `json:"unprotectAccessLevels"`
}

// gqlBranchProtection is the protection the 18.8 Enterprise document and the
// newest one select: the base one with the security-policy flags.
type gqlBranchProtection[P pushAccessConverter, A accessConverter] struct {
	gqlBranchProtectionEEBase[P, A]
	ModificationBlockedByPolicy           bool `json:"modificationBlockedByPolicy"`
	ProtectedFromPushBySecurityPolicy     bool `json:"protectedFromPushBySecurityPolicy"`
	WarnModificationBlockedByPolicy       bool `json:"warnModificationBlockedByPolicy"`
	WarnProtectedFromPushBySecurityPolicy bool `json:"warnProtectedFromPushBySecurityPolicy"`
}

type gqlApprovalRule struct {
	ID                string                `json:"id"`
	Name              string                `json:"name"`
	ApprovalsRequired int                   `json:"approvalsRequired"`
	Type              *string               `json:"type"`
	EligibleApprovers *gqlNodes[gqlUserRef] `json:"eligibleApprovers"`
}

// gqlCoverageApprovalRule is an approval rule as the newest Enterprise
// document selects it, with the coverage a merge request must reach.
type gqlCoverageApprovalRule struct {
	gqlApprovalRule
	CoverageMinimumThreshold *float64 `json:"coverageMinimumThreshold"`
}

// gqlSquashOption is a rule's squash option: the project's own setting on the
// rule for all branches (Projects::AllBranchesRule#squash_option), an override
// of it on any other, and null for a rule that sets none.
type gqlSquashOption struct {
	Option string `json:"option"`
}

// gqlExternalStatusCheckBase is a status check as every Enterprise document
// selects it.
type gqlExternalStatusCheckBase struct {
	ID          string `json:"id"`
	Name        string `json:"name"`
	ExternalURL string `json:"externalUrl"`
}

// gqlExternalStatusCheck is a status check as the 18.8 Enterprise document
// selects it, with whether an HMAC secret signs its requests.
type gqlExternalStatusCheck struct {
	gqlExternalStatusCheckBase
	HMAC bool `json:"hmac"`
}

// gqlBranchRuleFields are the fields every document selects.
type gqlBranchRuleFields struct {
	ID                    string  `json:"id"`
	Name                  string  `json:"name"`
	IsDefault             bool    `json:"isDefault"`
	IsProtected           bool    `json:"isProtected"`
	MatchingBranchesCount int     `json:"matchingBranchesCount"`
	CreatedAt             *string `json:"createdAt"`
	UpdatedAt             *string `json:"updatedAt"`
}

// gqlBranchRuleNodeCE is a branch rule as the Community document selects it.
type gqlBranchRuleNodeCE struct {
	gqlBranchRuleFields
	BranchProtection *gqlBranchProtectionCE `json:"branchProtection"`
}

// gqlBranchRuleNodeCELatest is a branch rule as the newest Community document
// selects it.
type gqlBranchRuleNodeCELatest struct {
	gqlBranchRuleNodeCE
	SquashOption *gqlSquashOption `json:"squashOption"`
}

// gqlBranchRuleNodeEEBase is a branch rule as the base Enterprise document
// selects it.
type gqlBranchRuleNodeEEBase struct {
	gqlBranchRuleFields
	BranchProtection     *gqlBranchProtectionEEBase[gqlPushAccessLevel, gqlAccessLevel] `json:"branchProtection"`
	ApprovalRules        *gqlNodes[gqlApprovalRule]                                     `json:"approvalRules"`
	ExternalStatusChecks *gqlNodes[gqlExternalStatusCheckBase]                          `json:"externalStatusChecks"`
}

// gqlBranchRuleNode is a branch rule as the 18.8 Enterprise document selects
// it.
type gqlBranchRuleNode struct {
	gqlBranchRuleFields
	BranchProtection     *gqlBranchProtection[gqlPushAccessLevel, gqlAccessLevel] `json:"branchProtection"`
	ApprovalRules        *gqlNodes[gqlApprovalRule]                               `json:"approvalRules"`
	ExternalStatusChecks *gqlNodes[gqlExternalStatusCheck]                        `json:"externalStatusChecks"`
}

// gqlBranchRuleNodeEELatest is a branch rule as the newest Enterprise document
// selects it.
type gqlBranchRuleNodeEELatest struct {
	gqlBranchRuleFields
	IsGroupLevel         bool                                                             `json:"isGroupLevel"`
	SquashOption         *gqlSquashOption                                                 `json:"squashOption"`
	BranchProtection     *gqlBranchProtection[gqlRolePushAccessLevel, gqlRoleAccessLevel] `json:"branchProtection"`
	ApprovalRules        *gqlNodes[gqlCoverageApprovalRule]                               `json:"approvalRules"`
	ExternalStatusChecks *gqlNodes[gqlExternalStatusCheck]                                `json:"externalStatusChecks"`
}

// branchRuleConverter is what the list decodes a node as: either edition's
// shape, each knowing how to become the one output item. It is named for the
// role it fills rather than for the shape it admits, which is the convention
// the rest of this repository follows for an interface with one method
// (promptAdder, errorReporter, credentialCaller); the previous spelling named
// the shape, and a reader met a constraint whose name did not say what the
// generic code was going to do with it.
type branchRuleConverter interface {
	item() BranchRuleItem
}

// convertNodes converts the nodes of a connection, leaving out a null one,
// which would read as a grant or a rule of empty values, and returns how many
// it left out: without them a rule reads as one that lets nobody push, or that
// asks for no approval, and GitLab did not say so. A list that is null itself
// counts as one left out. It answers nil for a connection GitLab sent as null.
// An empty connection converts to an empty list, which every list field of the
// output omits just as it omits nil.
func convertNodes[T, R any](connection *gqlNodes[T], convert func(T) R) (items []R, nulled int) {
	if connection == nil {
		return nil, 0
	}
	items, _ = toolutil.NodesAnswered(connection.Nodes, convert)
	return items, toolutil.HiddenNodes(connection.Nodes)
}

// convertRules converts the approval rules or the status checks of a rule as
// [convertNodes] does, and reports whether GitLab hid them all, by answering
// the connection or the list in it as null. The card then says that they are
// not shown, so the list is not counted among the entries left out as well.
func convertRules[T, R any](connection *gqlNodes[T], convert func(T) R) (items []R, nulled int, hidden bool) {
	if connection == nil || connection.Nodes == nil {
		return nil, 0, true
	}
	items, nulled = convertNodes(connection, convert)
	return items, nulled, false
}

// nulledEntries counts every entry inside the rule GitLab answered null.
func (r BranchRuleItem) nulledEntries() int {
	nulled := r.approvalRulesNulled + r.statusChecksNulled
	if p := r.BranchProtection; p != nil {
		nulled += p.pushNulled + p.mergeNulled + p.unprotectNulled
	}
	for _, rule := range r.ApprovalRules {
		nulled += rule.approversNulled
	}
	return nulled
}

// nulledEntries counts the entries inside the rules GitLab answered null.
func nulledEntries(rules []BranchRuleItem) int {
	nulled := 0
	for _, rule := range rules {
		nulled += rule.nulledEntries()
	}
	return nulled
}

// userRef converts a decoded user reference.
func (u gqlUserRef) userRef() UserRef {
	return UserRef(u)
}

// approver converts an eligible approver. It is a UserCore, whose id GitLab
// sends as a global ID (gid://gitlab/User/21) where an access level's user
// carries the bare numeric id, so it is read back to that number and the same
// user is published with the same id wherever a branch rule names it. An id
// that is not a user global ID is published as GitLab sent it rather than
// dropped.
func (u gqlUserRef) approver() UserRef {
	ref := u.userRef()
	if _, id, err := toolutil.ParseGID(u.ID); err == nil {
		ref.ID = strconv.FormatInt(id, 10)
	}
	return ref
}

// access converts a grant as every edition reports it.
func (a gqlAccessLevelCE) access() Access {
	return Access{
		AccessLevel:            a.AccessLevel,
		AccessLevelDescription: a.AccessLevelDescription,
	}
}

// deployKey converts the deploy key a push grant names, or nil for one that
// names none.
func deployKey(key *gqlDeployKey) *AccessDeployKey {
	if key == nil {
		return nil
	}
	return &AccessDeployKey{
		ID:        key.ID,
		Title:     key.Title,
		ExpiresAt: key.ExpiresAt,
		User:      key.User.userRef(),
	}
}

// pushAccess converts a Community push grant.
func (a gqlPushAccessLevelCE) pushAccess() PushAccess {
	return PushAccess{Access: a.access(), DeployKey: deployKey(a.DeployKey)}
}

// access converts an Enterprise grant with the user or group it names.
func (a gqlAccessLevel) access() Access {
	out := a.gqlAccessLevelCE.access()
	if a.User != nil {
		user := a.User.userRef()
		out.User = &user
	}
	if a.Group != nil {
		group := AccessGroup(*a.Group)
		out.Group = &group
	}
	return out
}

// pushAccess converts an Enterprise push grant.
func (a gqlPushAccessLevel) pushAccess() PushAccess {
	return PushAccess{Access: a.access(), DeployKey: deployKey(a.DeployKey)}
}

// access converts a grant with the custom role it is given to.
func (a gqlRoleAccessLevel) access() Access {
	out := a.gqlAccessLevel.access()
	if a.MemberRole != nil {
		out.MemberRole = a.MemberRole.Name
	}
	return out
}

// pushAccess converts a push grant with the custom role it is given to.
func (a gqlRolePushAccessLevel) pushAccess() PushAccess {
	return PushAccess{Access: a.access(), DeployKey: deployKey(a.DeployKey)}
}

// protection converts the protection every edition reports.
func (p gqlBranchProtectionCE) protection() *BranchProtection {
	out := &BranchProtection{AllowForcePush: p.AllowForcePush}
	out.PushAccessLevels, out.pushNulled = convertNodes(p.PushAccessLevels, gqlPushAccessLevelCE.pushAccess)
	out.MergeAccessLevels, out.mergeNulled = convertNodes(p.MergeAccessLevels, gqlAccessLevelCE.access)
	return out
}

// protection converts the protection every Enterprise document selects.
func (p gqlBranchProtectionEEBase[P, A]) protection() *BranchProtection {
	out := &BranchProtection{
		AllowForcePush:            p.AllowForcePush,
		CodeOwnerApprovalRequired: new(p.CodeOwnerApprovalRequired),
	}
	out.PushAccessLevels, out.pushNulled = convertNodes(p.PushAccessLevels, P.pushAccess)
	out.MergeAccessLevels, out.mergeNulled = convertNodes(p.MergeAccessLevels, A.access)
	out.UnprotectAccessLevels, out.unprotectNulled = convertNodes(p.UnprotectAccessLevels, A.access)
	return out
}

// protection converts the protection the 18.8 Enterprise document and the
// newest one select, with its security-policy flags.
func (p gqlBranchProtection[P, A]) protection() *BranchProtection {
	out := p.gqlBranchProtectionEEBase.protection()
	out.ModificationBlockedByPolicy = new(p.ModificationBlockedByPolicy)
	out.ProtectedFromPushBySecurityPolicy = new(p.ProtectedFromPushBySecurityPolicy)
	out.WarnModificationBlockedByPolicy = new(p.WarnModificationBlockedByPolicy)
	out.WarnProtectedFromPushBySecurityPolicy = new(p.WarnProtectedFromPushBySecurityPolicy)
	return out
}

// approvalRule converts an approval rule with its eligible approvers.
func (ar gqlApprovalRule) approvalRule() ApprovalRule {
	rule := ApprovalRule{
		ID:                ar.ID,
		Name:              ar.Name,
		ApprovalsRequired: ar.ApprovalsRequired,
	}
	rule.EligibleApprovers, rule.approversNulled = convertNodes(ar.EligibleApprovers, gqlUserRef.approver)
	if ar.Type != nil {
		rule.Type = *ar.Type
	}
	return rule
}

// approvalRule converts an approval rule with the coverage it asks for.
func (ar gqlCoverageApprovalRule) approvalRule() ApprovalRule {
	rule := ar.gqlApprovalRule.approvalRule()
	rule.CoverageMinimumThreshold = ar.CoverageMinimumThreshold
	return rule
}

// squashOption reads a rule's squash option, empty for a rule that sets none.
func (s *gqlSquashOption) squashOption() string {
	if s == nil {
		return ""
	}
	return s.Option
}

// statusCheck converts an external status check as every Enterprise document
// selects it.
func (esc gqlExternalStatusCheckBase) statusCheck() ExternalStatusCheck {
	return ExternalStatusCheck{ID: esc.ID, Name: esc.Name, ExternalURL: esc.ExternalURL}
}

// statusCheck converts an external status check with its HMAC flag.
func (esc gqlExternalStatusCheck) statusCheck() ExternalStatusCheck {
	check := esc.gqlExternalStatusCheckBase.statusCheck()
	check.HMAC = new(esc.HMAC)
	return check
}

// item converts the fields both editions select into a [BranchRuleItem],
// extracting the timestamps.
func (n gqlBranchRuleFields) item() BranchRuleItem {
	item := BranchRuleItem{
		ID:                    n.ID,
		Name:                  n.Name,
		IsDefault:             n.IsDefault,
		IsProtected:           n.IsProtected,
		MatchingBranchesCount: n.MatchingBranchesCount,
	}
	if n.CreatedAt != nil {
		item.CreatedAt = *n.CreatedAt
	}
	if n.UpdatedAt != nil {
		item.UpdatedAt = *n.UpdatedAt
	}
	return item
}

// item converts a Community node into a [BranchRuleItem].
func (n gqlBranchRuleNodeCE) item() BranchRuleItem {
	item := n.gqlBranchRuleFields.item()
	if n.BranchProtection != nil {
		item.BranchProtection = n.BranchProtection.protection()
	}
	return item
}

// item converts a node of the newest Community document into a
// [BranchRuleItem], with its squash option.
func (n gqlBranchRuleNodeCELatest) item() BranchRuleItem {
	item := n.gqlBranchRuleNodeCE.item()
	item.SquashOption = n.SquashOption.squashOption()
	return item
}

// item converts a node of the newest Enterprise document into a
// [BranchRuleItem].
func (n gqlBranchRuleNodeEELatest) item() BranchRuleItem {
	item := n.gqlBranchRuleFields.item()
	item.IsGroupLevel = new(n.IsGroupLevel)
	item.SquashOption = n.SquashOption.squashOption()
	if n.BranchProtection != nil {
		item.BranchProtection = n.BranchProtection.protection()
	}
	item.ApprovalRules, item.approvalRulesNulled, item.approvalRulesHidden = convertRules(n.ApprovalRules, gqlCoverageApprovalRule.approvalRule)
	item.ExternalStatusChecks, item.statusChecksNulled, item.statusChecksHidden = convertRules(n.ExternalStatusChecks, gqlExternalStatusCheck.statusCheck)
	return item
}

// item converts a node of the base Enterprise document into a
// [BranchRuleItem], with its approval rules and external status checks.
func (n gqlBranchRuleNodeEEBase) item() BranchRuleItem {
	item := n.gqlBranchRuleFields.item()
	if n.BranchProtection != nil {
		item.BranchProtection = n.BranchProtection.protection()
	}
	item.ApprovalRules, item.approvalRulesNulled, item.approvalRulesHidden = convertRules(n.ApprovalRules, gqlApprovalRule.approvalRule)
	item.ExternalStatusChecks, item.statusChecksNulled, item.statusChecksHidden = convertRules(n.ExternalStatusChecks, gqlExternalStatusCheckBase.statusCheck)
	return item
}

// item converts a node of the 18.8 Enterprise document into a
// [BranchRuleItem], with its approval rules and external status checks.
func (n gqlBranchRuleNode) item() BranchRuleItem {
	item := n.gqlBranchRuleFields.item()
	if n.BranchProtection != nil {
		item.BranchProtection = n.BranchProtection.protection()
	}
	item.ApprovalRules, item.approvalRulesNulled, item.approvalRulesHidden = convertRules(n.ApprovalRules, gqlApprovalRule.approvalRule)
	item.ExternalStatusChecks, item.statusChecksNulled, item.statusChecksHidden = convertRules(n.ExternalStatusChecks, gqlExternalStatusCheck.statusCheck)
	return item
}

// List.

// ListInput is the input for listing branch rules.
type ListInput struct {
	ProjectPath string `json:"project_path" jsonschema:"Project full path (e.g. my-group/my-project),required"`
	toolutil.GraphQLPaginationInput
}

// ListOutput is the output for listing branch rules.
//
// Pagination is forward-only because Project.branchRules is: it accepts first
// and after alone, and reports neither a previous page nor a start cursor.
type ListOutput struct {
	toolutil.HintableOutput
	Rules      []BranchRuleItem                        `json:"rules"`
	Pagination toolutil.GraphQLForwardPaginationOutput `json:"pagination"`

	// partial is GitLab's account of a page it answered in part, empty for a
	// page answered whole, and the formatter's to name.
	partial string
}

// List retrieves branch rules for a project via the GitLab GraphQL API.
// It selects the EE query (with approval rules, external status checks, and
// code owner approval) when the client is configured for Enterprise, otherwise
// it uses the CE-compatible query that omits EE-only fields.
//
// An instance is sent the newest document of its edition first, and the next
// one when it refuses a field that one names
// ([toolutil.ErrGraphQLFieldNotServed]): that is how an older release answers,
// and it answers before running anything, so a retry repeats no work GitLab
// did. Holding every instance to the oldest document instead would leave what
// newer releases serve unread on them, and holding it to the newest alone would
// refuse the whole listing, grants included, on an older one. A refusal of any
// other kind is reported as it is.
func List(ctx context.Context, client *gitlabclient.Client, input ListInput) (ListOutput, error) {
	if input.ProjectPath == "" {
		return ListOutput{}, errors.New("list_branch_rules: project_path is required")
	}

	if !client.IsEnterprise() {
		out, err := listWith[gqlBranchRuleNodeCELatest](ctx, client, queryListBranchRulesCELatest, input)
		if errors.Is(err, toolutil.ErrGraphQLFieldNotServed) {
			return listWith[gqlBranchRuleNodeCE](ctx, client, queryListBranchRulesCE, input)
		}
		return out, err
	}
	out, err := listWith[gqlBranchRuleNodeEELatest](ctx, client, queryListBranchRulesEELatest, input)
	if errors.Is(err, toolutil.ErrGraphQLFieldNotServed) {
		out, err = listWith[gqlBranchRuleNode](ctx, client, queryListBranchRulesEE, input)
	}
	if errors.Is(err, toolutil.ErrGraphQLFieldNotServed) {
		return listWith[gqlBranchRuleNodeEEBase](ctx, client, queryListBranchRulesEEBase, input)
	}
	return out, err
}

// listWith runs one branch rules document against the variables the input
// resolves to, decoding each node as N, the shape that document selects.
//
// The document is a parameter rather than picked here so that a test can hand
// it one declaring too little and prove the pagination guard refuses it. The
// alternative, a package-level variable a test reassigns, would put a document
// under a parallel neighbor's feet, and the race detector would report it as a
// data race rather than as this guard.
//
// Building the variables here rather than in the caller is what keeps the check
// honest: the pair is checked against the document this call will actually
// send, not against the one a tier decision happened to pick first.
func listWith[N branchRuleConverter](ctx context.Context, client *gitlabclient.Client, query string, input ListInput) (ListOutput, error) {
	vars, err := input.Variables(query)
	if err != nil {
		return ListOutput{}, fmt.Errorf("list_branch_rules: %w", err)
	}
	vars["projectPath"] = input.ProjectPath

	return doGraphQLList[N](ctx, client, query, vars, input.ProjectPath)
}

// gqlBranchRulesConnection holds the paginated list of branch rule nodes.
//
// Pagination is the forward half alone, because every document selects that
// half alone: Project.branchRules accepts first and after and nothing else.
type gqlBranchRulesConnection[N branchRuleConverter] struct {
	Nodes    []*N                               `json:"nodes"`
	PageInfo toolutil.GraphQLRawForwardPageInfo `json:"pageInfo"`
}

// gqlProjectBranchRules wraps the branch rules connection inside a project.
type gqlProjectBranchRules[N branchRuleConverter] struct {
	BranchRules gqlBranchRulesConnection[N] `json:"branchRules"`
}

// gqlResponse is the GraphQL response envelope for branch rules, with each
// node decoded as N.
type gqlResponse[N branchRuleConverter] struct {
	Data struct {
		Project *gqlProjectBranchRules[N] `json:"project"`
	} `json:"data"`
	Errors []toolutil.GraphQLError `json:"errors"`
}

// doGraphQLList executes a branch rules GraphQL query and returns the output.
func doGraphQLList[N branchRuleConverter](ctx context.Context, client *gitlabclient.Client, query string, vars map[string]any, projectPath string) (ListOutput, error) {
	var resp gqlResponse[N]

	_, err := client.GL().GraphQL.Do(gl.GraphQLQuery{
		Query:     query,
		Variables: vars,
	}, &resp, gl.WithContext(ctx))
	if err != nil {
		return ListOutput{}, toolutil.WrapErrWithHint("list_branch_rules", err, "verify the project fullPath is correct and your token has read_api scope")
	}

	// GitLab answers a rejected document with HTTP 200 and a top-level errors
	// array, which client-go does not turn into an error, so a query the
	// instance refused would otherwise be reported as a missing project.
	if resp.Data.Project == nil {
		if graphQLErr := toolutil.GraphQLTopLevelError("list_branch_rules", resp.Errors); graphQLErr != nil {
			return ListOutput{}, graphQLErr
		}
		return ListOutput{}, fmt.Errorf("list_branch_rules: project %q not found", projectPath)
	}

	// A list GitLab answered null, read as a page, would say that the project
	// protects nothing.
	if resp.Data.Project.BranchRules.Nodes == nil {
		return ListOutput{}, toolutil.GraphQLNullList("list_branch_rules", "the project's branch rules", resp.Errors)
	}
	items, nulled := toolutil.NodesAnswered(resp.Data.Project.BranchRules.Nodes, N.item)
	partial, err := toolutil.GraphQLPartialPage("list_branch_rules", resp.Errors, len(items), nulled)
	if err != nil {
		return ListOutput{}, err
	}
	partial = toolutil.GraphQLNestedNulls("list_branch_rules", resp.Errors, partial,
		"the grants, approval rules, approvers and status checks of the rules it lists", nulledEntries(items))

	return ListOutput{
		Rules:      items,
		Pagination: toolutil.ForwardPageInfoToOutput(resp.Data.Project.BranchRules.PageInfo),
		partial:    partial,
	}, nil
}
