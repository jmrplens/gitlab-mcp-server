// Copyright (c) 2026 José M. Requena Plens
// SPDX-License-Identifier: MIT

// streaming_guard.go decides when an update of a streaming destination
// changes where the audit trail goes or the secrets sent with it, and asks
// before it does. It is the rule of the webhook edits
// ([toolutil.ConfirmHookDeliveryChange]) over what a destination has.

package auditevents

import (
	"context"
	"strconv"

	"github.com/jmrplens/gitlab-mcp-server/v3/internal/i18n"
	"github.com/jmrplens/gitlab-mcp-server/v3/internal/toolutil"
)

// streamChange is an update beside the destination it changes.
type streamChange struct {
	from    storedStream
	to      storedStream
	headers headerEdit
	secret  bool
}

// describe names what the update changes of where the events go and of the
// secrets sent with them, and nothing for an update that changes neither: a
// name, turning the destination off or on, a header it did not have, or a
// value sent again as it is.
//
// An address is shown as its origin alone, since its path and query are where
// a receiver keeps a token, and a header by its name. Every value is fenced,
// since the call wrote it or whoever configured the destination did.
func (c streamChange) describe() []i18n.Message {
	var changes []i18n.Message
	if c.from.category != c.to.category {
		changes = append(changes, i18n.New(i18n.ConfirmAuditStreamCategory,
			i18n.S("current", toolutil.EscapeConsentValue(c.from.category)), i18n.S("category", toolutil.EscapeConsentValue(c.to.category))))
	}
	for _, setting := range streamSettings {
		from, to := *setting.stored(&c.from.config), *setting.stored(&c.to.config)
		if to == "" || from == to {
			continue
		}
		changes = append(changes, settingChange(setting.name, from, to))
	}
	if c.secret {
		changes = append(changes, i18n.New(i18n.ConfirmAuditStreamSecret))
	}
	for _, name := range c.headers.replaced {
		changes = append(changes, i18n.New(i18n.ConfirmAuditStreamHeader, i18n.S("key", toolutil.EscapeConsentValue(name))))
	}
	for _, name := range c.headers.removed {
		changes = append(changes, i18n.New(i18n.ConfirmAuditStreamHeaderRemoved, i18n.S("key", toolutil.EscapeConsentValue(name))))
	}
	return changes
}

// settingChange names one setting an update changes, from what the
// destination has, empty for one it does not, to what the call sends.
func settingChange(name, from, to string) i18n.Message {
	if name == "url" {
		return urlChange(from, to)
	}
	if from == "" {
		return i18n.New(i18n.ConfirmAuditStreamSettingNew, i18n.S("field", name), i18n.S("value", toolutil.EscapeConsentValue(to)))
	}
	return i18n.New(i18n.ConfirmAuditStreamSetting,
		i18n.S("field", name), i18n.S("current", toolutil.EscapeConsentValue(from)), i18n.S("value", toolutil.EscapeConsentValue(to)))
}

// urlChange names the address an update points a destination at. Two
// addresses on one host read the same once reduced to their origin, so for
// those it says that the host stays and the path or the query changes.
func urlChange(from, to string) i18n.Message {
	if from == "" {
		return i18n.New(i18n.ConfirmAuditStreamURLNew, i18n.S("url", toolutil.ConsentURLOrigin(to)))
	}
	if origin, same := toolutil.SameURLOrigin(to, from); same {
		return i18n.New(i18n.ConfirmAuditStreamURLSameHost, i18n.S("url", toolutil.EscapeConsentValue(origin)))
	}
	return i18n.New(i18n.ConfirmAuditStreamURL, i18n.S("url", toolutil.ConsentURLOrigin(to)), i18n.S("current", toolutil.ConsentURLOrigin(from)))
}

// confirmStreamChange asks the caller to confirm an update that changes where
// a destination delivers or a secret it sends, and returns nil when the
// update may proceed. With no change it asks nothing.
//
// Updating a destination is not destructive by itself, for the reason editing
// a webhook is not: a prompt in front of a new name, or in front of turning a
// destination off, is one in front of stopping a hostile one. Sending the
// audit trail to another address hands it to whoever the call names, which is
// what adding a destination does, and the secret it replaces is shown by no
// answer of this server. GitLab writes the settings before and after the
// update to its audit events, header values included, so the question says so
// of a header rather than that its value is gone.
func confirmStreamChange(ctx context.Context, op string, target i18n.Message, gid string, changes []i18n.Message) error {
	if len(changes) == 0 {
		return nil
	}
	question := i18n.New(i18n.ConfirmAuditStream,
		i18n.S("destination", strconv.FormatInt(gidNumber(gid), 10)), i18n.M("target", target), i18n.L("changes", changes...))
	return toolutil.ConfirmGuardedCall(ctx, op, toolutil.AuditStreamConfirmID, question,
		"the user declined changing where the destination delivers or the secrets it sends; send only name or active, or leave the destination as it is")
}
