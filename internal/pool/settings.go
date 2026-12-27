package pool

import (
	"context"

	"github.com/masteradmin-ch/blackup/internal/model"
)

const maxKeepVersionsS = 3650 * 24 * 3600

// SetPoolSettings changes the local settings of a pool (spec §7a.1).
func (m *Manager) SetPoolSettings(_ context.Context, ref string, patch model.PoolSettingsPatch) (model.PoolSettings, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	p, err := m.resolve(ref)
	if err != nil {
		return model.PoolSettings{}, err
	}
	var prevOut *int
	if v := patch.KeepVersionsS; v != nil {
		if *v != 0 && (*v < 3600 || *v > maxKeepVersionsS) {
			return model.PoolSettings{}, model.Errorf(model.KindUsage, "keep-versions must be off or between 1h and 3650d, got %ds", *v)
		}
		keep := *v
		prev := KeepVersions(p)
		prevOut = &prev
		p.KeepVersionsS = &keep
		if err := m.d.Store.Put(p); err != nil {
			return model.PoolSettings{}, err
		}
		m.d.Kick()
	}
	return model.PoolSettings{KeepVersionsS: KeepVersions(p), PreviousKeepVersionsS: prevOut}, nil
}
