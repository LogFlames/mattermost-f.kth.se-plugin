package bot

import (
	"net/http"
	"strings"
	"testing"

	"github.com/mattermost/mattermost/server/public/model"
	"github.com/mattermost/mattermost/server/public/plugin"
)

type botTestAPI struct {
	plugin.API
	account   *model.Bot
	patches   int
	patchErr  *model.AppError
	patchNil  bool
	activated bool
}

func (a *botTestAPI) GetPluginID() string     { return "plugin" }
func (a *botTestAPI) LogError(string, ...any) {}
func (a *botTestAPI) KVSetWithOptions(string, []byte, model.PluginKVSetOptions) (bool, *model.AppError) {
	return true, nil
}
func (a *botTestAPI) GetUserByUsername(string) (*model.User, *model.AppError) {
	if a.account == nil {
		return nil, &model.AppError{StatusCode: http.StatusNotFound}
	}
	return &model.User{Id: a.account.UserId, IsBot: true}, nil
}
func (a *botTestAPI) GetBot(string, bool) (*model.Bot, *model.AppError) {
	return a.account, nil
}
func (a *botTestAPI) CreateBot(account *model.Bot) (*model.Bot, *model.AppError) {
	copy := *account
	copy.UserId = "bot-id"
	a.account = &copy
	return a.account, nil
}
func (a *botTestAPI) UpdateBotActive(_ string, active bool) (*model.Bot, *model.AppError) {
	a.activated = active
	a.account.DeleteAt = 0
	return a.account, nil
}
func (a *botTestAPI) PatchBot(id string, patch *model.BotPatch) (*model.Bot, *model.AppError) {
	a.patches++
	if a.patchErr != nil {
		return nil, a.patchErr
	}
	if a.patchNil {
		return nil, nil
	}
	if id != a.account.UserId {
		panic("patched the wrong bot")
	}
	if patch.DisplayName != nil {
		a.account.DisplayName = *patch.DisplayName
	}
	if patch.Description != nil {
		a.account.Description = *patch.Description
	}
	return a.account, nil
}

func TestEnsureSynchronizesOwnedProfiles(t *testing.T) {
	desired := model.Bot{Username: "test-bot", DisplayName: "New name", Description: "New description"}
	for _, tc := range []struct {
		name        string
		account     *model.Bot
		allow       bool
		wantPatches int
		activated   bool
	}{
		{name: "new"},
		{name: "existing", account: &model.Bot{UserId: "bot-id", OwnerId: "plugin", DisplayName: "Old name", Description: "Old description"}, wantPatches: 1},
		{name: "description only", account: &model.Bot{UserId: "bot-id", OwnerId: "plugin", DisplayName: "New name", Description: "Old description"}, wantPatches: 1},
		{name: "already current", account: &model.Bot{UserId: "bot-id", OwnerId: "plugin", DisplayName: "New name", Description: "New description"}},
		{name: "reactivated", account: &model.Bot{UserId: "bot-id", OwnerId: "plugin", DeleteAt: 1, DisplayName: "Old name"}, wantPatches: 1, activated: true},
		{name: "allow existing owned", account: &model.Bot{UserId: "bot-id", OwnerId: "plugin", DisplayName: "Old name"}, allow: true, wantPatches: 1},
	} {
		t.Run(tc.name, func(t *testing.T) {
			api := &botTestAPI{account: tc.account}
			account, err := ensure(api, desired, tc.allow)
			if err != nil {
				t.Fatal(err)
			}
			if account.DisplayName != desired.DisplayName || account.Description != desired.Description {
				t.Fatalf("profile not synchronized: %+v", account)
			}
			if api.patches != tc.wantPatches || api.activated != tc.activated {
				t.Fatalf("patches = %d, activated = %v", api.patches, api.activated)
			}
		})
	}
}

func TestEnsurePreservesForeignBots(t *testing.T) {
	for _, tc := range []struct {
		name    string
		allow   bool
		deleted int64
		wantErr bool
	}{
		{name: "reused", allow: true},
		{name: "rejected", wantErr: true},
		{name: "inactive", allow: true, deleted: 1, wantErr: true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			api := &botTestAPI{account: &model.Bot{UserId: "bot-id", OwnerId: "other", DisplayName: "Original", DeleteAt: tc.deleted}}
			_, err := ensure(api, model.Bot{Username: "test-bot", DisplayName: "New"}, tc.allow)
			if (err != nil) != tc.wantErr {
				t.Fatalf("unexpected error: %v", err)
			}
			if api.patches != 0 || api.activated || api.account.DisplayName != "Original" || api.account.DeleteAt != tc.deleted {
				t.Fatalf("foreign bot was modified: %+v", api.account)
			}
		})
	}
}

func TestEnsureReportsProfileUpdateFailure(t *testing.T) {
	for _, tc := range []struct {
		name     string
		patchErr *model.AppError
		patchNil bool
	}{
		{name: "error", patchErr: &model.AppError{StatusCode: http.StatusInternalServerError}},
		{name: "nil result", patchNil: true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			api := &botTestAPI{account: &model.Bot{UserId: "bot-id", OwnerId: "plugin"}, patchErr: tc.patchErr, patchNil: tc.patchNil}
			_, err := Ensure(api, model.Bot{Username: "test-bot", DisplayName: "New"})
			if err == nil || !strings.Contains(err.Error(), "update bot") {
				t.Fatalf("expected profile update error, got %v", err)
			}
		})
	}
}

func TestEnsureRejectsMissingUsername(t *testing.T) {
	if _, err := Ensure(&botTestAPI{}, model.Bot{}); err == nil {
		t.Fatal("expected an error for an empty username")
	}
}
