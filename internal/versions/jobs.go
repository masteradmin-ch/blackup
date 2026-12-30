package versions

import (
	"context"
	"crypto/rand"
	"errors"
	"slices"
	"strings"
	"sync"
	"sync/atomic"

	"github.com/masteradmin-ch/blackup/internal/model"
)

// A restore can run as a job: it belongs to the daemon and not to the request
// that started it, so nobody has to wait for it. In each pool only one restore
// runs at a time, as a job or not.

var errRestoring = model.ErrorWithCode(model.KindConflict, model.CodeRestoreRunning, "a restore of this pool is already running")

// restoreJobs are the restores of all pools. The zero value has none.
type restoreJobs struct {
	mu   sync.Mutex
	busy map[string]bool // by pool ID: a restore runs, be it a job or not
	last map[string]*restoreJob
}

// restoreJob is the job that runs in a pool, or the last one.
type restoreJob struct {
	view    model.RestoreJob // protected by restoreJobs.mu; Files is set at the end
	written atomic.Int64
	cancel  context.CancelFunc
}

// enter takes the place of the one restore of a pool; false if it is taken.
func (j *restoreJobs) enter(poolID string) bool {
	j.mu.Lock()
	defer j.mu.Unlock()
	if j.busy[poolID] {
		return false
	}
	if j.busy == nil {
		j.busy = map[string]bool{}
	}
	j.busy[poolID] = true
	return true
}

func (j *restoreJobs) leave(poolID string) {
	j.mu.Lock()
	defer j.mu.Unlock()
	delete(j.busy, poolID)
}

// get is the state of a pool's job. Nothing in it changes afterwards.
func (j *restoreJobs) get(poolID string) (model.RestoreJob, bool) {
	j.mu.Lock()
	defer j.mu.Unlock()
	job := j.last[poolID]
	if job == nil {
		return model.RestoreJob{}, false
	}
	return job.now(), true
}

// now is the state of the job; the caller holds restoreJobs.mu.
func (job *restoreJob) now() model.RestoreJob {
	v := job.view
	if v.State == model.RestoreRunning {
		v.Files = int(job.written.Load())
	}
	return v
}

// RestoreStart starts a restore as a job. What can be told at once to be wrong
// with the request is an error here, the rest ends up in the job.
func (s *Service) RestoreStart(ctx context.Context, req model.RestoreRequest) (model.RestoreJob, error) {
	p, err := s.pool(ctx, req.Pool)
	if err != nil {
		return model.RestoreJob{}, err
	}
	if !s.jobs.enter(p.ID) {
		return model.RestoreJob{}, errRestoring
	}
	name, err := s.checkStart(ctx, p, req)
	if err != nil {
		s.jobs.leave(p.ID)
		return model.RestoreJob{}, err
	}
	req.Paths = slices.Clone(req.Paths)
	jctx, cancel := context.WithCancel(context.Background())
	job := &restoreJob{cancel: cancel, view: model.RestoreJob{ID: rand.Text(), Pool: p.Name, State: model.RestoreRunning, Request: req, Name: name, Started: s.d.Now().UTC()}}
	s.jobs.mu.Lock()
	defer s.jobs.mu.Unlock()
	if !s.inBackground(func(ctx context.Context) {
		defer cancel()
		defer context.AfterFunc(ctx, cancel)()
		sum, err := s.restore(jctx, p, req, &job.written)
		s.endJob(p, job, sum, err, jctx.Err() != nil)
	}) {
		cancel()
		delete(s.jobs.busy, p.ID)
		return model.RestoreJob{}, errors.New("the daemon is stopping")
	}
	if s.jobs.last == nil {
		s.jobs.last = map[string]*restoreJob{}
	}
	s.jobs.last[p.ID] = job
	return job.now(), nil
}

// checkStart finds what is wrong with a request, as far as this device can tell
// without asking a hub. Whether the hub still has a version it kept is left to
// the restore: it keeps new ones and deletes old ones all the time. name is as
// in model.RestoreJob.
func (s *Service) checkStart(ctx context.Context, p model.BackupPool, req model.RestoreRequest) (name string, err error) {
	if needsFolder(req) {
		if err := folderThere(p); err != nil {
			return "", err
		}
	}
	rels, err := restorePaths(p, req)
	if err != nil {
		return "", err
	}
	if req.At == nil { // what a time stands for is only found out by the restore
		groups, _, _, err := s.choose(ctx, p, req, s.listed)
		if err != nil {
			return "", err
		}
		l, err := s.lists(ctx, p, false)
		if err != nil {
			return "", err
		}
		if len(rels) == 1 && len(groups) == 1 && groups[0].top() != rels[0] {
			name = groups[0].top()
		}
		for _, g := range groups {
			if strings.HasPrefix(g.hubVersion, model.SourceBackup+":") && l.cat != nil && !hasState(l.cat, g.hubVersion) {
				return "", unknownVersion(g.hubVersion)
			}
		}
	}
	_, err = s.targetDir(ctx, p, req)
	return name, err
}

// endJob notes how a job ended and lets the next restore begin.
func (s *Service) endJob(p model.BackupPool, job *restoreJob, sum model.RestoreSummary, err error, cancelled bool) {
	now := s.d.Now().UTC()
	s.jobs.mu.Lock()
	v := &job.view
	v.Finished, v.Files = &now, sum.Files
	switch {
	case err == nil:
		v.State = model.RestoreDone
	case cancelled:
		v.State = model.RestoreCancelled
	default:
		cause := err
		if b := (brokenOffError{}); errors.As(err, &b) { // what was done is in the summary
			cause = b.cause
		}
		v.State, v.Error, v.ErrorCode = model.RestoreFailed, display(cause.Error()), model.CodeOf(err)
		if v.ErrorCode == "" && isFull(err) {
			v.ErrorCode = model.CodeDiskFull
		}
	}
	if err == nil || sum.Files+sum.Dirs+sum.Links+sum.Unchanged+len(sum.Skipped) > 0 {
		v.Summary = &sum
	}
	state := v.State
	delete(s.jobs.busy, p.ID)
	s.jobs.mu.Unlock()
	if s.d.JobEnded != nil {
		s.d.JobEnded()
	}
	if err != nil {
		s.d.Log.Warn("a restore did not finish", "pool", p.Name, "state", state, "files", sum.Files, "err", err)
	}
}

// RestoreJob is the restore of a pool that runs as a job, or the last one. It
// costs little: a window asks again and again while one runs.
func (s *Service) RestoreJob(ctx context.Context, pool string) (model.RestoreJob, error) {
	if v, ok := s.jobs.get(pool); ok { // by the ID, without asking Syncthing
		return v, nil
	}
	p, err := s.pool(ctx, pool)
	if err != nil {
		return model.RestoreJob{}, err
	}
	if v, ok := s.jobs.get(p.ID); ok {
		return v, nil
	}
	return model.RestoreJob{Pool: p.Name, Request: model.RestoreRequest{Pool: p.Name, Paths: []string{}}}, nil
}

// RestoreCancel asks the running job of a pool to end, and returns it as it is
// now: it may take a moment. If none runs, nothing happens.
func (s *Service) RestoreCancel(ctx context.Context, pool string) (model.RestoreJob, error) {
	id := pool
	if _, ok := s.jobs.get(id); !ok {
		p, err := s.pool(ctx, pool)
		if err != nil {
			return model.RestoreJob{}, err
		}
		id = p.ID
	}
	s.jobs.mu.Lock()
	if job := s.jobs.last[id]; job != nil {
		job.cancel()
	}
	s.jobs.mu.Unlock()
	return s.RestoreJob(ctx, id)
}
