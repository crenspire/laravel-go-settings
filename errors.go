package settings

import (
	"fmt"
	"net/http"
)

// LockedError is returned by [Set] for a locked setting.
type LockedError struct {
	// Group is the setting's group.
	Group string
	// Name is the setting's name.
	Name string
	// Scope is who the setting belongs to.
	Scope Scope
}

// Error describes the locked setting.
func (e *LockedError) Error() string {
	return fmt.Sprintf("settings: %s.%s is locked for %s, so it can't be changed: unlock it first", e.Group, e.Name, e.Scope)
}

// StatusCode returns 423 Locked.
func (*LockedError) StatusCode() int { return http.StatusLocked }

// UnknownSettingError is returned for a setting name that the group's
// struct doesn't have.
type UnknownSettingError struct {
	// Group is the group's name.
	Group string
	// Name is the unknown setting's name.
	Name string
}

// Error names the unknown setting.
func (e *UnknownSettingError) Error() string {
	return fmt.Sprintf("settings: the group %s has no setting named %q", e.Group, e.Name)
}

// StatusCode returns 404 Not Found.
func (*UnknownSettingError) StatusCode() int { return http.StatusNotFound }

// SettingExistsError is returned by [Migrator.Add] for a setting that
// already has a row.
type SettingExistsError struct {
	// Key is the setting's group and name, such as "general.site_name".
	Key string
}

// Error names the setting.
func (e *SettingExistsError) Error() string {
	return fmt.Sprintf("settings: the setting %s already exists: use Update to change its value", e.Key)
}

// SettingMissingError is returned by [Migrator] methods for a setting that
// has no row.
type SettingMissingError struct {
	// Key is the setting's group and name, such as "general.site_name".
	Key string
}

// Error names the setting.
func (e *SettingMissingError) Error() string {
	return fmt.Sprintf("settings: the setting %s doesn't exist", e.Key)
}
