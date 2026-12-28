package pool

import (
	"context"

	"github.com/masteradmin-ch/blackup/internal/gitconf"
	"github.com/masteradmin-ch/blackup/internal/model"
)

// GitSettings and ApplyGitSettings concern the user's Git, not a pool, so
// they do not take m.mu.
func (m *Manager) GitSettings(ctx context.Context) (model.GitSettingsView, error) {
	return gitconf.Read(ctx)
}

func (m *Manager) ApplyGitSettings(ctx context.Context) (model.GitSettingsView, error) {
	return gitconf.Apply(ctx)
}
