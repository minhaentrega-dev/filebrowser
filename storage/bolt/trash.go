package bolt

import (
	"errors"

	"github.com/asdine/storm/v3"
	"github.com/asdine/storm/v3/q"

	fberrors "github.com/filebrowser/filebrowser/v2/errors"
	"github.com/filebrowser/filebrowser/v2/trash"
)

type trashBackend struct{ db *storm.DB }

func (b trashBackend) Save(it *trash.Item) error { return b.db.Save(it) }

func (b trashBackend) Get(id string) (*trash.Item, error) {
	var it trash.Item
	err := b.db.One("ID", id, &it)
	if errors.Is(err, storm.ErrNotFound) {
		return nil, fberrors.ErrNotExist
	}
	return &it, err
}

func (b trashBackend) ListByUser(userID uint) ([]*trash.Item, error) {
	var v []*trash.Item
	err := b.db.Select(q.Eq("UserID", userID)).Find(&v)
	if errors.Is(err, storm.ErrNotFound) {
		return nil, nil
	}
	return v, err
}

func (b trashBackend) ListAll() ([]*trash.Item, error) {
	var v []*trash.Item
	err := b.db.All(&v)
	if errors.Is(err, storm.ErrNotFound) {
		return nil, nil
	}
	return v, err
}

func (b trashBackend) Delete(id string) error {
	err := b.db.DeleteStruct(&trash.Item{ID: id})
	if errors.Is(err, storm.ErrNotFound) {
		return nil
	}
	return err
}
