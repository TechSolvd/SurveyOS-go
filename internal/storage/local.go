package storage

import (
	"context"
	"crypto/rand"
	"errors"
	"os"
)

type local struct {
	root, bucket string
	syncDir      func(*os.Root) error
}

func syncDirectory(dir *os.Root) error {
	f, err := dir.Open(".")
	if err != nil {
		return errStorage
	}
	err = f.Sync()
	if closeErr := f.Close(); err != nil || closeErr != nil {
		return errStorage
	}
	return nil
}

// The operator owns the root. Bucket directories and files are private even
// when the process umask allows shared access.
func (l local) directory(write bool) (*os.Root, error) {
	root, err := os.OpenRoot(l.root)
	if err != nil {
		return nil, errStorage
	}
	defer root.Close()
	if write {
		if err = root.Mkdir(l.bucket, 0700); err != nil && !errors.Is(err, os.ErrExist) {
			return nil, errStorage
		}
		// A concurrent creator may not have synced this bucket's name yet.
		if l.syncDir(root) != nil {
			return nil, errStorage
		}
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
	dir, err := l.directory(true)
	if err != nil {
		return err
	}
	defer dir.Close()
	return l.writeFile(dir, key, data)
}

func (l local) writeFile(dir *os.Root, key string, data []byte) error {
	// Publish a complete file exclusively. A crash before Link leaves a
	// private staging file, never a partial destination blocking migration retry.
	temp := ".pending-" + rand.Text()
	f, err := dir.OpenFile(temp, os.O_CREATE|os.O_EXCL|os.O_WRONLY, 0600)
	if err != nil {
		return errStorage
	}
	defer dir.Remove(temp)
	if _, err = f.Write(data); err == nil {
		err = f.Sync()
	}
	if closeErr := f.Close(); err != nil || closeErr != nil {
		return errStorage
	}
	if err = dir.Link(temp, key); err != nil || l.syncDir(dir) != nil {
		return errStorage
	}
	return nil
}

func (l local) Get(ctx context.Context, key string, limit int64) ([]byte, error) {
	if !validKey(key) || ctx.Err() != nil {
		return nil, errStorage
	}
	dir, err := l.directory(false)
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
	dir, err := l.directory(true)
	if err != nil {
		return err
	}
	defer dir.Close()
	key, data := probeData()
	if err = l.writeFile(dir, key, data); err != nil {
		return err
	}
	got, err := readFile(dir, key, int64(len(data)))
	return checkProbe(got, data, err, dir.Remove(key))
}
