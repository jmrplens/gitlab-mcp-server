// Copyright (c) 2026 José M. Requena Plens
// SPDX-License-Identifier: MIT

//go:build e2e

// usergpgkeys_test.go covers GPG keys: the run user's own, from add to
// delete with the read by ID and the listing between; and another user's,
// which an administrator adds, reads, lists and removes. Every key is
// generated fresh by the fixture library, which is what lets the scenarios
// run on every surface and on any instance: GitLab refuses a fingerprint
// any account already holds, and the suite this replaces embedded two fixed
// keys and could add each once.

package common

import (
	"context"
	"net/http"
	"testing"

	gl "gitlab.com/gitlab-org/api/client-go/v3"

	"github.com/jmrplens/gitlab-mcp-server/v3/internal/tools/usergpgkeys"
	"github.com/jmrplens/gitlab-mcp-server/v3/internal/toolutil"
	"github.com/jmrplens/gitlab-mcp-server/v3/test/e2e/internal/fixture"
	"github.com/jmrplens/gitlab-mcp-server/v3/test/e2e/internal/harness"
)

// TestUserGPGKeys_OwnAccount_AddGetListDelete adds a key to the run user on
// every surface, reads it by ID, finds it in the listing, deletes it and
// checks the listing no longer holds it.
//
// Replaces: TestIndividual_UserGPGKeys
func TestUserGPGKeys_OwnAccount_AddGetListDelete(t *testing.T) {
	e := harness.New(t)

	harness.EachSurface(e, func(e *harness.Env, surface harness.Surface) {
		s := e.On(surface)

		added := harness.Do[usergpgkeys.Output](s, actionUserAddGPGKey, map[string]any{"key": newGPGPublicKey(e, "own-"+string(surface))})
		if added.ID == 0 || added.Key == "" {
			e.T.Fatalf("add_gpg_key answered %+v, want a key with an ID", added)
		}
		e.Defer("gpg key", func(ctx context.Context) error {
			_, err := e.Client().GL().Users.DeleteGPGKey(added.ID, gl.WithContext(ctx))
			if err != nil && !fixture.IsStatus(err, http.StatusNotFound) {
				return err
			}
			return nil
		})

		got := harness.Do[usergpgkeys.Output](s, actionUserGetGPGKey, map[string]any{"key_id": added.ID})
		if got.ID != added.ID {
			e.T.Errorf("get_gpg_key answered key %d, want %d", got.ID, added.ID)
		}

		listed := harness.Do[usergpgkeys.ListOutput](s, actionUserGPGKeys, nil)
		if !containsID(gpgKeyIDs(listed.Keys), added.ID) {
			e.T.Errorf("the run user's GPG keys do not hold the added key %d: %+v", added.ID, listed.Keys)
		}

		// A second key makes the listing two pages long at one key per page.
		// No other scenario adds to or removes from the run user's keys,
		// which is what lets the two pages be held to holding different ones.
		addOwnGPGKey(e, newGPGPublicKey(e, "page-"+string(surface)))
		assertPagesOneAtATime(e, s, actionUserGPGKeys, nil, func(out usergpgkeys.ListOutput) ([]string, toolutil.PaginationOutput) {
			return idKeys(gpgKeyIDs(out.Keys)), out.Pagination
		})

		deleted := harness.Do[usergpgkeys.DeleteOutput](s, actionUserDeleteGPGKey, map[string]any{"key_id": added.ID})
		if !deleted.Deleted || deleted.KeyID != added.ID {
			e.T.Errorf("delete_gpg_key answered %+v, want deleted=true for key %d", deleted, added.ID)
		}
		after := harness.Do[usergpgkeys.ListOutput](s, actionUserGPGKeys, nil)
		if containsID(gpgKeyIDs(after.Keys), added.ID) {
			e.T.Errorf("GPG key %d is still listed after its delete", added.ID)
		}
	})
}

// TestUserGPGKeys_ForUser_AddGetListDelete gives one fixture user a key per
// surface, as an administrator: adds it, reads it by ID, finds it in the
// user's listing, deletes it and checks the listing no longer holds it.
//
// Replaces: TestIndividual_UserGPGKeysForUser, TestMeta_UserAdmin
func TestUserGPGKeys_ForUser_AddGetListDelete(t *testing.T) {
	e := harness.New(t, harness.Needs(harness.NeedAdmin))

	harness.SurfacesWith(e, func(e *harness.Env) fixture.User {
		return fixture.NewUser(e, "gpguser")
	}, func(e *harness.Env, surface harness.Surface, user fixture.User) {
		s := e.On(surface)
		owner := map[string]any{"user_id": user.ID}

		added := harness.Do[usergpgkeys.Output](s, actionUserAddGPGKeyForUser, withParams(owner, map[string]any{"key": newGPGPublicKey(e, user.Username)}))
		if added.ID == 0 || added.Key == "" {
			e.T.Fatalf("add_gpg_key_for_user answered %+v, want a key with an ID", added)
		}
		key := withParams(owner, map[string]any{"key_id": added.ID})

		got := harness.Do[usergpgkeys.Output](s, actionUserGetGPGKeyForUser, key)
		if got.ID != added.ID {
			e.T.Errorf("get_gpg_key_for_user answered key %d, want %d", got.ID, added.ID)
		}

		listed := harness.Do[usergpgkeys.ListOutput](s, actionUserGPGKeysForUser, owner)
		if !containsID(gpgKeyIDs(listed.Keys), added.ID) {
			e.T.Errorf("the GPG keys of user %d do not hold the added key %d: %+v", user.ID, added.ID, listed.Keys)
		}

		deleted := harness.Do[usergpgkeys.DeleteOutput](s, actionUserDeleteGPGKeyForUser, key)
		if !deleted.Deleted || deleted.KeyID != added.ID {
			e.T.Errorf("delete_gpg_key_for_user answered %+v, want deleted=true for key %d", deleted, added.ID)
		}
		after := harness.Do[usergpgkeys.ListOutput](s, actionUserGPGKeysForUser, owner)
		if containsID(gpgKeyIDs(after.Keys), added.ID) {
			e.T.Errorf("GPG key %d of user %d is still listed after its delete", added.ID, user.ID)
		}
	})
}

// TestUserGPGKeys_ForUser_PagesOneKeyAtATime gives one fixture user two
// GPG keys and pages through the user's keys one at a time on every surface.
// The fixture user owns the whole list, so nothing another scenario does can
// move a key between the two pages.
func TestUserGPGKeys_ForUser_PagesOneKeyAtATime(t *testing.T) {
	e := harness.New(t, harness.Needs(harness.NeedAdmin))

	harness.SurfacesWith(e, func(e *harness.Env) fixture.User {
		user := fixture.NewUser(e, "gpgpage")
		// sequential: the fixture the scenario pages, one key after the other
		for _, owner := range []string{user.Username + "-a", user.Username + "-b"} {
			if _, _, err := e.Client().GL().Users.AddGPGKeyForUser(user.ID, &gl.AddGPGKeyOptions{
				Key: new(newGPGPublicKey(e, owner)),
			}, gl.WithContext(e.Ctx)); err != nil {
				e.T.Fatalf("adding a GPG key to user %d: %v", user.ID, err)
			}
		}
		return user
	}, func(e *harness.Env, surface harness.Surface, user fixture.User) {
		assertPagesOneAtATime(e, e.On(surface), actionUserGPGKeysForUser, map[string]any{"user_id": user.ID},
			func(out usergpgkeys.ListOutput) ([]string, toolutil.PaginationOutput) {
				return idKeys(gpgKeyIDs(out.Keys)), out.Pagination
			})
	})
}

// TestUserGPGKeys_OwnAccount_Revoke adds a key to the run user on every
// surface through client-go, revokes it with the action and checks the key
// is gone, since GitLab removes a key once it has unverified the signatures
// it made.
func TestUserGPGKeys_OwnAccount_Revoke(t *testing.T) {
	e := harness.New(t)

	harness.EachSurface(e, func(e *harness.Env, surface harness.Surface) {
		s := e.On(surface)
		added, _, err := e.Client().GL().Users.AddGPGKey(&gl.AddGPGKeyOptions{Key: new(newGPGPublicKey(e, "revoke-"+string(surface)))}, gl.WithContext(e.Ctx))
		if err != nil {
			e.T.Fatalf("adding a GPG key to the run user: %v", err)
		}
		e.Defer("gpg key", func(ctx context.Context) error {
			_, deleteErr := e.Client().GL().Users.DeleteGPGKey(added.ID, gl.WithContext(ctx))
			if deleteErr != nil && !fixture.IsStatus(deleteErr, http.StatusNotFound) {
				return deleteErr
			}
			return nil
		})

		revoked := harness.Do[usergpgkeys.RevokeOutput](s, actionUserRevokeGPGKey, map[string]any{"key_id": added.ID})
		if !revoked.Revoked || revoked.KeyID != added.ID {
			e.T.Errorf("revoke_gpg_key answered %+v, want key %d revoked", revoked, added.ID)
		}
		after := harness.Do[usergpgkeys.ListOutput](s, actionUserGPGKeys, nil)
		if containsID(gpgKeyIDs(after.Keys), added.ID) {
			e.T.Errorf("GPG key %d is still listed after its revoke", added.ID)
		}
		harness.ExpectToolError(s, actionUserRevokeGPGKey, map[string]any{"key_id": added.ID}, "user.gpg_keys")
	})
}

// TestUserGPGKeys_ForUser_Revoke gives one fixture user a key per surface, as
// an administrator, revokes it with the action and checks the user's listing
// no longer holds it.
func TestUserGPGKeys_ForUser_Revoke(t *testing.T) {
	e := harness.New(t, harness.Needs(harness.NeedAdmin))

	harness.SurfacesWith(e, func(e *harness.Env) fixture.User {
		return fixture.NewUser(e, "gpgrevoke")
	}, func(e *harness.Env, surface harness.Surface, user fixture.User) {
		s := e.On(surface)
		added, _, err := e.Client().GL().Users.AddGPGKeyForUser(user.ID, &gl.AddGPGKeyOptions{
			Key: new(newGPGPublicKey(e, user.Username+"-"+string(surface))),
		}, gl.WithContext(e.Ctx))
		if err != nil {
			e.T.Fatalf("adding a GPG key to user %d: %v", user.ID, err)
		}

		revoked := harness.Do[usergpgkeys.RevokeOutput](s, actionUserRevokeGPGKeyForUser, map[string]any{"user_id": user.ID, "key_id": added.ID})
		if !revoked.Revoked || revoked.KeyID != added.ID || revoked.UserID != user.ID {
			e.T.Errorf("revoke_gpg_key_for_user answered %+v, want key %d of user %d revoked", revoked, added.ID, user.ID)
		}
		after := harness.Do[usergpgkeys.ListOutput](s, actionUserGPGKeysForUser, map[string]any{"user_id": user.ID})
		if containsID(gpgKeyIDs(after.Keys), added.ID) {
			e.T.Errorf("GPG key %d of user %d is still listed after its revoke", added.ID, user.ID)
		}
	})
}

// addOwnGPGKey adds a key to the run user through client-go and registers
// its removal at the end of the scenario.
func addOwnGPGKey(e *harness.Env, key string) {
	e.T.Helper()
	added, _, err := e.Client().GL().Users.AddGPGKey(&gl.AddGPGKeyOptions{Key: new(key)}, gl.WithContext(e.Ctx))
	if err != nil {
		e.T.Fatalf("adding a GPG key to the run user: %v", err)
	}
	e.Defer("gpg key", func(ctx context.Context) error {
		_, deleteErr := e.Client().GL().Users.DeleteGPGKey(added.ID, gl.WithContext(ctx))
		if deleteErr != nil && !fixture.IsStatus(deleteErr, http.StatusNotFound) {
			return deleteErr
		}
		return nil
	})
}

// maxGPGOwnerBytes is the longest owner newGPGPublicKey names: the fixture's
// user id spends 38 bytes around two copies of it, so 60 keeps the user id at
// 158 bytes, within the 160 GitLab 19.6 accepts.
const maxGPGOwnerBytes = 60

// newGPGPublicKey generates an armored public key naming its owner, failing
// the test if the generator did.
func newGPGPublicKey(e *harness.Env, owner string) string {
	e.T.Helper()

	// GitLab 19.6 refuses a key whose user id is longer than 160 bytes, and
	// the fixture's user id names its owner twice: a fixture username is
	// long enough to pass that, so the owner is cut to what keeps the user id
	// within it.
	if len(owner) > maxGPGOwnerBytes {
		owner = owner[:maxGPGOwnerBytes]
	}
	key, err := fixture.GPGPublicKey(owner)
	if err != nil {
		e.T.Fatal(err)
	}
	return key
}

// gpgKeyIDs collects the IDs of listed GPG keys.
func gpgKeyIDs(listed []usergpgkeys.Output) []int64 {
	ids := make([]int64, 0, len(listed))
	for _, key := range listed {
		ids = append(ids, key.ID)
	}
	return ids
}
