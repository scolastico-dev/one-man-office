package api

// SettingsReload reports settings files ignored after a reload. The last
// valid content of each broken file remains active.
type SettingsReload struct {
	Errors []FileError `json:"errors"`
}
