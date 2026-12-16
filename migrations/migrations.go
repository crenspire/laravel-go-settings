// Package migrations creates the settings table.
package migrations

import (
	"context"

	"go.laravel.com/db"
	"go.laravel.com/schema"
)

// All are the package's migrations with a big integer settable_id column,
// as settings registers them when SETTINGS_KEY_TYPE is unset.
var All = For("int")

// For returns the package's migrations, with the settable_id column created
// as keyType ("int", "uuid", or "string").
func For(keyType string) []db.Migration {
	return []db.Migration{
		{Name: "2026_12_15_000001_create_settings_table", Run: createSettingsTable(keyType)},
	}
}

// createSettingsTable creates the settings table. Global settings have a
// NULL settable_type and settable_id; a model's settings name the model.
//
// The unique index covers the scope columns too, so each model may hold its
// own row of a setting. Most databases treat NULLs as distinct in unique
// indexes, so the package itself keeps one global row per setting by
// updating existing rows rather than inserting.
func createSettingsTable(keyType string) func(ctx context.Context) error {
	return func(ctx context.Context) error {
		return schema.Create(ctx, "settings", func(table *schema.Blueprint) {
			table.ID()
			table.String("group")
			table.String("name")
			table.JSON("payload")
			table.Boolean("locked").Default(false)
			table.String("settable_type").Nullable()
			switch keyType {
			case "uuid":
				table.UUID("settable_id").Nullable()
			case "string":
				table.String("settable_id").Nullable()
			default:
				table.BigInteger("settable_id").Nullable()
			}
			table.Timestamps()

			table.Unique("group", "name", "settable_type", "settable_id")
			table.Index("settable_type", "settable_id")
		})
	}
}
