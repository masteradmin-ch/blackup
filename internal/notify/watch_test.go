package notify

import (
	"context"
	"io"
	"path/filepath"
	"sync/atomic"
	"testing"

	"github.com/masteradmin-ch/blackup/internal/model"
)

func TestCenterReportsChanges(t *testing.T) {
	c := newCenter(filepath.Join(t.TempDir(), "alarms.jsonl"), newClock().Now, &sink{}, quiet())
	var n atomic.Int32
	c.SetOnChange(func() { n.Add(1) })
	c.Sync("t:", map[string]model.AlarmCondition{"t:x": {Severity: model.SeverityAlarm, Title: "x"}})
	raised := n.Load()
	if raised == 0 {
		t.Fatal("raise not reported")
	}
	if _, err := c.AckAll(); err != nil {
		t.Fatal(err)
	}
	acked := n.Load()
	if acked <= raised {
		t.Fatal("ack not reported")
	}
	c.Sync("t:", nil)
	if n.Load() <= acked {
		t.Fatal("resolve not reported")
	}
	c.Sync("t:", nil) // nothing changed
	before := n.Load()
	c.Sync("t:", nil)
	if n.Load() != before {
		t.Fatal("a Sync without change must not report")
	}
}

func TestLocalAlarmsNeverAskTheHub(t *testing.T) {
	var asked atomic.Bool
	s, err := NewService(Deps{Dir: filepath.Join(t.TempDir(), "n"), Now: newClock().Now, Log: quiet(),
		Hub: func(context.Context, model.RemoteRequest, io.Writer) (bool, error) {
			asked.Store(true)
			return true, nil
		}})
	if err != nil {
		t.Fatal(err)
	}
	if got := s.LocalAlarms(); got == nil || len(got) != 0 {
		t.Fatalf("no alarms must be [] not nil: %#v", got)
	}
	s.Center().Sync("t:", map[string]model.AlarmCondition{"t:x": {Severity: model.SeverityAlarm, Title: "x", PoolID: "p1"}})
	got := s.LocalAlarms()
	if len(got) != 1 || got[0].PoolID != "p1" || got[0].Title != "x" || got[0].OnHub {
		t.Fatalf("alarms = %+v", got)
	}
	if asked.Load() {
		t.Fatal("LocalAlarms asked the hub")
	}
}
