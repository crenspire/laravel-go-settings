package settings

import (
	"context"
	"encoding/json"
	"fmt"
	"reflect"

	"go.laravel.com/db"
	"go.laravel.com/event"
	"go.laravel.com/validation"
	"go.laravel.com/web"
)

// Get loads the settings group S: each setting's stored value, or its
// default from S's Defaults method (or its zero value) when it has no row:
//
//	general, err := settings.Get[GeneralSettings](r)
//
// Pass a [Scope] to load a model's settings instead of the application's.
// With Config.InheritGlobal on, a model's missing settings come from the
// application's global settings before the defaults:
//
//	prefs, err := settings.Get[UserPreferences](r, settings.For(user))
func Get[S Group](ctx context.Context, scope ...Scope) (S, error) {
	var zero S
	info, err := infoOf[S]()
	if err != nil {
		return zero, err
	}
	sc, err := scopeArg(scope)
	if err != nil {
		return zero, err
	}
	p := From(ctx)

	v := info.defaults()
	if !sc.IsGlobal() && p.cfg.InheritGlobal {
		if err := p.apply(ctx, info, v, Global); err != nil {
			return zero, err
		}
	}
	if err := p.apply(ctx, info, v, sc); err != nil {
		return zero, err
	}

	return v.Interface().(S), nil
}

// apply decodes the stored settings of info's group in scope into v.
func (s *Settings) apply(ctx context.Context, info *groupInfo, v reflect.Value, scope Scope) error {
	rows, err := s.rows(ctx, info.group, scope)
	if err != nil {
		return err
	}
	for _, f := range info.fields {
		row, ok := rows[f.name]
		if !ok {
			continue
		}
		value := reflect.New(f.typ)
		if err := decode(ctx, info.group, f, row.Payload, value.Interface()); err != nil {
			return err
		}
		v.Field(f.index).Set(value.Elem())
	}

	return nil
}

// Save stores every setting of the group value s, skipping settings that
// are locked, and dispatches [SettingsSaved]:
//
//	general.SiteName = "Acme Inc."
//	err := settings.Save(r, general)
//
// When *S has a Rules method, Save checks s with validation.Validate first
// and returns a *web.InputError listing the failures, which web.Fail turns
// into a 422 or a redirect back with the errors. Saving forgets the group's
// cached values once the write commits.
func Save[S Group](ctx context.Context, s S, scope ...Scope) error {
	info, err := infoOf[S]()
	if err != nil {
		return err
	}
	sc, err := scopeArg(scope)
	if err != nil {
		return err
	}
	if err := check(ctx, &s); err != nil {
		return err
	}

	v := reflect.ValueOf(s)
	writes := make([]write, 0, len(info.fields))
	for _, f := range info.fields {
		payload, err := encode(ctx, f, v.Field(f.index).Interface())
		if err != nil {
			return err
		}
		writes = append(writes, write{name: f.name, payload: payload})
	}

	written, err := From(ctx).write(ctx, info.group, sc, writes, true)
	if err != nil {
		return err
	}

	return saved(ctx, info, sc, written, s)
}

// Set stores one setting of the group S, given by its stored name, and
// dispatches [SettingsSaved]:
//
//	err := settings.Set[GeneralSettings](r, "site_name", "Acme Inc.")
//
// value must encode to JSON that decodes into the setting's field. Set
// returns an [*UnknownSettingError] for a name S doesn't have, and a
// [*LockedError] for a locked setting. When *S has a Rules method, Set
// checks the whole group with the new value first, as [Save] does.
func Set[S Group](ctx context.Context, name string, value any, scope ...Scope) error {
	info, err := infoOf[S]()
	if err != nil {
		return err
	}
	f, ok := info.field(name)
	if !ok {
		return &UnknownSettingError{Group: info.group, Name: name}
	}
	sc, err := scopeArg(scope)
	if err != nil {
		return err
	}

	current, err := Get[S](ctx, sc)
	if err != nil {
		return err
	}
	raw, err := json.Marshal(value)
	if err != nil {
		return fmt.Errorf("settings: the value of %s.%s doesn't encode as JSON: %w", info.group, name, err)
	}
	typed := reflect.New(f.typ)
	if err := json.Unmarshal(raw, typed.Interface()); err != nil {
		return fmt.Errorf("settings: %s.%s is a %s, which %s can't be stored as: %w", info.group, name, f.typ, raw, err)
	}
	reflect.ValueOf(&current).Elem().Field(f.index).Set(typed.Elem())
	if err := check(ctx, &current); err != nil {
		return err
	}

	payload, err := encode(ctx, f, typed.Elem().Interface())
	if err != nil {
		return err
	}
	written, err := From(ctx).write(ctx, info.group, sc, []write{{name: name, payload: payload}}, false)
	if err != nil {
		return err
	}

	return saved(ctx, info, sc, written, current)
}

// check validates s with its Rules method, if *S has one.
func check[S Group](ctx context.Context, s *S) error {
	if _, ok := any(s).(interface{ Rules() validation.Rules }); !ok {
		return nil
	}
	failed, err := validation.Validate(ctx, s)
	if err != nil {
		return err
	}
	if len(failed) > 0 {
		return &web.InputError{Fields: failed}
	}

	return nil
}

// saved dispatches SettingsSaved for the settings written.
func saved(ctx context.Context, info *groupInfo, scope Scope, written []string, s any) error {
	if len(written) == 0 {
		return nil
	}

	return event.Dispatch(ctx, SettingsSaved{Group: info.group, Scope: scope, Names: written, Settings: s})
}

// Lock locks the setting called name of the group S, so [Save] skips it and
// [Set] refuses to change it. A setting without a row gets one holding its
// current value:
//
//	err := settings.Lock[GeneralSettings](r, "site_name")
func Lock[S Group](ctx context.Context, name string, scope ...Scope) error {
	return setLocked[S](ctx, name, true, scope)
}

// Unlock unlocks the setting called name of the group S.
func Unlock[S Group](ctx context.Context, name string, scope ...Scope) error {
	return setLocked[S](ctx, name, false, scope)
}

// setLocked locks or unlocks a setting.
func setLocked[S Group](ctx context.Context, name string, locked bool, scope []Scope) error {
	info, err := infoOf[S]()
	if err != nil {
		return err
	}
	f, ok := info.field(name)
	if !ok {
		return &UnknownSettingError{Group: info.group, Name: name}
	}
	sc, err := scopeArg(scope)
	if err != nil {
		return err
	}
	p := From(ctx)

	current, err := Get[S](ctx, sc)
	if err != nil {
		return err
	}
	payload, err := encode(ctx, f, reflect.ValueOf(current).Field(f.index).Interface())
	if err != nil {
		return err
	}

	return db.Transaction(ctx, func(ctx context.Context) error {
		existing, err := p.fetch(ctx, info.group, sc)
		if err != nil {
			return err
		}
		at := now(ctx)
		if row, ok := existing[name]; ok {
			if row.Locked != locked {
				q := whereScope(db.Table(Table).WhereEq("group", info.group).WhereEq("name", name), sc, p.cfg.key)
				if _, err := q.Update(ctx, db.Values{"locked": locked, "updated_at": at}); err != nil {
					return err
				}
			}
		} else if locked {
			if err := insert(ctx, info.group, name, payload, true, sc, p.cfg.key, at); err != nil {
				return err
			}
		}

		return db.AfterCommit(ctx, func(ctx context.Context) error {
			return p.forget(ctx, info.group, sc)
		})
	})
}

// IsLocked reports whether the setting called name of the group S is
// locked.
func IsLocked[S Group](ctx context.Context, name string, scope ...Scope) (bool, error) {
	locked, err := LockedNames[S](ctx, scope...)
	if err != nil {
		return false, err
	}
	for _, n := range locked {
		if n == name {
			return true, nil
		}
	}

	return false, nil
}

// LockedNames returns the names of the locked settings of the group S.
func LockedNames[S Group](ctx context.Context, scope ...Scope) ([]string, error) {
	info, err := infoOf[S]()
	if err != nil {
		return nil, err
	}
	sc, err := scopeArg(scope)
	if err != nil {
		return nil, err
	}
	rows, err := From(ctx).rows(ctx, info.group, sc)
	if err != nil {
		return nil, err
	}
	var locked []string
	for _, f := range info.fields {
		if rows[f.name].Locked {
			locked = append(locked, f.name)
		}
	}

	return locked, nil
}

// Forget forgets the cached values of the group S, so the next [Get] reads
// the database. Saving through the package forgets them already; call
// Forget after changing the settings table some other way.
func Forget[S Group](ctx context.Context, scope ...Scope) error {
	info, err := infoOf[S]()
	if err != nil {
		return err
	}
	sc, err := scopeArg(scope)
	if err != nil {
		return err
	}

	return From(ctx).forget(ctx, info.group, sc)
}
