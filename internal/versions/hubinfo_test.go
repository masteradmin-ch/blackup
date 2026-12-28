package versions

import (
	"context"
	"fmt"
	"io"
	"strings"
	"testing"

	"github.com/masteradmin-ch/blackup/internal/model"
	"github.com/masteradmin-ch/blackup/internal/version"
)

func TestHubInfo(t *testing.T) {
	defer func(v string) { version.Version = v }(version.Version)
	version.Version = "v0.7.0"
	for _, tc := range []struct {
		answer, want string
		older        bool
	}{
		{`{"version":"v0.6.0"}`, "v0.6.0", true},
		{`{"version":"v0.7.0"}`, "v0.7.0", false},
		{`{"version":"v0.8.0","older":true}`, "v0.8.0", false}, // the hub does not decide that
		{`{"version":"dev"}`, "dev", false},
		{`{"version":"v1\u001b[31m\u202e` + strings.Repeat("x", 60) + `"}`, "v1[31m" + strings.Repeat("x", 34), false},
	} {
		s, calls := hubBackupEnv(t, func(_ model.RemoteRequest, w io.Writer) error { _, err := io.WriteString(w, tc.answer); return err })
		v, err := s.HubInfo(context.Background())
		if err != nil || v != (model.HubInfoView{Version: tc.want, Older: tc.older}) || (*calls)[0].Op != "info" {
			t.Errorf("%s: %+v %v", tc.answer, v, err)
		}
	}
}

func TestHubInfoErrors(t *testing.T) {
	for want, answer := range map[string]error{
		model.CodeHubUnsupported: model.Errorf(model.KindUsage, `operation "info" is not allowed`),
		model.CodeHubUnreachable: fmt.Errorf("%w: timeout", model.ErrHubUnreachable),
	} {
		s, _ := hubBackupEnv(t, func(model.RemoteRequest, io.Writer) error { return answer })
		if _, err := s.HubInfo(context.Background()); model.CodeOf(err) != want {
			t.Errorf("%v: %v", answer, err)
		}
	}
}
