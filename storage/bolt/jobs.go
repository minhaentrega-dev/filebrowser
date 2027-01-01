package bolt

import (
	"errors"

	"github.com/asdine/storm/v3"
	"github.com/asdine/storm/v3/q"

	fberrors "github.com/filebrowser/filebrowser/v2/errors"
	"github.com/filebrowser/filebrowser/v2/jobs"
)

type jobsBackend struct{ db *storm.DB }

func (b jobsBackend) Save(j *jobs.Job) error { return b.db.Save(j) }

func (b jobsBackend) Get(id string) (*jobs.Job, error) {
	var j jobs.Job
	err := b.db.One("ID", id, &j)
	if errors.Is(err, storm.ErrNotFound) {
		return nil, fberrors.ErrNotExist
	}
	return &j, err
}

func (b jobsBackend) ListByUser(userID uint) ([]*jobs.Job, error) {
	var v []*jobs.Job
	err := b.db.Select(q.Eq("UserID", userID)).Find(&v)
	if errors.Is(err, storm.ErrNotFound) {
		return nil, nil
	}
	return v, err
}

func (b jobsBackend) ListUnfinished() ([]*jobs.Job, error) {
	var v []*jobs.Job
	err := b.db.Select(q.In("Status", []string{jobs.StatusPending, jobs.StatusRunning})).Find(&v)
	if errors.Is(err, storm.ErrNotFound) {
		return nil, nil
	}
	return v, err
}

func (b jobsBackend) Delete(id string) error {
	err := b.db.DeleteStruct(&jobs.Job{ID: id})
	if errors.Is(err, storm.ErrNotFound) {
		return nil
	}
	return err
}
