package storage

import (
	"errors"
	"os"
	"path/filepath"
	"strings"
)

const fileExtension = ".tacenva"

var errInvalidPath = errors.New("invalid path")

type FileStore struct {
	baseDir string
}

func NewFileStore(baseDir string) *FileStore {
	return &FileStore{
		baseDir: baseDir,
	}
}

func (fs *FileStore) openRoot() (*os.Root, error) {
	if strings.TrimSpace(fs.baseDir) == "" {
		return nil, errInvalidPath
	}

	return os.OpenRoot(fs.baseDir)
}

func (fs *FileStore) Read(filename string) ([]byte, error) {
	filename, err := normalizeFilename(filename)
	if err != nil {
		return nil, err
	}

	root, err := fs.openRoot()
	if err != nil {
		return nil, err
	}
	defer root.Close()

	return root.ReadFile(filename)
}

func (fs *FileStore) Write(filename string, data []byte) error {
	filename, err := normalizeFilename(filename)
	if err != nil {
		return err
	}

	root, err := fs.openRoot()
	if err != nil {
		if !errors.Is(err, os.ErrNotExist) {
			return err
		}

		if err := os.MkdirAll(fs.baseDir, 0700); err != nil {
			return err
		}

		root, err = fs.openRoot()
		if err != nil {
			return err
		}
	}
	defer root.Close()

	dir := filepath.Dir(filename)
	if dir != "." {
		if err := root.MkdirAll(dir, 0700); err != nil {
			return err
		}
	}

	return root.WriteFile(filename, data, 0600)
}

func (fs *FileStore) Delete(filename string) error {
	filename, err := normalizeFilename(filename)
	if err != nil {
		return err
	}

	root, err := fs.openRoot()
	if err != nil {
		return err
	}
	defer root.Close()

	return root.Remove(filename)
}

func (fs *FileStore) Rename(oldName, newName string) error {
	oldName, err := normalizeFilename(oldName)
	if err != nil {
		return err
	}

	newName, err = normalizeFilename(newName)
	if err != nil {
		return err
	}

	root, err := fs.openRoot()
	if err != nil {
		return err
	}
	defer root.Close()

	return root.Rename(oldName, newName)
}

func (fs *FileStore) Exists(filename string) (bool, error) {
	filename, err := normalizeFilename(filename)
	if err != nil {
		return false, err
	}

	root, err := fs.openRoot()
	if err != nil {
		return false, err
	}
	defer root.Close()

	_, err = root.Stat(filename)

	if err == nil {
		return true, nil
	}

	if errors.Is(err, os.ErrNotExist) {
		return false, nil
	}

	return false, err
}

func normalizeFilename(filename string) (string, error) {
	if strings.TrimSpace(filename) == "" {
		return "", errInvalidPath
	}

	filename = filepath.Clean(filename)

	if !filepath.IsLocal(filename) {
		return "", errInvalidPath
	}

	if !strings.HasSuffix(filename, fileExtension) {
		filename += fileExtension
	}

	return filename, nil
}
