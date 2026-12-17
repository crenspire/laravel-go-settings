# Settings for Laravel Go

<!-- crenspire:header -->
[![Go Reference](https://pkg.go.dev/badge/github.com/crenspire/laravel-go-settings.svg)](https://pkg.go.dev/github.com/crenspire/laravel-go-settings) ![Laravel Go 0.4](https://img.shields.io/badge/Laravel%20Go-0.4-ff2d20) ![Go 1.27+](https://img.shields.io/badge/go-1.27%2B-00add8) [![License: MIT](https://img.shields.io/badge/license-MIT-blue.svg)](LICENSE)

Also available for Laravel Rust: [crenspire/laravel-rust-settings](https://github.com/crenspire/laravel-rust-settings).

<!-- crenspire:docs -->
**Documentation:** [crenspire.github.io/laravel-go-settings](https://crenspire.github.io/laravel-go-settings/)

Typed, database-backed application settings for [Laravel Go](https://go.laravel.com), in the spirit of [spatie/laravel-settings](https://github.com/spatie/laravel-settings). Each group of settings is a Go struct; each field is one row in a `settings` table, stored as JSON.

> [!WARNING]
> This package targets Laravel Go **v0.4.0**, which is a 0.x beta. It may break with framework releases until Laravel Go reaches 1.0.

- [Installation](#installation)
- [Configuration](#configuration)
- [Defining settings](#defining-settings)
- [Reading and writing settings](#reading-and-writing-settings)
- [Locking settings](#locking-settings)
- [Model settings](#model-settings)
- [Encrypted settings](#encrypted-settings)
- [Caching](#caching)
- [Settings migrations](#settings-migrations)
- [Events](#events)
- [Commands](#commands)
- [Testing](#testing)
- [Roadmap](#roadmap)

## Installation

```shell
go get github.com/crenspire/laravel-go-settings
```

Run `go mod tidy` to resolve the module's dependencies, then list the package in `bootstrap/app.go`:

```go
import "github.com/crenspire/laravel-go-settings"

func Options() laravel.Options {
	return laravel.Options{
		Packages: []laravel.Package{
			settings.New(func(cfg *settings.Config) {
				cfg.Groups = []settings.Definition{
					settings.Define[appsettings.General](),
				}
			}),
		},
		// ...
	}
}
```

The package registers a migration that creates the `settings` table, so run your migrations:

```shell
laravel migrate
```

| Column | Type |
| --- | --- |
| `id` | big integer |
| `group`, `name` | string |
| `payload` | JSON |
| `locked` | boolean, default `false` |
| `settable_type` | nullable string (a model's morph name) |
| `settable_id` | nullable big integer, UUID, or string (see `SETTINGS_KEY_TYPE`) |
| `created_at`, `updated_at` | timestamps |

The unique index is `(group, name, settable_type, settable_id)`, so each model may hold its own value of a setting. Global settings have `NULL` scope columns, and most databases treat `NULL`s as distinct in unique indexes, so the package keeps one global row per setting by updating existing rows rather than inserting.

## Configuration

| Variable | Default | Description |
| --- | --- | --- |
| `SETTINGS_CACHE_ENABLED` | `false` | Keep each group's stored values in the cache. |
| `SETTINGS_CACHE_STORE` | the default store | The cache store to use, such as `redis`. |
| `SETTINGS_CACHE_TTL` | `24h` | How long cached values live, in seconds (`3600`) or as a Go duration (`1h`). |
| `SETTINGS_CACHE_PREFIX` | `settings` | The start of every cache key. |
| `SETTINGS_KEY_TYPE` | `int` | The column type of `settable_id`: `int`, `uuid`, or `string`. |
| `SETTINGS_INHERIT_GLOBAL` | `true` | Fill a model's missing settings from the global settings. |

`Config.Groups` is set in code. Groups don't have to be listed to be used, but listed groups are checked when the application starts (a group with no fields or two groups with one name stops it), show their defaults in `settings:list`, and have their encrypted values hidden there.

## Defining settings

A settings group is a struct with a `Group` method on the value. Its exported fields are its settings:

```go
package appsettings

type General struct {
	SiteName string   `json:"site_name"`
	Active   bool     `json:"active"`
	Theme    string   `settings:"theme"`
	APIKey   string   `json:"api_key" settings:",encrypted"`
	Tags     []string `json:"tags"`
	Draft    string   `settings:"-"` // not stored
}

func (General) Group() string { return "general" }

// Defaults fills the settings that have no row yet.
func (General) Defaults() General {
	return General{SiteName: "Acme", Active: true, Theme: "light"}
}

// Rules is checked by Save and Set before they write.
func (g *General) Rules() validation.Rules {
	return validation.For(g, rule.Field(&g.SiteName, rule.Required, rule.Max(255)))
}
```

A setting's name is its `settings` tag, else its `json` tag, else the snake_case form of the field's name. Values are stored as JSON, so a field may be any type `encoding/json` handles.

## Reading and writing settings

```go
general, err := settings.Get[appsettings.General](r)

general.SiteName = "Acme Inc."
err = settings.Save(r, general)

err = settings.Set[appsettings.General](r, "theme", "dark")
```

`Get` returns each stored value, or the group's default when a setting has no row. `Save` writes every setting of the struct, and `Set` writes one, checking that the value decodes into the field's type. When the group has a `Rules` method, both return a `*web.InputError` for invalid values, which `web.Fail` turns into a `422` or a redirect back with the errors:

```go
if err := settings.Save(r, general); err != nil {
	return web.Fail(err)
}
```

`Set` returns an `*settings.UnknownSettingError` (404) for a name the group doesn't have.

## Locking settings

A locked setting keeps its value: `Save` skips it, and `Set` returns a `*settings.LockedError` (423).

```go
err := settings.Lock[appsettings.General](r, "site_name")
locked, err := settings.IsLocked[appsettings.General](r, "site_name")
names, err := settings.LockedNames[appsettings.General](r)
err = settings.Unlock[appsettings.General](r, "site_name")
```

## Model settings

Settings may belong to a model, such as a user or a tenant. Pass the model's `Scope`, made with `settings.For`, as the last argument:

```go
prefs, err := settings.Get[appsettings.Preferences](r, settings.For(user))
err = settings.Set[appsettings.Preferences](r, "theme", "dark", settings.For(user))
```

Scoped rows store the model's morph name (`model.MorphName`) in `settable_type` and its key in `settable_id`. Set `SETTINGS_KEY_TYPE` to `uuid` or `string` before migrating if your models' keys aren't integers. With `SETTINGS_INHERIT_GLOBAL` on, a model's missing settings come from the global settings, then from the defaults. `settings.ScopeOf("tenant", id)` makes a scope from a key without loading the model.

## Encrypted settings

Tag a field `settings:",encrypted"` to store it encrypted with the application's `APP_KEY` (and readable with `APP_PREVIOUS_KEYS`). The `payload` column then holds a JSON string of the `crypt` ciphertext, and cached values stay encrypted too.

## Caching

With `SETTINGS_CACHE_ENABLED=true`, each group's rows (per scope) are cached under `settings:<group>` or `settings:<group>:<type>:<id>`. `Save`, `Set`, `Lock`, and `Unlock` forget the group's cache once their transaction commits. After changing the table some other way, call `settings.Forget[appsettings.General](ctx)` or run `settings:clear-cache`.

## Settings migrations

Change stored settings from your application's migrations with `settings.Migrate`. Writes join the migration's transaction:

```go
// database/migrations/2026_12_16_090000_add_general_settings.go
func addGeneralSettings(ctx context.Context) error {
	m := settings.Migrate(ctx)
	if err := m.Add("general.site_name", "Acme"); err != nil {
		return err
	}
	if err := m.AddEncrypted("general.api_key", ""); err != nil {
		return err
	}
	if err := m.Rename("general.title", "general.site_title"); err != nil {
		return err
	}
	if err := m.Update("general.theme", func(current json.RawMessage) (any, error) {
		return "dark", nil
	}); err != nil {
		return err
	}

	return m.Delete("general.legacy_flag")
}
```

| Method | Does |
| --- | --- |
| `Add`, `AddEncrypted` | Adds a setting, or returns `*settings.SettingExistsError` |
| `Update`, `UpdateEncrypted` | Replaces a value with what your function returns for the current JSON |
| `Rename`, `Delete` | Renames or deletes a setting in every scope |
| `RenameGroup`, `DeleteGroup` | Renames or deletes a whole group |
| `Lock`, `Unlock`, `Exists` | Locks, unlocks, or checks a setting |
| `For(scope)` | Returns a migrator that adds and updates a model's settings |

To store a group's defaults for every setting that has no row yet, pass `settings.SeedDefaults` as a migration:

```go
{Name: "2026_12_16_090100_seed_general_settings", Run: settings.SeedDefaults[appsettings.General]},
```

Migrations don't touch the cache, so run `settings:clear-cache` after migrating when caching is on. `AddEncrypted`, `UpdateEncrypted`, and `SeedDefaults` of groups with encrypted fields need the application's encrypter, which the `migrate` command's context carries but `laraveltest.RefreshDatabase`'s migration context doesn't, so they return an error there.

## Events

`Save` and `Set` dispatch `settings.SettingsSaved` with the group, the scope, the names written, and the saved struct:

```go
laravel.Listen(func(ctx context.Context, e settings.SettingsSaved) error {
	if e.Group == "general" {
		return cache.Forget(ctx, "home")
	}
	return nil
})
```

## Commands

```shell
laravel settings:list                   # every stored setting, plus defaults of listed groups
laravel settings:list --group=general
laravel settings:clear-cache            # forget every cached group and scope
laravel settings:clear-cache general
```

## Testing

```shell
go mod tidy
go test ./...
```

The tests use SQLite in memory through `laraveltest.RefreshDatabase`. In your own tests, settings work with your application's test client:

```go
client := tests.New(t)
must(t, settings.Set[appsettings.General](client.Context(), "theme", "dark"))
```

## Roadmap

- A context-carried default scope (for example, set by a tenancy middleware).
- Repository drivers other than the database (such as Redis).
- Casts for types that don't round-trip through JSON.
- A `make:settings` generator.

## More packages

This package is one of crenspire's community packages for Laravel Go. See them all at [github.com/crenspire](https://github.com/crenspire).

## License

MIT. See [LICENSE](LICENSE).
