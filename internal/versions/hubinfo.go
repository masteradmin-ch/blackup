package versions

import (
	"context"
	"strings"
	"unicode"

	"github.com/masteradmin-ch/blackup/internal/model"
	"github.com/masteradmin-ch/blackup/internal/update"
	"github.com/masteradmin-ch/blackup/internal/version"
)

// maxHubVersion bounds the hub's version text (it is untrusted).
const maxHubVersion = 40

// HubInfo asks the hub which version it runs. A hub before v0.6 does not
// know the question: CodeHubUnsupported.
func (s *Service) HubInfo(ctx context.Context) (model.HubInfoView, error) {
	var v model.HubInfoView
	if err := s.askHub(ctx, model.RemoteRequest{Op: "info"}, &v); err != nil {
		return model.HubInfoView{}, err
	}
	text := []rune(strings.Map(func(r rune) rune {
		if unicode.IsControl(r) || unicode.Is(unicode.Cf, r) {
			return -1
		}
		return r
	}, v.Version))
	v.Version = string(text[:min(len(text), maxHubVersion)])
	v.Older = update.Newer(v.Version, version.Version)
	return v, nil
}
