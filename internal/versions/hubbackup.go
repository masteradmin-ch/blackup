package versions

import (
	"context"
	"encoding/json"
	"errors"
	"strings"
	"time"

	"github.com/masteradmin-ch/blackup/internal/capped"
	"github.com/masteradmin-ch/blackup/internal/invite"
	"github.com/masteradmin-ch/blackup/internal/model"
)

// A member asks its hub for the backups of its pools and changes their
// settings there (Phase-4 spec §4.3 "client side").

// hubBackupTimeout bounds one backup-info or backup-set; a var for tests.
var hubBackupTimeout = 60 * time.Second

// maxHubBackupAnswer bounds what is read of the hub's answer.
const maxHubBackupAnswer = 4 << 20

// HubBackupInfo is the hub's view of the backups of this device's pools.
func (s *Service) HubBackupInfo(ctx context.Context) (model.HubBackupView, error) {
	var v model.HubBackupView
	if err := s.askHub(ctx, model.RemoteRequest{Op: "backup-info"}, &v); err != nil {
		return model.HubBackupView{}, err
	}
	v.Pools = usablePools(v.Pools)
	return v, nil
}

// usablePools leaves out what a hub must not answer: pools without a valid
// ID, and an ID listed twice (the window keys its rows by it).
func usablePools(ps []model.HubBackupPool) []model.HubBackupPool {
	out, seen := []model.HubBackupPool{}, map[string]bool{}
	for _, p := range ps {
		if invite.ValidPoolID(p.PoolID) && !seen[p.PoolID] {
			seen[p.PoolID] = true
			out = append(out, p)
		}
	}
	return out
}

// HubBackupSet changes the settings of one of this device's pools on the
// hub; req.PoolID may also be the pool's name or an ID prefix.
func (s *Service) HubBackupSet(ctx context.Context, req model.HubBackupSetRequest) (model.HubBackupView, error) {
	if req.Patch == (model.BackupSettingsPatch{}) {
		return model.HubBackupView{}, model.Errorf(model.KindUsage, "nothing to set")
	}
	p, err := s.pool(ctx, req.PoolID)
	if err != nil {
		return model.HubBackupView{}, err
	}
	patch := req.Patch
	var v model.HubBackupView
	if err := s.askHub(ctx, model.RemoteRequest{Op: "backup-set", Pool: p.ID, Patch: &patch}, &v); err != nil {
		return model.HubBackupView{}, err
	}
	v.Pools = usablePools(v.Pools)
	return v, nil
}

// askHub sends req to the hub and decodes its JSON answer into out. A hub
// that cannot be asked, or whose answer is unreadable, is "not possible
// right now" (KindConflict, CodeHubUnreachable), not an internal error.
func (s *Service) askHub(ctx context.Context, req model.RemoteRequest, out any) error {
	ctx, cancel := context.WithTimeout(ctx, hubBackupTimeout)
	defer cancel()
	buf := capped.New(maxHubBackupAnswer)
	err := s.hub(ctx, req, buf)
	switch {
	case errors.Is(err, ErrNoHub):
		return model.WithKind(model.KindNotFound, err)
	case errors.Is(err, model.ErrHubUnreachable):
		return model.WithCode(model.KindConflict, model.CodeHubUnreachable, err)
	case err != nil:
		return olderHub(req.Op, err)
	}
	if err := json.Unmarshal(buf.Bytes(), out); err != nil {
		return model.ErrorWithCode(model.KindConflict, model.CodeHubUnreachable, "the hub answered nonsense: %v", err)
	}
	return nil
}

// olderHub turns an older hub's refusal of what it does not know – the
// operation, or a field – into CodeHubUnsupported (spec §4.3 rule
// 5, §8.2); every other error stays as it is.
func olderHub(op string, err error) error {
	msg := err.Error()
	if model.KindOf(err) == model.KindUsage && model.CodeOf(err) == "" &&
		(strings.Contains(msg, `operation "`+op+`" is not allowed`) || strings.Contains(msg, `unknown field "patch"`) || strings.Contains(msg, `unknown field "revision"`)) {
		return model.ErrorWithCode(model.KindConflict, model.CodeHubUnsupported, "the hub runs an older blackup without this feature; update blackup on the hub")
	}
	return err
}
