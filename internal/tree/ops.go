package tree

import (
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
)

func exists(path string) bool {
	_, err := os.Lstat(path)
	return err == nil
}

// create makes a file, or a folder when the name ends with a slash.
func create(path string, dir bool) error {
	if exists(path) {
		return fmt.Errorf("%s already exists", filepath.Base(path))
	}
	if dir {
		return os.MkdirAll(path, 0o755)
	}
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		return err
	}
	f, err := os.OpenFile(path, os.O_CREATE|os.O_EXCL|os.O_WRONLY, 0o644)
	if err != nil {
		return err
	}
	return f.Close()
}

// move renames or moves a file or folder. It does not replace anything.
func move(from, to string) error {
	if exists(to) {
		return fmt.Errorf("%s already exists", filepath.Base(to))
	}
	if err := os.MkdirAll(filepath.Dir(to), 0o755); err != nil {
		return err
	}
	return os.Rename(from, to)
}

func copyPath(from, to string) error {
	if exists(to) {
		return fmt.Errorf("%s already exists", filepath.Base(to))
	}
	if err := os.MkdirAll(filepath.Dir(to), 0o755); err != nil {
		return err
	}
	return run("/bin/cp", "-Rp", from, to)
}

// trash moves a file or folder to the Trash, so a mistake can be undone.
func trash(path string) error {
	if exists("/usr/bin/trash") {
		return run("/usr/bin/trash", path)
	}
	home, err := os.UserHomeDir()
	if err != nil {
		return err
	}
	to := filepath.Join(home, ".Trash", filepath.Base(path))
	for i := 2; exists(to); i++ {
		to = filepath.Join(home, ".Trash", fmt.Sprintf("%s %d", filepath.Base(path), i))
	}
	return os.Rename(path, to)
}

func run(name string, args ...string) error {
	out, err := exec.Command(name, args...).CombinedOutput()
	if err != nil {
		if msg := strings.TrimSpace(string(out)); msg != "" {
			return fmt.Errorf("%s", msg)
		}
		return err
	}
	return nil
}
