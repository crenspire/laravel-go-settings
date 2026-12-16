package settings

import (
	"context"
	"encoding/json"
	"flag"
	"slices"
	"strings"

	laravel "go.laravel.com"
	"go.laravel.com/console"
	"go.laravel.com/db"
)

// ListCommand is settings:list, which prints the stored settings with their
// scope, whether they're locked, and their JSON. Encrypted settings of the
// groups in Config.Groups show as (encrypted), and their settings without a
// row show their default:
//
//	laravel settings:list
//	laravel settings:list --group=general
type ListCommand struct {
	group string
}

// Name returns settings:list.
func (*ListCommand) Name() string { return "settings:list" }

// Description describes the command.
func (*ListCommand) Description() string { return "List the stored settings" }

// Flags declares --group.
func (l *ListCommand) Flags(flags *flag.FlagSet) {
	flags.StringVar(&l.group, "group", "", "Only list the settings of this `group`")
}

// listed is a row of the settings table, as settings:list reads it.
type listed struct {
	Group        string  `db:"group"`
	Name         string  `db:"name"`
	Payload      string  `db:"payload"`
	Locked       bool    `db:"locked"`
	SettableType *string `db:"settable_type"`
	SettableID   any     `db:"settable_id"`
}

// scope returns the row's scope.
func (l listed) scope() Scope {
	if l.SettableType == nil {
		return Global
	}

	return Scope{Type: *l.SettableType, ID: l.SettableID}
}

// Run prints the settings.
func (l *ListCommand) Run(ctx context.Context, c *console.Console) error {
	p := From(ctx)
	q := db.Table(Table).Select("group", "name", "payload", "locked", "settable_type", "settable_id")
	if l.group != "" {
		q = q.WhereEq("group", l.group)
	}
	found, err := q.OrderBy("group").OrderBy("settable_type").OrderBy("settable_id").OrderBy("name").Get[listed](ctx)
	if err != nil {
		return err
	}

	rows := make([][]string, 0, len(found))
	present := map[string]bool{}
	for _, row := range found {
		value := row.Payload
		if info, ok := p.definition(row.Group); ok {
			if f, ok := info.field(row.Name); ok && f.encrypted {
				value = "(encrypted)"
			}
		}
		scope := row.scope()
		if scope.IsGlobal() {
			present[row.Group+"."+row.Name] = true
		}
		rows = append(rows, []string{row.Group, row.Name, scope.String(), yesNo(row.Locked), shorten(value)})
	}

	for _, def := range p.cfg.Groups {
		if def.info == nil || def.err != nil || (l.group != "" && def.info.group != l.group) {
			continue
		}
		defaults := def.info.defaults()
		for _, f := range def.info.fields {
			if present[def.info.group+"."+f.name] {
				continue
			}
			value := "(encrypted)"
			if !f.encrypted {
				encoded, err := json.Marshal(defaults.Field(f.index).Interface())
				if err != nil {
					return err
				}
				value = string(encoded)
			}
			rows = append(rows, []string{def.info.group, f.name, "default", "no", shorten(value)})
		}
	}

	if len(rows) == 0 {
		c.Info("There are no settings yet.")

		return nil
	}
	slices.SortStableFunc(rows, func(a, b []string) int {
		return strings.Compare(a[0], b[0])
	})
	c.Table([]string{"Group", "Name", "Scope", "Locked", "Value"}, rows)

	return nil
}

// yesNo returns "yes" or "no".
func yesNo(b bool) string {
	if b {
		return "yes"
	}

	return "no"
}

// shorten cuts long values for the table.
func shorten(value string) string {
	const limit = 60
	if runes := []rune(value); len(runes) > limit {
		return string(runes[:limit-1]) + "…"
	}

	return value
}

// ClearCacheCommand is settings:clear-cache, which forgets the cached values
// of every group and scope in the settings table and of the groups in
// Config.Groups, or of one group:
//
//	laravel settings:clear-cache
//	laravel settings:clear-cache general
type ClearCacheCommand struct{}

// Name returns settings:clear-cache.
func (*ClearCacheCommand) Name() string { return "settings:clear-cache" }

// Description describes the command.
func (*ClearCacheCommand) Description() string { return "Forget the cached settings" }

// Arguments describes the optional group.
func (*ClearCacheCommand) Arguments() []laravel.Argument {
	return []laravel.Argument{{Name: "group", Description: "Only forget this group's settings"}}
}

// Run forgets the cached settings.
func (*ClearCacheCommand) Run(ctx context.Context, c *console.Console) error {
	p := From(ctx)
	if !p.cfg.CacheEnabled {
		c.Info("The settings cache is off (SETTINGS_CACHE_ENABLED), so there is nothing to clear.")

		return nil
	}
	group := ""
	if len(c.Args) > 0 {
		group = c.Args[0]
	}
	forgotten, err := p.ClearCache(ctx, group)
	if err != nil {
		return err
	}
	c.Successf("Forgot the cached settings of %d group(s).", forgotten)

	return nil
}

// cachedScope is a group and scope of the settings table, as ClearCache
// reads it.
type cachedScope struct {
	Group        string  `db:"group"`
	SettableType *string `db:"settable_type"`
	SettableID   any     `db:"settable_id"`
}

// ClearCache forgets the cached values of every group and scope that has
// rows in the settings table, and of the global values of the groups in
// Config.Groups. A non-empty group limits it to that group. It returns how
// many cache keys it forgot.
func (s *Settings) ClearCache(ctx context.Context, group string) (int, error) {
	if !s.cfg.CacheEnabled {
		return 0, nil
	}
	q := db.Table(Table).Select("group", "settable_type", "settable_id").Distinct()
	if group != "" {
		q = q.WhereEq("group", group)
	}
	found, err := q.Get[cachedScope](ctx)
	if err != nil {
		return 0, err
	}

	keys := map[string]bool{}
	forget := func(group string, scope Scope) error {
		key := s.cacheKey(group, scope)
		if keys[key] {
			return nil
		}
		keys[key] = true

		return s.cacheFor(ctx).Forget(ctx, key)
	}
	for _, row := range found {
		scope := Global
		if row.SettableType != nil {
			scope = Scope{Type: *row.SettableType, ID: row.SettableID}
		}
		if err := forget(row.Group, scope); err != nil {
			return 0, err
		}
	}
	for _, def := range s.cfg.Groups {
		if def.info != nil && def.err == nil && (group == "" || def.info.group == group) {
			if err := forget(def.info.group, Global); err != nil {
				return 0, err
			}
		}
	}

	return len(keys), nil
}
