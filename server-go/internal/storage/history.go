package storage

import (
	"errors"
	"fmt"
	"io/fs"
	"path"
	"slices"
	"strings"
	"time"

	"github.com/google/uuid"
)

type Version struct {
	ID      string    `json:"id"`
	Path    string    `json:"path"`
	Deleted bool      `json:"deleted"`
	Time    time.Time `json:"time"`
}

func (v *Vault) Snapshot(note Note, deleted bool) error {
	if note.Path == "" {
		return nil
	}
	if err := ValidateNotePath(note.Path); err != nil {
		return err
	}
	id, err := uuid.NewV7()
	if err != nil {
		return err
	}
	kind := "versions"
	if deleted {
		kind = "trash"
	}
	return v.atomicWrite(path.Join(".history", kind, id.String(), note.Path), strings.NewReader(note.Content))
}

func (v *Vault) History(name string, trash bool) ([]Version, error) {
	kind := "versions"
	if trash {
		kind = "trash"
	} else if err := ValidateNotePath(name); err != nil {
		return nil, err
	}
	root := ".history/" + kind
	versions := []Version{}
	err := fs.WalkDir(v.root.FS(), root, func(file string, entry fs.DirEntry, err error) error {
		if errors.Is(err, fs.ErrNotExist) {
			return nil
		}
		if err != nil {
			return err
		}
		if !entry.Type().IsRegular() {
			return nil
		}
		raw, original, ok := strings.Cut(strings.TrimPrefix(file, root+"/"), "/")
		id, err := uuid.Parse(raw)
		if !ok || err != nil || id.Version() != 7 || ValidateNotePath(original) != nil {
			return nil
		}
		when := time.Unix(id.Time().UnixTime()).UTC()
		if trash && time.Since(when) > 30*24*time.Hour {
			if err := v.noSymlinks(file); err != nil {
				return err
			}
			return v.root.Remove(file)
		}
		if name == "" || name == original {
			versions = append(versions, Version{raw, original, trash, when})
		}
		return nil
	})
	slices.Reverse(versions)
	return versions, err
}

func (v *Vault) VersionContent(version Version) (string, error) {
	kind := "versions"
	if version.Deleted {
		kind = "trash"
	}
	if ValidateNotePath(version.Path) != nil || ValidateID(version.ID) != nil {
		return "", ErrInvalid
	}
	file := path.Join(".history", kind, version.ID, version.Path)
	if err := v.noSymlinks(file); err != nil {
		return "", err
	}
	data, err := v.root.ReadFile(file)
	return string(data), err
}

func (v *Vault) CreateFolder(name string) error {
	if err := ValidateNotePath(name + "/file.md"); err != nil {
		return err
	}
	if err := v.noSymlinks(name + "/file.md"); err != nil && !errors.Is(err, fs.ErrNotExist) {
		return err
	}
	return v.root.MkdirAll(name, 0700)
}
func (v *Vault) Folders() ([]string, error) {
	var dirs []string
	for _, area := range []string{"blog", "projects"} {
		err := fs.WalkDir(v.root.FS(), area, func(p string, d fs.DirEntry, err error) error {
			if err != nil {
				return err
			}
			if d.IsDir() {
				if ValidateNotePath(p+"/file.md") != nil {
					return fs.SkipDir
				}
				if p != area {
					dirs = append(dirs, p)
				}
			}
			return nil
		})
		if err != nil {
			return nil, err
		}
	}
	return dirs, nil
}
func (v *Vault) Move(from, to, base string) (Note, error) {
	if err := ValidateNotePath(to); err != nil {
		return Note{}, err
	}
	note, err := v.ReadNote(from)
	if err != nil {
		return Note{}, err
	}
	if note.SHA256 != base {
		return Note{}, fmt.Errorf("%w: source changed", ErrInvalid)
	}
	if _, err := v.ReadNote(to); !errors.Is(err, fs.ErrNotExist) {
		return Note{}, fmt.Errorf("%w: destination exists or is invalid", ErrInvalid)
	}
	body := strings.ReplaceAll(note.Content, "]("+strings.Repeat("../", strings.Count(from, "/"))+"assets/", "]("+strings.Repeat("../", strings.Count(to, "/"))+"assets/")
	if err := ValidateContent(to, body); err != nil {
		return Note{}, err
	}
	if err := v.Snapshot(note, true); err != nil {
		return Note{}, err
	}
	result, err := v.WriteNote(to, body)
	if err != nil {
		return Note{}, err
	}
	latest, err := v.ReadNote(from)
	if err != nil || latest.SHA256 != base {
		return Note{}, fmt.Errorf("%w: source changed, both files retained", ErrInvalid)
	}
	return result, v.DeleteNote(from)
}

// PruneVersions is opt-in. Never follow links or remove anything outside the
// timestamped snapshot namespace. Leave the newest snapshot of each note.
func (v *Vault) PruneVersions(before time.Time) error {
	const root = ".history/versions"
	var versions []string
	err := fs.WalkDir(v.root.FS(), root, func(name string, entry fs.DirEntry, err error) error {
		if errors.Is(err, fs.ErrNotExist) {
			return nil
		}
		if err != nil {
			return err
		}
		if entry.Type().IsRegular() {
			versions = append(versions, name)
		}
		return nil
	})
	if err != nil {
		return err
	}
	slices.Reverse(versions)
	seen := map[string]bool{}
	for _, name := range versions {
		raw, original, ok := strings.Cut(strings.TrimPrefix(name, root+"/"), "/")
		if !ok || ValidateID(raw) != nil || ValidateNotePath(original) != nil {
			continue
		}
		when := time.Unix(uuid.MustParse(raw).Time().UnixTime())
		if seen[original] && when.Before(before) {
			if err := v.noSymlinks(name); err != nil {
				return err
			}
			if err := v.root.Remove(name); err != nil {
				return err
			}
		}
		seen[original] = true
	}
	return nil
}
