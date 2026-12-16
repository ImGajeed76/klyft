// Package starter prepares new projects and the self-contained Skiff demo.
package starter

import (
	"embed"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"strings"

	"github.com/ImGajeed76/klyft/examples"
	"github.com/ImGajeed76/klyft/internal/config"
)

//go:embed project/klyft.toml project/views/overview.toml
var project embed.FS

// Init creates the two-file template for connecting an API.
func Init(dir string) error { return writeProject(dir, project, "project") }

// Export copies the editable Skiff example exactly as shipped.
func Export(dir string) error { return writeProject(dir, examples.Skiff, skiffPath) }

func writeProject(dir string, source fs.FS, name string) error {
	files, err := fs.Sub(source, name)
	if err != nil {
		return err
	}

	if mkdirErr := os.MkdirAll(dir, 0o750); mkdirErr != nil {
		return mkdirErr
	}
	dest, err := openDestination(dir)
	if err != nil {
		return err
	}
	//nolint:errcheck // directory handle only, file flush errors are handled below
	defer dest.Close()

	return fs.WalkDir(files, ".", func(path string, entry fs.DirEntry, err error) error {
		if err != nil || path == "." {
			return err
		}
		if entry.IsDir() {
			return dest.Mkdir(path, 0o750)
		}
		data, err := fs.ReadFile(files, path)
		if err != nil {
			return err
		}
		f, err := dest.OpenFile(path, os.O_WRONLY|os.O_CREATE|os.O_EXCL, 0o640)
		if err != nil {
			return err
		}
		_, writeErr := f.Write(data)
		return errors.Join(writeErr, f.Close())
	})
}

// CanInit checks an existing directory for conflicts without creating files.
func CanInit(dir string) bool {
	dest, err := openDestination(dir)
	if err != nil {
		return false
	}
	return dest.Close() == nil
}

// Check every namespace first. A conflict in views/ must not leave a
// freshly created klyft.toml or mix the example into another project.
func openDestination(dir string) (*os.Root, error) {
	info, err := os.Lstat(filepath.Clean(dir))
	if err != nil {
		return nil, err
	}
	if info.Mode()&os.ModeSymlink != 0 {
		return nil, fmt.Errorf("project directory %q is a symbolic link", dir)
	}
	dest, err := os.OpenRoot(dir)
	if err != nil {
		return nil, err
	}
	if err := fs.WalkDir(dest.FS(), ".", checkConflict); err != nil {
		return nil, errors.Join(err, dest.Close())
	}
	return dest, nil
}

func checkConflict(path string, entry fs.DirEntry, err error) error {
	if err != nil || path == "." {
		return err
	}
	name := entry.Name()
	if strings.HasPrefix(name, ".") {
		if entry.IsDir() {
			return fs.SkipDir
		}
		return nil
	}
	switch name {
	case config.DirRequests, config.DirForms, config.DirViews, config.DirKlyfts:
	default:
		if !strings.HasSuffix(name, ".toml") {
			return nil
		}
	}
	return fmt.Errorf("%s already exists. Choose a new project directory", path)
}
