package settings

import (
	"context"
	"encoding/json"
	"fmt"
	"reflect"
	"strings"

	"go.laravel.com/db"
)

// Migrator adds, renames, updates, and deletes stored settings inside the
// application's migrations, as spatie/laravel-settings' settings migrations
// do. Make one with [Migrate] in a migration's function; every write joins
// the migration's transaction:
//
//	func addGeneralSettings(ctx context.Context) error {
//		m := settings.Migrate(ctx)
//		if err := m.Add("general.site_name", "Acme"); err != nil {
//			return err
//		}
//		if err := m.AddEncrypted("general.api_key", ""); err != nil {
//			return err
//		}
//
//		return m.Rename("general.title", "general.site_title")
//	}
//
// Keys name a group and a setting, separated by the first dot. Add, Update,
// Lock, and Unlock change the rows of the Migrator's scope (the global
// settings, unless [Migrator.For] names a model); Rename, Delete,
// RenameGroup, and DeleteGroup change the rows of every scope.
//
// A Migrator only reads and writes the settings table, so cached values
// stay until they expire: run settings:clear-cache after migrating when the
// cache is on. Model keys bind as given, so pass a Scope whose ID has the
// settable_id column's type.
type Migrator struct {
	ctx   context.Context
	scope Scope
}

// Migrate returns a [Migrator] for the global settings that writes with
// ctx, usually a migration's context.
func Migrate(ctx context.Context) *Migrator {
	return &Migrator{ctx: ctx}
}

// For returns a copy of m that adds and updates the settings of scope.
func (m *Migrator) For(scope Scope) *Migrator {
	return &Migrator{ctx: m.ctx, scope: scope}
}

// splitKey splits a key such as "general.site_name" into its group and
// name.
func splitKey(key string) (group, name string, err error) {
	group, name, ok := strings.Cut(key, ".")
	if !ok || group == "" || name == "" {
		return "", "", fmt.Errorf("settings: the key %q doesn't name a group and a setting: write it as group.name, such as general.site_name", key)
	}

	return group, name, nil
}

// row returns the query for a setting's rows in m's scope.
func (m *Migrator) row(group, name string) *db.Query {
	return whereScope(db.Table(Table).WhereEq("group", group).WhereEq("name", name), m.scope, sameKey)
}

// Exists reports whether the setting key has a row in m's scope.
func (m *Migrator) Exists(key string) (bool, error) {
	group, name, err := splitKey(key)
	if err != nil {
		return false, err
	}

	return m.row(group, name).Exists(m.ctx)
}

// Add stores the setting key with value, and returns a
// [*SettingExistsError] if it already has a row.
func (m *Migrator) Add(key string, value any) error {
	return m.add(key, value, false)
}

// AddEncrypted stores the setting key with value encrypted with the
// application's APP_KEY, for a field tagged settings:",encrypted". It needs
// a context that carries the application, as the migrate command's does.
func (m *Migrator) AddEncrypted(key string, value any) error {
	return m.add(key, value, true)
}

// add stores a new setting.
func (m *Migrator) add(key string, value any, encrypted bool) error {
	group, name, err := splitKey(key)
	if err != nil {
		return err
	}
	exists, err := m.row(group, name).Exists(m.ctx)
	if err != nil {
		return err
	}
	if exists {
		return &SettingExistsError{Key: key}
	}
	payload, err := encode(m.ctx, field{name: name, encrypted: encrypted}, value)
	if err != nil {
		return err
	}

	return insert(m.ctx, group, name, payload, false, m.scope, sameKey, now(m.ctx))
}

// Update replaces the value of the setting key with what update returns
// for its current JSON, and returns a [*SettingMissingError] if it has no
// row:
//
//	err := m.Update("general.site_name", func(current json.RawMessage) (any, error) {
//		var name string
//		err := json.Unmarshal(current, &name)
//		return strings.ToUpper(name), err
//	})
func (m *Migrator) Update(key string, update func(current json.RawMessage) (any, error)) error {
	return m.update(key, false, update)
}

// UpdateEncrypted is [Migrator.Update] for an encrypted setting: update
// receives the decrypted JSON, and its result is encrypted again.
func (m *Migrator) UpdateEncrypted(key string, update func(current json.RawMessage) (any, error)) error {
	return m.update(key, true, update)
}

// update replaces a setting's value.
func (m *Migrator) update(key string, encrypted bool, update func(current json.RawMessage) (any, error)) error {
	group, name, err := splitKey(key)
	if err != nil {
		return err
	}
	rows, err := m.row(group, name).Pluck[string](m.ctx, "payload")
	if err != nil {
		return err
	}
	if len(rows) == 0 {
		return &SettingMissingError{Key: key}
	}
	f := field{name: name, encrypted: encrypted, typ: reflect.TypeFor[json.RawMessage]()}
	var current json.RawMessage
	if err := decode(m.ctx, group, f, rows[0], &current); err != nil {
		return err
	}
	value, err := update(current)
	if err != nil {
		return err
	}
	payload, err := encode(m.ctx, f, value)
	if err != nil {
		return err
	}
	_, err = m.row(group, name).Update(m.ctx, db.Values{"payload": payload, "updated_at": now(m.ctx)})

	return err
}

// Rename renames the setting from to to, in every scope, and returns a
// [*SettingMissingError] if from has no row. Both keys may name different
// groups, to move a setting.
func (m *Migrator) Rename(from, to string) error {
	fromGroup, fromName, err := splitKey(from)
	if err != nil {
		return err
	}
	toGroup, toName, err := splitKey(to)
	if err != nil {
		return err
	}
	if exists, err := db.Table(Table).WhereEq("group", toGroup).WhereEq("name", toName).Exists(m.ctx); err != nil {
		return err
	} else if exists {
		return &SettingExistsError{Key: to}
	}
	renamed, err := db.Table(Table).WhereEq("group", fromGroup).WhereEq("name", fromName).
		Update(m.ctx, db.Values{"group": toGroup, "name": toName, "updated_at": now(m.ctx)})
	if err != nil {
		return err
	}
	if renamed == 0 {
		return &SettingMissingError{Key: from}
	}

	return nil
}

// Delete deletes the setting key in every scope. Deleting a setting that
// has no row does nothing.
func (m *Migrator) Delete(key string) error {
	group, name, err := splitKey(key)
	if err != nil {
		return err
	}
	_, err = db.Table(Table).WhereEq("group", group).WhereEq("name", name).Delete(m.ctx)

	return err
}

// RenameGroup moves every setting of the group from to the group to.
func (m *Migrator) RenameGroup(from, to string) error {
	if from == "" || to == "" || strings.Contains(to, ".") {
		return fmt.Errorf("settings: can't rename the group %q to %q: name both, without dots", from, to)
	}
	_, err := db.Table(Table).WhereEq("group", from).Update(m.ctx, db.Values{"group": to, "updated_at": now(m.ctx)})

	return err
}

// DeleteGroup deletes every setting of the group.
func (m *Migrator) DeleteGroup(group string) error {
	_, err := db.Table(Table).WhereEq("group", group).Delete(m.ctx)

	return err
}

// Lock locks the setting key in m's scope, and returns a
// [*SettingMissingError] if it has no row.
func (m *Migrator) Lock(key string) error {
	return m.setLocked(key, true)
}

// Unlock unlocks the setting key in m's scope.
func (m *Migrator) Unlock(key string) error {
	return m.setLocked(key, false)
}

// setLocked locks or unlocks a setting.
func (m *Migrator) setLocked(key string, locked bool) error {
	group, name, err := splitKey(key)
	if err != nil {
		return err
	}
	exists, err := m.row(group, name).Exists(m.ctx)
	if err != nil {
		return err
	}
	if !exists {
		return &SettingMissingError{Key: key}
	}
	_, err = m.row(group, name).Update(m.ctx, db.Values{"locked": locked, "updated_at": now(m.ctx)})

	return err
}

// SeedDefaults stores the defaults of the group S (from its Defaults
// method, or its zero values) for each of its settings that has no global
// row yet, leaving stored settings alone. Pass it as a migration's Run:
//
//	{Name: "2026_12_15_000001_seed_general_settings", Run: settings.SeedDefaults[GeneralSettings]}
//
// Seeding a group with encrypted settings needs a context that carries the
// application, as the migrate command's does.
func SeedDefaults[S Group](ctx context.Context) error {
	info, err := infoOf[S]()
	if err != nil {
		return err
	}
	existing, err := db.Table(Table).WhereEq("group", info.group).WhereNull("settable_type").WhereNull("settable_id").
		Pluck[string](ctx, "name")
	if err != nil {
		return err
	}
	seeded := make(map[string]bool, len(existing))
	for _, name := range existing {
		seeded[name] = true
	}

	defaults := info.defaults()
	at := now(ctx)
	for _, f := range info.fields {
		if seeded[f.name] {
			continue
		}
		payload, err := encode(ctx, f, defaults.Field(f.index).Interface())
		if err != nil {
			return err
		}
		if err := insert(ctx, info.group, f.name, payload, false, Global, sameKey, at); err != nil {
			return err
		}
	}

	return nil
}
