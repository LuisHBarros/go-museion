package settings

// The actions of this module in the audit log. Their detail has the names of the settings
// that changed, never their values, or the target of a move, or "force" for a cleanup.
const (
	actionSetOptions = "set_server_options"
	actionSetStorage = "set_storage"
	actionStartMove  = "start_move"
	actionCancelMove = "cancel_move"
	actionCleanup    = "start_cleanup"
)

// change is a setting, by its name in the requests, and whether it changed.
type change struct {
	name    string
	changed bool
}

func names(changes []change) []string {
	var out []string
	for _, c := range changes {
		if c.changed {
			out = append(out, c.name)
		}
	}
	return out
}

// changedStorage returns the names of the settings that differ between old and in. inUse
// is the backend that new files go to until in is applied: saving the same settings again
// can change it, after a problem at startup.
func changedStorage(old, in StorageSettings, inUse string) []string {
	return names([]change{
		{"active_backend", old.ActiveBackend != in.ActiveBackend || inUse != in.ActiveBackend},
		{s3BucketField, old.S3.Bucket != in.S3.Bucket},
		{"s3.region", old.S3.Region != in.S3.Region},
		{"s3.endpoint", old.S3.Endpoint != in.S3.Endpoint},
		{"s3.prefix", old.S3.Prefix != in.S3.Prefix},
		{"s3.path_style", old.S3.PathStyle != in.S3.PathStyle},
	})
}

// changedOptions returns the names of the server options that differ between old and in.
func changedOptions(old, in *SavedServerOptions) []string {
	return names([]change{
		{"server_name", old.ServerName != in.ServerName},
		{"registration_mode", old.RegistrationMode != in.RegistrationMode},
		{"upload_max_mb", nullInt(old.UploadMaxMB) != nullInt(in.UploadMaxMB)},
		{"scan_interval_minutes", nullInt(old.ScanIntervalMinutes) != nullInt(in.ScanIntervalMinutes)},
		{"session_ttl_hours", old.SessionTTLHours != in.SessionTTLHours},
		{"login_max_attempts", old.LoginMaxAttempts != in.LoginMaxAttempts},
		{"login_lockout_minutes", old.LoginLockoutMinutes != in.LoginLockoutMinutes},
		{"cleanup_interval_hours", old.CleanupIntervalHours != in.CleanupIntervalHours},
		{"comic_memory_mb", old.ComicMemoryMB != in.ComicMemoryMB},
	})
}
