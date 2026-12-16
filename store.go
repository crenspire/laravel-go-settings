package settings

import (
	"context"
	"time"

	"go.laravel.com/cache"
	"go.laravel.com/date"
	"go.laravel.com/db"
)

// stored is one row of the settings table, as the package reads it.
type stored struct {
	Name    string `db:"name" json:"name"`
	Payload string `db:"payload" json:"payload"`
	Locked  bool   `db:"locked" json:"locked"`
}

// rows returns the stored settings of group in scope by name, from the
// cache when it is on.
func (s *Settings) rows(ctx context.Context, group string, scope Scope) (map[string]stored, error) {
	if !s.cfg.CacheEnabled {
		return s.fetch(ctx, group, scope)
	}

	return s.cacheFor(ctx).Remember(ctx, s.cacheKey(group, scope), s.cfg.CacheTTL, func(ctx context.Context) (map[string]stored, error) {
		return s.fetch(ctx, group, scope)
	})
}

// fetch reads the stored settings of group in scope from the database.
func (s *Settings) fetch(ctx context.Context, group string, scope Scope) (map[string]stored, error) {
	q := db.Table(Table).Select("name", "payload", "locked").WhereEq("group", group)
	found, err := whereScope(q, scope, s.cfg.key).Get[stored](ctx)
	if err != nil {
		return nil, err
	}
	byName := make(map[string]stored, len(found))
	for _, row := range found {
		byName[row.Name] = row
	}

	return byName, nil
}

// write is one setting for [Settings.write] to store.
type write struct {
	name    string
	payload string
}

// write stores each of writes as a setting of group in scope, inserting the
// rows that don't exist. It skips locked settings when skipLocked is set,
// and otherwise fails with a [*LockedError] before writing anything. It
// returns the names it wrote, and forgets the group's cached values once the
// transaction commits.
func (s *Settings) write(ctx context.Context, group string, scope Scope, writes []write, skipLocked bool) ([]string, error) {
	var written []string
	err := db.Transaction(ctx, func(ctx context.Context) error {
		existing, err := s.fetch(ctx, group, scope)
		if err != nil {
			return err
		}
		if !skipLocked {
			for _, w := range writes {
				if existing[w.name].Locked {
					return &LockedError{Group: group, Name: w.name, Scope: scope}
				}
			}
		}

		at := now(ctx)
		for _, w := range writes {
			row, ok := existing[w.name]
			switch {
			case ok && row.Locked:
				continue
			case ok:
				if row.Payload != w.payload {
					q := whereScope(db.Table(Table).WhereEq("group", group).WhereEq("name", w.name), scope, s.cfg.key)
					if _, err := q.Update(ctx, db.Values{"payload": w.payload, "updated_at": at}); err != nil {
						return err
					}
				}
			default:
				if err := insert(ctx, group, w.name, w.payload, false, scope, s.cfg.key, at); err != nil {
					return err
				}
			}
			written = append(written, w.name)
		}

		return db.AfterCommit(ctx, func(ctx context.Context) error {
			return s.forget(ctx, group, scope)
		})
	})

	return written, err
}

// insert adds a setting's row.
func insert(ctx context.Context, group, name, payload string, locked bool, scope Scope, key func(any) any, at time.Time) error {
	values := db.Values{
		"group":      group,
		"name":       name,
		"payload":    payload,
		"locked":     locked,
		"created_at": at,
		"updated_at": at,
	}
	for column, value := range scopeValues(scope, key) {
		values[column] = value
	}

	return db.Table(Table).Insert(ctx, values)
}

// cacheKey returns the cache key of group's values in scope.
func (s *Settings) cacheKey(group string, scope Scope) string {
	key := s.cfg.CachePrefix + ":" + group
	if !scope.IsGlobal() {
		key += ":" + scope.Type + ":" + keyString(s.cfg.key(scope.ID))
	}

	return key
}

// forget forgets the cached values of group in scope, when the cache is on.
func (s *Settings) forget(ctx context.Context, group string, scope Scope) error {
	if !s.cfg.CacheEnabled {
		return nil
	}

	return s.cacheFor(ctx).Forget(ctx, s.cacheKey(group, scope))
}

// cacheFor returns the cache that keeps the package's values, resolved
// against ctx's application.
func (s *Settings) cacheFor(ctx context.Context) *cache.Cache {
	if s.cfg.CacheStore != "" {
		return cache.Use(s.cfg.CacheStore)
	}

	return cache.From(ctx)
}

// now returns the time on ctx's application clock, or the system's time for
// a context without one, such as the context laraveltest.RefreshDatabase
// runs migrations with.
func now(ctx context.Context) (t time.Time) {
	defer func() {
		if recover() != nil {
			t = time.Now()
		}
	}()

	return date.Now(ctx)
}
