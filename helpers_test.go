package settings_test

import (
	"context"
	"testing"
	"time"

	laravel "go.laravel.com"
	"go.laravel.com/db"
	"go.laravel.com/db/sqlite"
	"go.laravel.com/laraveltest"
	"go.laravel.com/model"
	"go.laravel.com/schema"
	"go.laravel.com/validation"
	"go.laravel.com/validation/rule"

	"github.com/crenspire/laravel-go-settings"
)

// User is the test application's user model, which owns preferences.
type User struct {
	ID        int64     `json:"id"`
	Name      string    `json:"name"`
	CreatedAt time.Time `json:"created_at"`
	UpdatedAt time.Time `json:"updated_at"`
}

// General is the application's general settings.
type General struct {
	SiteName string   `json:"site_name"`
	Active   bool     `json:"active"`
	Theme    string   `settings:"theme"`
	APIKey   string   `json:"api_key" settings:",encrypted"`
	Tags     []string `json:"tags"`
	Scratch  string   `settings:"-"`
}

func (General) Group() string { return "general" }

func (General) Defaults() General {
	return General{SiteName: "Acme", Active: true, Theme: "light", Tags: []string{"default"}}
}

func (g *General) Rules() validation.Rules {
	return validation.For(g,
		rule.Field(&g.SiteName, rule.Required),
	)
}

// Mail is a group without defaults, seeded by a migration.
type Mail struct {
	FromAddress string `json:"from_address"`
	FromName    string `json:"from_name"`
}

func (Mail) Group() string { return "mail" }

// Preferences are per-user settings.
type Preferences struct {
	Theme    string `json:"theme"`
	Language string `json:"language"`
}

func (Preferences) Group() string { return "preferences" }

func (Preferences) Defaults() Preferences {
	return Preferences{Theme: "system", Language: "en"}
}

func createTables(ctx context.Context) error {
	return schema.Create(ctx, "users", func(table *schema.Blueprint) {
		table.ID()
		table.String("name")
		table.Timestamps()
	})
}

// seedMail adds the mail settings the way an application's settings
// migration does.
func seedMail(ctx context.Context) error {
	m := settings.Migrate(ctx)
	if err := m.Add("mail.from_address", "hello@example.com"); err != nil {
		return err
	}

	return settings.SeedDefaults[Mail](ctx)
}

func testConfig(cfg *settings.Config) {
	cfg.Groups = []settings.Definition{
		settings.Define[General](),
		settings.Define[Mail](),
		settings.Define[Preferences](),
	}
}

func newApp(t testing.TB, with ...laraveltest.Option) *laraveltest.Client {
	t.Helper()

	return newAppWith(t, testConfig, with...)
}

// newAppWith builds the test application with the package configured by
// configure.
func newAppWith(t testing.TB, configure func(cfg *settings.Config), with ...laraveltest.Option) *laraveltest.Client {
	t.Helper()

	with = append([]laraveltest.Option{
		laraveltest.Env(map[string]string{"DATABASE_URL": "sqlite::memory:"}),
		laraveltest.RefreshDatabase,
	}, with...)

	return laraveltest.New(t, laravel.Options{
		Drivers:  []db.Driver{sqlite.Driver},
		Packages: []laravel.Package{settings.New(configure)},
		Migrations: []db.Migration{
			{Name: "0001_01_01_000000_create_test_tables", Run: createTables},
			{Name: "2026_12_15_000002_seed_mail_settings", Run: seedMail},
		},
	}, with...)
}

func createUser(t testing.TB, ctx context.Context, name string) User {
	t.Helper()

	user := User{Name: name}
	must(t, model.Create(ctx, &user))

	return user
}

// payload returns the stored payload of a global setting.
func payload(t testing.TB, ctx context.Context, group, name string) string {
	t.Helper()

	value, err := db.Table(settings.Table).WhereEq("group", group).WhereEq("name", name).
		WhereNull("settable_type").Value[string](ctx, "payload")
	must(t, err)

	return value
}

func must(t testing.TB, err error) {
	t.Helper()

	if err != nil {
		t.Fatal(err)
	}
}

func equal[T comparable](t testing.TB, what string, got, want T) {
	t.Helper()

	if got != want {
		t.Errorf("%s: got %v, want %v", what, got, want)
	}
}
