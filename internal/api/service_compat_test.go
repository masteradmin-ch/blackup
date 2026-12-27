package api_test

// Compile-time checks that the real services still implement their api
// interfaces. They live in package api_test (not in internal/pool or
// internal/backup) so that those packages never need to import api.
import (
	"github.com/masteradmin-ch/blackup/internal/api"
	"github.com/masteradmin-ch/blackup/internal/backup"
	"github.com/masteradmin-ch/blackup/internal/notify"
	"github.com/masteradmin-ch/blackup/internal/pool"
	"github.com/masteradmin-ch/blackup/internal/versions"
)

var (
	_ api.Service       = (*pool.Manager)(nil)
	_ api.BackupService = (*backup.Manager)(nil)
	_ api.NotifyService = (*notify.Service)(nil)
)

var _ api.VersionService = (*versions.Service)(nil)
