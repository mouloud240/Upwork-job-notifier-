package store

import (
	"context"
	"encoding/json"
	"fmt"
	"os"

	"github.com/mouloud/upwork-tracker/internal/model"
	bolt "go.etcd.io/bbolt"
)

const jobsBucket = "jobs"
const authBucket = "auth"

type Store interface {
	IsNew(ctx context.Context, jobID string) (bool, error)
	MarkProcessed(ctx context.Context, jobID string, job model.Job) error
	Close() error
}

type BoltStore struct {
	db *bolt.DB
}

func NewBoltStore(path string) (*BoltStore, error) {
	db, err := bolt.Open(path, 0600, nil)
	if err != nil {
		return nil, fmt.Errorf("open bolt database at %s: %w", path, err)
	}

	for _, bucket := range []string{jobsBucket, authBucket} {
		err = db.Update(func(tx *bolt.Tx) error {
			_, err := tx.CreateBucketIfNotExists([]byte(bucket))
			return err
		})
		if err != nil {
			db.Close()
			return nil, fmt.Errorf("create bucket %s: %w", bucket, err)
		}
	}

	return &BoltStore{db: db}, nil
}

func (s *BoltStore) IsNew(ctx context.Context, jobID string) (bool, error) {
	if err := ctx.Err(); err != nil {
		return false, err
	}

	var exists bool
	err := s.db.View(func(tx *bolt.Tx) error {
		b := tx.Bucket([]byte(jobsBucket))
		if b == nil {
			return fmt.Errorf("bucket %s not found", jobsBucket)
		}
		exists = b.Get([]byte(jobID)) != nil
		return nil
	})
	return !exists, err
}

func (s *BoltStore) MarkProcessed(ctx context.Context, jobID string, job model.Job) error {
	if err := ctx.Err(); err != nil {
		return err
	}

	data, err := json.Marshal(job)
	if err != nil {
		return fmt.Errorf("marshal job %s: %w", jobID, err)
	}

	return s.db.Update(func(tx *bolt.Tx) error {
		b := tx.Bucket([]byte(jobsBucket))
		if b == nil {
			return fmt.Errorf("bucket %s not found", jobsBucket)
		}
		return b.Put([]byte(jobID), data)
	})
}

func (s *BoltStore) Close() error {
	return s.db.Close()
}

func (s *BoltStore) DB() *bolt.DB {
	return s.db
}

func (s *BoltStore) Path() string {
	return s.db.Path()
}

func RemoveDB(path string) error {
	return os.Remove(path)
}
