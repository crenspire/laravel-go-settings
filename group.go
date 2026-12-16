package settings

import (
	"fmt"
	"reflect"
	"slices"
	"strings"
	"sync"

	"go.laravel.com/str"
)

// Group is a settings group: a struct whose exported fields are its
// settings. Group returns the group's name, which every row of the group
// stores in the settings table's group column. Declare it on the value, not
// on a pointer:
//
//	func (GeneralSettings) Group() string { return "general" }
//
// Each exported field is one setting, named by its settings tag, else by its
// json tag, else by the snake_case form of its name. Values are stored as
// JSON, so a field may be any type that encoding/json encodes and decodes.
// Tag options change how a setting is kept:
//
//	SiteName string `settings:"name"`            // stored as "name"
//	APIKey   string `json:"api_key" settings:",encrypted"` // encrypted with APP_KEY
//	Cache    string `settings:"-"`               // not a setting
//
// A group may also declare Defaults, which returns the values of settings
// that have no row yet, and Rules (on the pointer), which [Save] and [Set]
// check with validation.Validate before they write.
type Group interface {
	Group() string
}

// Definition is a settings group listed in Config.Groups. Make one with
// [Define].
type Definition struct {
	info *groupInfo
	err  error
}

// Define returns the Definition of the settings group S, for Config.Groups:
//
//	cfg.Groups = []settings.Definition{
//		settings.Define[GeneralSettings](),
//		settings.Define[MailSettings](),
//	}
func Define[S Group]() Definition {
	info, err := infoOf[S]()

	return Definition{info: info, err: err}
}

// Name returns the group's name, or "" for an invalid Definition.
func (d Definition) Name() string {
	if d.info == nil {
		return ""
	}

	return d.info.group
}

// Names returns the names of the group's settings in field order.
func (d Definition) Names() []string {
	if d.info == nil {
		return nil
	}
	names := make([]string, len(d.info.fields))
	for i, f := range d.info.fields {
		names[i] = f.name
	}

	return names
}

// field is one setting of a group: a field of the group's struct.
type field struct {
	name      string
	index     int
	typ       reflect.Type
	encrypted bool
}

// groupInfo describes a group's struct.
type groupInfo struct {
	group  string
	typ    reflect.Type
	fields []field
	// defaults returns the group's Defaults, or its zero value, as a
	// fresh reflect value of typ.
	defaults func() reflect.Value
}

// field returns the setting called name.
func (g *groupInfo) field(name string) (field, bool) {
	i := slices.IndexFunc(g.fields, func(f field) bool { return f.name == name })
	if i < 0 {
		return field{}, false
	}

	return g.fields[i], true
}

// groupInfos caches infoOf by type.
var groupInfos sync.Map

// infoOf returns the description of S, computing it once.
func infoOf[S Group]() (*groupInfo, error) {
	t := reflect.TypeFor[S]()
	if cached, ok := groupInfos.Load(t); ok {
		return cached.(*groupInfo), nil
	}
	info, err := describe[S](t)
	if err != nil {
		return nil, err
	}
	cached, _ := groupInfos.LoadOrStore(t, info)

	return cached.(*groupInfo), nil
}

// describe reads S's group name, settings, and defaults.
func describe[S Group](t reflect.Type) (*groupInfo, error) {
	if t.Kind() != reflect.Struct {
		return nil, fmt.Errorf("settings: %s isn't a struct: a settings group is a struct whose fields are its settings, with a Group method on the value", t)
	}
	var zero S
	info := &groupInfo{group: strings.TrimSpace(zero.Group()), typ: t}
	if info.group == "" {
		return nil, fmt.Errorf("settings: %s.Group returns an empty name: return the group's name, such as \"general\"", t)
	}
	if strings.Contains(info.group, ".") {
		return nil, fmt.Errorf("settings: the group name %q of %s has a dot, which separates groups from settings in migrations: use another name", info.group, t)
	}

	for i := range t.NumField() {
		f := t.Field(i)
		if !f.IsExported() {
			continue
		}
		name, options, _ := strings.Cut(f.Tag.Get("settings"), ",")
		if name == "-" {
			continue
		}
		if name == "" {
			jsonName, _, _ := strings.Cut(f.Tag.Get("json"), ",")
			if jsonName == "-" && f.Tag.Get("settings") == "" {
				continue
			}
			if jsonName != "-" {
				name = jsonName
			}
		}
		if name == "" {
			name = str.Snake(f.Name)
		}
		if _, ok := info.field(name); ok {
			return nil, fmt.Errorf("settings: %s has two settings named %q: give one of them another name with a settings tag", t, name)
		}
		info.fields = append(info.fields, field{
			name:      name,
			index:     i,
			typ:       f.Type,
			encrypted: slices.Contains(strings.Split(options, ","), "encrypted"),
		})
	}
	if len(info.fields) == 0 {
		return nil, fmt.Errorf("settings: %s has no settings: give it exported fields", t)
	}

	info.defaults = func() reflect.Value {
		var s S
		if d, ok := any(s).(interface{ Defaults() S }); ok {
			s = d.Defaults()
		} else if d, ok := any(&s).(interface{ Defaults() S }); ok {
			s = d.Defaults()
		}

		return reflect.ValueOf(&s).Elem()
	}

	return info, nil
}
