package storage

import (
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"os"
	"path"
	"path/filepath"
	"runtime"
	"slices"
	"strings"
	"time"
	"unicode"
	"unicode/utf8"

	"github.com/google/uuid"
	"gopkg.in/yaml.v3"
)

const MaxMarkdown = 2 << 20
const MaxAsset = 20 << 20

var ErrInvalid = errors.New("invalid input")

type Note struct {
	Path      string    `json:"path"`
	SHA256    string    `json:"sha256"`
	UpdatedAt time.Time `json:"updated_at"`
	Content   string    `json:"content"`
}

type Vault struct {
	root     *os.Root
	Location *time.Location
}

func Open(dir string, location *time.Location) (*Vault, error) {
	dir, err := filepath.Abs(dir)
	if err != nil {
		return nil, err
	}
	if err := os.MkdirAll(dir, 0700); err != nil {
		return nil, err
	}
	root, err := os.OpenRoot(dir)
	if err != nil {
		return nil, err
	}
	for _, folder := range []string{"projects", "blog", "memos", "assets"} {
		if err := root.MkdirAll(folder, 0700); err != nil {
			root.Close()
			return nil, err
		}
	}
	return &Vault{root: root, Location: location}, nil
}

func (v *Vault) Close() error { return v.root.Close() }
func (v *Vault) Dir() string  { return v.root.Name() }

func ValidateNotePath(name string) error {
	area, _, hasFile := strings.Cut(name, "/")
	if !hasFile || (area != "projects" && area != "blog") ||
		!fs.ValidPath(name) || !strings.HasSuffix(name, ".md") ||
		strings.ContainsAny(name, "\\:") || len(name) > 1024 ||
		strings.IndexFunc(name, unicode.IsControl) >= 0 {
		return fmt.Errorf("%w: expected projects/… or blog/… Markdown path", ErrInvalid)
	}
	for part := range strings.SplitSeq(name, "/") {
		if strings.HasPrefix(part, ".") || len(part) > 255 {
			return fmt.Errorf("%w: invalid path component", ErrInvalid)
		}
	}
	return nil
}

func ValidateContent(name, content string) error {
	if !utf8.ValidString(content) || strings.ContainsRune(content, 0) || len(content) > MaxMarkdown {
		return fmt.Errorf("%w: expected UTF-8 Markdown up to 2 MiB", ErrInvalid)
	}
	if !strings.HasPrefix(name, "blog/") {
		return nil
	}
	lines := strings.Split(strings.ReplaceAll(content, "\r\n", "\n"), "\n")
	end := slices.Index(lines[1:], "---") + 1
	if lines[0] != "---" || end == 0 {
		return fmt.Errorf("%w: blog Markdown requires YAML frontmatter", ErrInvalid)
	}
	var doc struct {
		Title string    `yaml:"title"`
		Date  string    `yaml:"date"`
		Tags  *[]string `yaml:"tags"`
		Draft *bool     `yaml:"draft"`
	}
	err := yaml.Unmarshal([]byte(strings.Join(lines[1:end], "\n")), &doc)
	if err != nil || strings.TrimSpace(doc.Title) == "" || strings.TrimSpace(doc.Date) == "" ||
		doc.Tags == nil || doc.Draft == nil {
		return fmt.Errorf("%w: blog frontmatter requires title, date, tags (list), and draft (boolean)", ErrInvalid)
	}
	if _, dateErr := time.Parse(time.DateOnly, doc.Date); dateErr != nil {
		if _, timestampErr := time.Parse(time.RFC3339, doc.Date); timestampErr != nil {
			return fmt.Errorf("%w: blog date must be YYYY-MM-DD or RFC3339", ErrInvalid)
		}
	}
	return nil
}

func Digest(content string) string {
	hash := sha256.Sum256([]byte(content))
	return hex.EncodeToString(hash[:])
}

func ValidateHash(hash string) error {
	if hash == "" {
		return nil
	}
	if _, err := hex.DecodeString(hash); len(hash) != 64 || err != nil || hash != strings.ToLower(hash) {
		return fmt.Errorf("%w: base_sha256 must be a lowercase SHA-256", ErrInvalid)
	}
	return nil
}

func (v *Vault) noSymlinks(name string) error {
	prefix := ""
	for part := range strings.SplitSeq(name, "/") {
		prefix = path.Join(prefix, part)
		info, err := v.root.Lstat(prefix)
		if err != nil {
			return err
		}
		if info.Mode()&fs.ModeSymlink != 0 {
			return fmt.Errorf("%w: symbolic links are not supported", ErrInvalid)
		}
		if prefix == name && !info.Mode().IsRegular() {
			return fmt.Errorf("%w: expected a regular file", ErrInvalid)
		}
	}
	return nil
}

func (v *Vault) ReadNote(name string) (Note, error) {
	if err := ValidateNotePath(name); err != nil {
		return Note{}, err
	}
	if err := v.noSymlinks(name); err != nil {
		return Note{}, err
	}
	f, err := v.root.Open(name)
	if err != nil {
		return Note{}, err
	}
	defer f.Close()
	info, err := f.Stat()
	if err != nil {
		return Note{}, err
	}
	data, err := io.ReadAll(io.LimitReader(f, MaxMarkdown+1))
	if err != nil {
		return Note{}, err
	}
	if len(data) > MaxMarkdown {
		return Note{}, fmt.Errorf("%w: oversized Markdown", ErrInvalid)
	}
	if !utf8.Valid(data) {
		return Note{}, fmt.Errorf("%w: note is not UTF-8", ErrInvalid)
	}
	content := string(data)
	return Note{Path: name, SHA256: Digest(content), UpdatedAt: info.ModTime().UTC(), Content: content}, nil
}

func (v *Vault) Notes() ([]Note, error) {
	notes := make([]Note, 0)
	for _, folder := range []string{"projects", "blog"} {
		err := fs.WalkDir(v.root.FS(), folder, func(name string, entry fs.DirEntry, err error) error {
			if errors.Is(err, fs.ErrNotExist) {
				return nil
			}
			if err != nil {
				return err
			}
			if entry.IsDir() {
				if strings.HasPrefix(entry.Name(), ".") {
					return fs.SkipDir
				}
				return nil
			}
			if !entry.Type().IsRegular() || ValidateNotePath(name) != nil {
				return nil
			}
			note, err := v.ReadNote(name)
			if errors.Is(err, fs.ErrNotExist) || errors.Is(err, ErrInvalid) {
				return nil
			}
			if err == nil {
				notes = append(notes, note)
			}
			return err
		})
		if err != nil {
			return nil, err
		}
	}
	return notes, nil
}

func (v *Vault) WriteNote(name, content string) (Note, error) {
	if err := ValidateNotePath(name); err != nil {
		return Note{}, err
	}
	if err := ValidateContent(name, content); err != nil {
		return Note{}, err
	}
	if err := v.atomicWrite(name, strings.NewReader(content)); err != nil {
		return Note{}, err
	}
	return v.ReadNote(name)
}

func (v *Vault) DeleteNote(name string) error {
	if err := ValidateNotePath(name); err != nil {
		return err
	}
	if err := v.noSymlinks(name); err != nil {
		return err
	}
	if err := v.root.Remove(name); err != nil {
		return err
	}
	return v.syncParent(name)
}

func (v *Vault) atomicWrite(name string, source io.Reader) error {
	if err := v.noSymlinks(name); err != nil && !errors.Is(err, fs.ErrNotExist) {
		return err
	}
	parent := path.Dir(name)
	if err := v.root.MkdirAll(parent, 0700); err != nil {
		return err
	}
	id, err := uuid.NewRandom()
	if err != nil {
		return err
	}
	temp := path.Join(parent, ".chlovoid-"+id.String()+".tmp")
	file, err := v.root.OpenFile(temp, os.O_CREATE|os.O_EXCL|os.O_WRONLY, 0600)
	if err != nil {
		return err
	}
	defer v.root.Remove(temp)
	_, writeErr := io.Copy(file, source)
	var syncErr error
	if writeErr == nil {
		syncErr = file.Sync()
	}
	if err := errors.Join(writeErr, syncErr, file.Close()); err != nil {
		return err
	}
	if err := v.root.Rename(temp, name); err != nil {
		return err
	}
	return v.syncParent(name)
}

func (v *Vault) syncParent(name string) error {
	if runtime.GOOS == "windows" {
		return nil
	}
	dir, err := v.root.Open(path.Dir(name))
	if err != nil {
		return err
	}
	defer dir.Close()
	return dir.Sync()
}
