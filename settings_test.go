package settings_test

import (
	"errors"
	"slices"
	"strings"
	"testing"

	laravel "go.laravel.com"
	"go.laravel.com/config"
	"go.laravel.com/db"
	"go.laravel.com/eventtest"
	"go.laravel.com/laraveltest"
	"go.laravel.com/web"

	"github.com/crenspire/laravel-go-settings"
)

func TestGetFillsDefaultsForMissingSettings(t *testing.T) {
	client := newApp(t)
	ctx := client.Context()

	general, err := settings.Get[General](ctx)
	must(t, err)

	equal(t, "site name", general.SiteName, "Acme")
	equal(t, "active", general.Active, true)
	equal(t, "theme", general.Theme, "light")
	equal(t, "tags", strings.Join(general.Tags, ","), "default")
}

func TestSaveStoresEverySettingAndGetReadsThemBack(t *testing.T) {
	client := newApp(t)
	ctx := client.Context()

	general, err := settings.Get[General](ctx)
	must(t, err)
	general.SiteName = "Acme Inc."
	general.Active = false
	general.APIKey = "secret-key"
	general.Tags = []string{"a", "b"}
	general.Scratch = "not stored"
	must(t, settings.Save(ctx, general))

	loaded, err := settings.Get[General](ctx)
	must(t, err)
	equal(t, "site name", loaded.SiteName, "Acme Inc.")
	equal(t, "active", loaded.Active, false)
	equal(t, "api key", loaded.APIKey, "secret-key")
	equal(t, "tags", strings.Join(loaded.Tags, ","), "a,b")
	equal(t, "scratch", loaded.Scratch, "")

	equal(t, "site_name payload", payload(t, ctx, "general", "site_name"), `"Acme Inc."`)
	if stored := payload(t, ctx, "general", "api_key"); strings.Contains(stored, "secret-key") {
		t.Errorf("the encrypted setting is stored as plaintext: %s", stored)
	}
	count, err := db.Table(settings.Table).WhereEq("group", "general").Count(ctx)
	must(t, err)
	equal(t, "rows", count, 5)
}

func TestSavingTwiceUpdatesTheRows(t *testing.T) {
	client := newApp(t)
	ctx := client.Context()

	general, err := settings.Get[General](ctx)
	must(t, err)
	must(t, settings.Save(ctx, general))
	general.Theme = "dark"
	must(t, settings.Save(ctx, general))

	count, err := db.Table(settings.Table).WhereEq("group", "general").WhereEq("name", "theme").Count(ctx)
	must(t, err)
	equal(t, "theme rows", count, 1)
	equal(t, "theme", payload(t, ctx, "general", "theme"), `"dark"`)
}

func TestSetChangesOneSetting(t *testing.T) {
	client := newApp(t)
	ctx := client.Context()

	must(t, settings.Set[General](ctx, "theme", "dark"))

	general, err := settings.Get[General](ctx)
	must(t, err)
	equal(t, "theme", general.Theme, "dark")
	equal(t, "site name", general.SiteName, "Acme")
	count, err := db.Table(settings.Table).WhereEq("group", "general").Count(ctx)
	must(t, err)
	equal(t, "rows", count, 1)
}

func TestSetRejectsUnknownNamesAndWrongTypes(t *testing.T) {
	client := newApp(t)
	ctx := client.Context()

	err := settings.Set[General](ctx, "missing", "x")
	if _, ok := errors.AsType[*settings.UnknownSettingError](err); !ok {
		t.Errorf("got %v, want an UnknownSettingError", err)
	}
	if err := settings.Set[General](ctx, "active", "not a bool"); err == nil {
		t.Error("storing a string in a bool setting succeeded")
	}
}

func TestSaveValidatesWithTheGroupsRules(t *testing.T) {
	client := newApp(t)
	ctx := client.Context()

	general, err := settings.Get[General](ctx)
	must(t, err)
	general.SiteName = ""
	err = settings.Save(ctx, general)
	invalid, ok := errors.AsType[*web.InputError](err)
	if !ok {
		t.Fatalf("got %v, want a *web.InputError", err)
	}
	if len(invalid.Fields.Messages("site_name")) == 0 {
		t.Errorf("got %v, want an error for site_name", invalid.Fields)
	}

	err = settings.Set[General](ctx, "site_name", "")
	if _, ok := errors.AsType[*web.InputError](err); !ok {
		t.Errorf("got %v, want a *web.InputError from Set", err)
	}
}

func TestLockedSettingsCantBeChanged(t *testing.T) {
	client := newApp(t)
	ctx := client.Context()

	must(t, settings.Lock[General](ctx, "site_name"))
	locked, err := settings.IsLocked[General](ctx, "site_name")
	must(t, err)
	equal(t, "locked", locked, true)

	general, err := settings.Get[General](ctx)
	must(t, err)
	general.SiteName = "Changed"
	general.Theme = "dark"
	must(t, settings.Save(ctx, general))

	loaded, err := settings.Get[General](ctx)
	must(t, err)
	equal(t, "locked site name", loaded.SiteName, "Acme")
	equal(t, "theme", loaded.Theme, "dark")

	err = settings.Set[General](ctx, "site_name", "Changed")
	if _, ok := errors.AsType[*settings.LockedError](err); !ok {
		t.Errorf("got %v, want a LockedError", err)
	}

	must(t, settings.Unlock[General](ctx, "site_name"))
	must(t, settings.Set[General](ctx, "site_name", "Changed"))
	loaded, err = settings.Get[General](ctx)
	must(t, err)
	equal(t, "unlocked site name", loaded.SiteName, "Changed")
}

func TestModelsHaveTheirOwnSettings(t *testing.T) {
	client := newApp(t)
	ctx := client.Context()
	taylor := createUser(t, ctx, "Taylor")
	abigail := createUser(t, ctx, "Abigail")

	must(t, settings.Set[Preferences](ctx, "language", "fr"))
	must(t, settings.Set[Preferences](ctx, "theme", "dark", settings.For(&taylor)))

	prefs, err := settings.Get[Preferences](ctx, settings.For(&taylor))
	must(t, err)
	equal(t, "taylor's theme", prefs.Theme, "dark")
	equal(t, "taylor's inherited language", prefs.Language, "fr")

	prefs, err = settings.Get[Preferences](ctx, settings.For(&abigail))
	must(t, err)
	equal(t, "abigail's theme", prefs.Theme, "system")

	global, err := settings.Get[Preferences](ctx)
	must(t, err)
	equal(t, "global theme", global.Theme, "system")

	count, err := db.Table(settings.Table).WhereEq("settable_type", "user").WhereEq("settable_id", taylor.ID).Count(ctx)
	must(t, err)
	equal(t, "taylor's rows", count, 1)
}

func TestInheritingGlobalSettingsCanBeTurnedOff(t *testing.T) {
	client := newApp(t, laraveltest.Env(map[string]string{"SETTINGS_INHERIT_GLOBAL": "false"}))
	ctx := client.Context()
	taylor := createUser(t, ctx, "Taylor")

	must(t, settings.Set[Preferences](ctx, "language", "fr"))

	prefs, err := settings.Get[Preferences](ctx, settings.For(&taylor))
	must(t, err)
	equal(t, "language", prefs.Language, "en")
}

func TestTheCacheIsForgottenOnSave(t *testing.T) {
	client := newApp(t, laraveltest.Env(map[string]string{"SETTINGS_CACHE_ENABLED": "true"}))
	ctx := client.Context()

	must(t, settings.Set[General](ctx, "theme", "dark"))
	general, err := settings.Get[General](ctx)
	must(t, err)
	equal(t, "theme", general.Theme, "dark")

	// A write that bypasses the package isn't seen until the cache is
	// forgotten.
	_, err = db.Table(settings.Table).WhereEq("group", "general").WhereEq("name", "theme").
		Update(ctx, db.Values{"payload": `"blue"`})
	must(t, err)
	general, err = settings.Get[General](ctx)
	must(t, err)
	equal(t, "cached theme", general.Theme, "dark")

	must(t, settings.Forget[General](ctx))
	general, err = settings.Get[General](ctx)
	must(t, err)
	equal(t, "theme after Forget", general.Theme, "blue")

	general.SiteName = "Saved"
	must(t, settings.Save(ctx, general))
	general, err = settings.Get[General](ctx)
	must(t, err)
	equal(t, "site name after Save", general.SiteName, "Saved")
}

func TestSavingDispatchesSettingsSaved(t *testing.T) {
	client := newApp(t)
	ctx := client.Context()
	dispatched := eventtest.New(client)

	must(t, settings.Set[General](ctx, "theme", "dark"))

	dispatched.AssertDispatched(func(e settings.SettingsSaved) bool {
		return e.Group == "general" && e.Scope.IsGlobal() && slices.Equal(e.Names, []string{"theme"})
	})
}

func TestMigratorAndSeedDefaults(t *testing.T) {
	client := newApp(t)
	ctx := client.Context()

	mail, err := settings.Get[Mail](ctx)
	must(t, err)
	equal(t, "from address", mail.FromAddress, "hello@example.com")
	equal(t, "from name", mail.FromName, "")
	equal(t, "seeded from_name", payload(t, ctx, "mail", "from_name"), `""`)

	m := settings.Migrate(ctx)
	err = m.Add("mail.from_address", "other@example.com")
	if _, ok := errors.AsType[*settings.SettingExistsError](err); !ok {
		t.Errorf("got %v, want a SettingExistsError", err)
	}
	must(t, m.Rename("mail.from_name", "mail.sender"))
	exists, err := m.Exists("mail.sender")
	must(t, err)
	equal(t, "renamed exists", exists, true)
	must(t, m.Delete("mail.sender"))
	exists, err = m.Exists("mail.sender")
	must(t, err)
	equal(t, "deleted exists", exists, false)

	must(t, m.AddEncrypted("general.api_key", "from-migration"))
	general, err := settings.Get[General](ctx)
	must(t, err)
	equal(t, "encrypted api key", general.APIKey, "from-migration")

	err = m.Rename("mail.missing", "mail.other")
	if _, ok := errors.AsType[*settings.SettingMissingError](err); !ok {
		t.Errorf("got %v, want a SettingMissingError", err)
	}
}

func TestCommands(t *testing.T) {
	client := newApp(t, laraveltest.Env(map[string]string{"SETTINGS_CACHE_ENABLED": "true"}))
	ctx := client.Context()

	must(t, settings.Set[General](ctx, "api_key", "secret-key"))
	must(t, settings.Set[General](ctx, "theme", "dark"))

	client.Command("settings:list").AssertSuccessful().
		AssertOutputContains("general").
		AssertOutputContains(`"dark"`).
		AssertOutputContains("(encrypted)").
		AssertOutputContains("from_address").
		AssertOutputMissing("secret-key")

	client.Command("settings:list --group=mail").AssertSuccessful().AssertOutputMissing("theme")

	client.Command("settings:clear-cache").AssertSuccessful().AssertErrorOutputContains("Forgot the cached settings")
}

func TestAnInvalidKeyTypeStopsTheApplication(t *testing.T) {
	_, err := laravel.New(laravel.Options{
		Config: laraveltest.Config(),
		Env:    config.NewEnv(map[string]string{"SETTINGS_KEY_TYPE": "bigint"}),
		Packages: []laravel.Package{
			settings.New(),
		},
	})

	if err == nil || !strings.Contains(err.Error(), "SETTINGS_KEY_TYPE") {
		t.Fatalf("got %v, want an error about SETTINGS_KEY_TYPE", err)
	}
}

// Duplicate reuses the general group's name.
type Duplicate struct {
	Value string `json:"value"`
}

func (Duplicate) Group() string { return "general" }

func TestTwoGroupsWithOneNameStopTheApplication(t *testing.T) {
	_, err := laravel.New(laravel.Options{
		Config: laraveltest.Config(),
		Env:    config.NewEnv(nil),
		Packages: []laravel.Package{
			settings.New(func(cfg *settings.Config) {
				cfg.Groups = []settings.Definition{settings.Define[General](), settings.Define[Duplicate]()}
			}),
		},
	})

	if err == nil || !strings.Contains(err.Error(), `group name "general"`) {
		t.Fatalf("got %v, want an error about the duplicate group", err)
	}
}
