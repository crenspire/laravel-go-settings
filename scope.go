package settings

import (
	"fmt"

	"go.laravel.com/db"
	"go.laravel.com/model"
)

// Scope names who a group's settings belong to: the application as a whole
// (the zero Scope, [Global]), or one model, such as a user or a tenant. Make
// a model's Scope with [For], and pass it last to [Get], [Save], [Set], and
// the other functions:
//
//	prefs, err := settings.Get[UserPreferences](r, settings.For(user))
//
// Scoped rows store the model's morph name in settable_type and its key in
// settable_id.
type Scope struct {
	// Type is the model's morph name, such as "user".
	Type string
	// ID is the model's primary key.
	ID any
}

// Global is the application's own settings, which belong to no model.
var Global = Scope{}

// For returns the Scope of model m: its morph name (model.MorphName) and its
// primary key.
func For[M any](m *M) Scope {
	return Scope{Type: model.MorphName[M](), ID: model.Keys([]M{*m})[0]}
}

// ScopeOf returns the Scope of the model with morph name typ and key id, for
// when you have a model's key but not the model.
func ScopeOf(typ string, id any) Scope {
	return Scope{Type: typ, ID: id}
}

// IsGlobal reports whether s is the application's global scope.
func (s Scope) IsGlobal() bool {
	return s.Type == "" && s.ID == nil
}

// String returns "global", or the scope's type and key, such as "user:42".
func (s Scope) String() string {
	if s.IsGlobal() {
		return "global"
	}

	return s.Type + ":" + keyString(s.ID)
}

// scopeArg returns the optional scope argument of the package's functions.
func scopeArg(scopes []Scope) (Scope, error) {
	switch len(scopes) {
	case 0:
		return Global, nil
	case 1:
		s := scopes[0]
		if !s.IsGlobal() && (s.Type == "" || s.ID == nil) {
			return Global, fmt.Errorf("settings: the scope %#v names a model type without a key, or a key without a type: make it with settings.For", s)
		}
		return s, nil
	}

	return Global, fmt.Errorf("settings: pass at most one scope, not %d", len(scopes))
}

// key returns id as the settable_id column stores it: as text for
// KeyString, and unchanged otherwise.
func (cfg Config) key(id any) any {
	if cfg.KeyType != KeyString || id == nil {
		return id
	}

	return keyString(id)
}

// keyString returns id as text.
func keyString(id any) string {
	switch id := id.(type) {
	case string:
		return id
	case []byte:
		return string(id)
	case fmt.Stringer:
		return id.String()
	}

	return fmt.Sprint(id)
}

// whereScope narrows q to the rows of scope.
func whereScope(q *db.Query, scope Scope, key func(any) any) *db.Query {
	if scope.IsGlobal() {
		return q.WhereNull("settable_type").WhereNull("settable_id")
	}

	return q.WhereEq("settable_type", scope.Type).WhereEq("settable_id", key(scope.ID))
}

// scopeValues returns the settable columns of a row in scope.
func scopeValues(scope Scope, key func(any) any) db.Values {
	if scope.IsGlobal() {
		return db.Values{"settable_type": nil, "settable_id": nil}
	}

	return db.Values{"settable_type": scope.Type, "settable_id": key(scope.ID)}
}

// sameKey is the key conversion of contexts that don't know the key type,
// such as migrations: it binds IDs unchanged.
func sameKey(id any) any { return id }
