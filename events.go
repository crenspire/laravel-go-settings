package settings

// SettingsSaved is dispatched after [Save] or [Set] stores settings. Its
// listeners run once the write commits, so register one with laravel.Listen
// to react to a change, such as clearing a page cache:
//
//	laravel.Listen(func(ctx context.Context, e settings.SettingsSaved) error {
//		if e.Group != "general" {
//			return nil
//		}
//		return cache.Forget(ctx, "home")
//	})
type SettingsSaved struct {
	// Group is the name of the saved group.
	Group string
	// Scope is who the settings belong to, or [Global].
	Scope Scope
	// Names are the settings that were written. Locked settings that Save
	// skipped aren't among them.
	Names []string
	// Settings is the saved group value, such as a GeneralSettings.
	Settings any
}
