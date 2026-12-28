package pool

// UpdateCheckOn reports whether the daily look for a new release is on.
func (m *Manager) UpdateCheckOn() bool {
	m.mu.Lock()
	defer m.mu.Unlock()
	return m.cfg.UpdateCheckOn()
}

// SetUpdateCheck switches it. The manager does it since it owns config.json.
func (m *Manager) SetUpdateCheck(on bool) error {
	m.mu.Lock()
	defer m.mu.Unlock()
	cfg := m.cfg
	cfg.UpdateCheck = &on
	if on {
		cfg.UpdateCheck = nil // the default; also keeps the file readable for a version before v0.6
	}
	if err := cfg.Save(m.d.ConfigPath); err != nil {
		return err
	}
	m.cfg = cfg
	return nil
}
