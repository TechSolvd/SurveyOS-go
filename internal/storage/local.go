package storage

import (
	"context"
	"errors"
	"os"
)

type local struct{ root, bucket string }

// The operator owns the root. Bucket directories and files are private even
// when the process umask allows shared access.
func (l local) directory() (*os.Root, error) {
	root, err := os.OpenRoot(l.root)
	if err != nil {
		return nil, errStorage
	}
	defer root.Close()
	if err = root.Mkdir(l.bucket, 0700); err != nil && !errors.Is(err, os.ErrExist) {
		return nil, errStorage
	}
	fi, err := root.Lstat(l.bucket)
	if err != nil || !fi.IsDir() || fi.Mode().Perm()&0077 != 0 {
		return nil, errStorage
	}
	dir, err := root.OpenRoot(l.bucket)
	if err != nil {
		return nil, errStorage
	}
	return dir, nil
}

func (l local) Put(ctx context.Context, key string, data []byte) error {
	if !validKey(key) || ctx.Err() != nil {
		return errStorage
	}
	dir, err := l.directory()
	if err != nil {
		return err
	}
	defer dir.Close()
	return writeFile(dir, key, data)
}

func writeFile(dir *os.Root, key string, data []byte) error {
	f, err := dir.OpenFile(key, os.O_CREATE|os.O_EXCL|os.O_WRONLY, 0600)
	if err != nil {
		return errStorage
	}
	if _, err = f.Write(data); err == nil {
		err = f.Sync()
	}
	if closeErr := f.Close(); err != nil || closeErr != nil {
		// No committed version points here. Reconciliation covers crash leftovers.
		_ = dir.Remove(key)
		return errStorage
	}
	return nil
}

func (l local) Get(ctx context.Context, key string, limit int64) ([]byte, error) {
	if !validKey(key) || ctx.Err() != nil {
		return nil, errStorage
	}
	dir, err := l.directory()
	if err != nil {
		return nil, err
	}
	defer dir.Close()
	return readFile(dir, key, limit)
}

func readFile(dir *os.Root, key string, limit int64) ([]byte, error) {
	fi, err := dir.Lstat(key)
	if err != nil || !fi.Mode().IsRegular() || fi.Mode().Perm()&0077 != 0 || fi.Size() > limit {
		return nil, errStorage
	}
	f, err := dir.Open(key)
	if err != nil {
		return nil, errStorage
	}
	return readBounded(f, limit)
}

func (l local) Probe(ctx context.Context) error {
	if ctx.Err() != nil {
		return errStorage
	}
	dir, err := l.directory()
	if err != nil {
		return err
	}
	defer dir.Close()
	key, data := probeData()
	if err = writeFile(dir, key, data); err != nil {
		return err
	}
	got, err := readFile(dir, key, int64(len(data)))
	return checkProbe(got, data, err, dir.Remove(key))
}
