// Package settings stores typed groups of application settings in the
// database, in the spirit of spatie/laravel-settings.
//
// Each group is a struct with a Group method. Its exported fields are the
// group's settings, stored one row per setting in the settings table:
//
//	type GeneralSettings struct {
//		SiteName string `json:"site_name"`
//		Active   bool   `json:"active"`
//		APIKey   string `json:"api_key" settings:",encrypted"`
//	}
//
//	func (GeneralSettings) Group() string { return "general" }
//
//	// Defaults fills settings that have no row yet.
//	func (GeneralSettings) Defaults() GeneralSettings {
//		return GeneralSettings{SiteName: "Acme", Active: true}
//	}
//
// Read, change, and save a group with [Get], [Set], and [Save]:
//
//	general, err := settings.Get[GeneralSettings](r)
//	general.SiteName = "Acme Inc."
//	err = settings.Save(r, general)
//	err = settings.Set[GeneralSettings](r, "active", false)
//
// Settings may also belong to a model, such as a user or a tenant, through
// [For]:
//
//	prefs, err := settings.Get[UserPreferences](r, settings.For(user))
//
// Install the package by listing it in laravel.Options.Packages:
//
//	Packages: []laravel.Package{
//		settings.New(func(cfg *settings.Config) {
//			cfg.Groups = []settings.Definition{
//				settings.Define[GeneralSettings](),
//			}
//		}),
//	},
package settings

import (
	"context"
	"errors"
	"fmt"
	"slices"
	"strconv"
	"strings"
	"time"

	laravel "go.laravel.com"

	"github.com/crenspire/laravel-go-settings/migrations"
)

// Table is the name of the table that keeps the settings.
const Table = "settings"

// Key types for the settable_id column of the settings table. Pick the one
// that matches the primary keys of the models that own settings.
const (
	// KeyInt stores model keys in a big integer column, for int64 IDs.
	KeyInt = "int"
	// KeyUUID stores model keys in a UUID column, for uuid.UUID IDs.
	KeyUUID = "uuid"
	// KeyString stores model keys in a string column, for ULIDs, other
	// string IDs, or a mix of key types.
	KeyString = "string"
)

// Config is the package's settings.
type Config struct {
	// CacheEnabled keeps each group's stored values in the cache, so loading
	// a group reads the database only once per CacheTTL. Saving a group
	// forgets its cached values. SETTINGS_CACHE_ENABLED sets it, and it is
	// off unless set.
	CacheEnabled bool
	// CacheStore is the cache store that keeps the values, such as "redis".
	// SETTINGS_CACHE_STORE sets it, and the application's default store
	// (CACHE_STORE) is used unless set.
	CacheStore string
	// CacheTTL is how long cached values live. SETTINGS_CACHE_TTL sets it,
	// as seconds ("3600") or a Go duration ("1h"), and it is 24 hours unless
	// set.
	CacheTTL time.Duration
	// CachePrefix starts every cache key the package writes.
	// SETTINGS_CACHE_PREFIX sets it, and it is "settings" unless set.
	CachePrefix string
	// KeyType is the column type of settable_id: KeyInt, KeyUUID, or
	// KeyString. SETTINGS_KEY_TYPE sets it, and it is KeyInt unless set.
	// Changing it after the migration has run needs a migration of your own.
	KeyType string
	// InheritGlobal fills the settings a model doesn't have from the
	// application's global settings, before falling back to the group's
	// defaults. SETTINGS_INHERIT_GLOBAL sets it, and it is on unless set.
	InheritGlobal bool
	// Groups are the application's settings groups, each made with
	// [Define]. Groups don't need to be listed to be used, but listed groups
	// are checked at startup, show their defaults in settings:list, and have
	// their encrypted values hidden there. Set them in code.
	Groups []Definition
}

// Settings is the package. Install it with laravel.Options.Packages.
type Settings struct {
	configure []func(cfg *Config)
	cfg       Config
}

// New returns the package. Each configure function changes the settings that
// the package read from the environment:
//
//	settings.New(func(cfg *settings.Config) {
//		cfg.Groups = []settings.Definition{settings.Define[GeneralSettings]()}
//	})
func New(configure ...func(cfg *Config)) *Settings {
	return &Settings{configure: configure}
}

// Register installs the package in an application.
func (s *Settings) Register(app *laravel.Registrar) error {
	env := app.Env()
	cfg := Config{
		CacheEnabled:  env.Bool("SETTINGS_CACHE_ENABLED", false),
		CacheStore:    env.String("SETTINGS_CACHE_STORE", ""),
		CacheTTL:      env.Value("SETTINGS_CACHE_TTL", 24*time.Hour, parseTTL),
		CachePrefix:   env.String("SETTINGS_CACHE_PREFIX", "settings"),
		KeyType:       env.String("SETTINGS_KEY_TYPE", KeyInt),
		InheritGlobal: env.Bool("SETTINGS_INHERIT_GLOBAL", true),
	}
	for _, change := range s.configure {
		change(&cfg)
	}
	if err := cfg.check(); err != nil {
		return err
	}
	s.cfg = cfg

	app.Services(s)
	app.Migrations(migrations.For(cfg.KeyType)...)
	app.Commands(&ListCommand{}, &ClearCacheCommand{})

	return nil
}

// parseTTL parses SETTINGS_CACHE_TTL as whole seconds or a Go duration.
func parseTTL(value string) (time.Duration, error) {
	if seconds, err := strconv.Atoi(value); err == nil && seconds > 0 {
		return time.Duration(seconds) * time.Second, nil
	}
	if d, err := time.ParseDuration(value); err == nil && d > 0 {
		return d, nil
	}

	return 0, errors.New("isn't a positive number of seconds or a duration such as 1h")
}

// check returns a descriptive error for each setting that can't work.
func (cfg Config) check() error {
	var errs []error
	if !slices.Contains([]string{KeyInt, KeyUUID, KeyString}, cfg.KeyType) {
		errs = append(errs, fmt.Errorf("settings: the key type %q isn't one of int, uuid, or string: set SETTINGS_KEY_TYPE to the type of your models' IDs", cfg.KeyType))
	}
	if cfg.CacheEnabled && cfg.CacheTTL <= 0 {
		errs = append(errs, errors.New("settings: the cache is on but its TTL isn't positive: set SETTINGS_CACHE_TTL, such as to 3600 or 1h"))
	}
	if cfg.CacheEnabled && strings.TrimSpace(cfg.CachePrefix) == "" {
		errs = append(errs, errors.New("settings: the cache is on but its key prefix is empty: set SETTINGS_CACHE_PREFIX, or leave it unset for \"settings\""))
	}
	seen := map[string]string{}
	for _, def := range cfg.Groups {
		if def.info == nil {
			errs = append(errs, errors.New("settings: Config.Groups holds an empty Definition: make each entry with settings.Define"))
			continue
		}
		if def.err != nil {
			errs = append(errs, def.err)
			continue
		}
		if other, ok := seen[def.info.group]; ok {
			errs = append(errs, fmt.Errorf("settings: %s and %s both use the group name %q: give each group a name of its own", other, def.info.typ, def.info.group))
		}
		seen[def.info.group] = def.info.typ.String()
	}

	return errors.Join(errs...)
}

// Config returns the settings the package registered with.
func (s *Settings) Config() Config {
	return s.cfg
}

// From returns the Settings that ctx's application installed. It panics if
// the application didn't list the package in laravel.Options.Packages.
func From(ctx context.Context) *Settings {
	return laravel.ServicesOf[*Settings](ctx)
}

// definition returns the listed group named group, if any.
func (s *Settings) definition(group string) (*groupInfo, bool) {
	for _, def := range s.cfg.Groups {
		if def.info != nil && def.err == nil && def.info.group == group {
			return def.info, true
		}
	}

	return nil, false
}
