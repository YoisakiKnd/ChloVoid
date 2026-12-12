package storage

import (
	"errors"
	"io/fs"
	"path"
	"strings"
	"time"
)

func MemoPath(name string) bool {
	if path.Dir(name) != "memos" || !fs.ValidPath(name) || !strings.HasSuffix(name, ".md") {
		return false
	}
	_, err := time.Parse(time.DateOnly, strings.TrimSuffix(path.Base(name), ".md"))
	return err == nil
}
func (v *Vault) Day(name string) ([]Memo, error) {
	if !MemoPath(name) {
		return nil, ErrInvalid
	}
	if err := v.noSymlinks(name); err != nil {
		return nil, err
	}
	b, err := v.root.ReadFile(name)
	if err != nil {
		return nil, err
	}
	return parseMemos(strings.TrimSuffix(path.Base(name), ".md"), string(b), v.Location), nil
}
func (v *Vault) FileInfo(name string) (fs.FileInfo, error) {
	if !MemoPath(name) && ValidateNotePath(name) != nil {
		return nil, ErrInvalid
	}
	if err := v.noSymlinks(name); err != nil {
		return nil, err
	}
	return v.root.Stat(name)
}

// Enumerate metadata only. Never follow links or enter hidden history directories.
func (v *Vault) WalkMarkdown(visit func(string, fs.FileInfo) error) error {
	for _, area := range []string{"projects", "blog", "memos"} {
		err := fs.WalkDir(v.root.FS(), area, func(name string, d fs.DirEntry, err error) error {
			if errors.Is(err, fs.ErrNotExist) {
				return nil
			}
			if err != nil {
				return err
			}
			if d.IsDir() {
				if strings.HasPrefix(d.Name(), ".") || (area == "memos" && name != area) {
					return fs.SkipDir
				}
				return nil
			}
			if !d.Type().IsRegular() || (!MemoPath(name) && ValidateNotePath(name) != nil) {
				return nil
			}
			info, err := d.Info()
			if errors.Is(err, fs.ErrNotExist) {
				return nil
			}
			if err != nil {
				return err
			}
			return visit(name, info)
		})
		if err != nil {
			return err
		}
	}
	return nil
}

func (v *Vault) Ready() bool {
	for _, area := range []string{"projects", "blog", "memos", "assets"} {
		info, err := v.root.Lstat(area)
		if err != nil || !info.IsDir() {
			return false
		}
	}
	return true
}
