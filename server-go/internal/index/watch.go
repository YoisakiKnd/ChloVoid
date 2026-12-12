package index

import (
	"context"
	"errors"
	"io/fs"
	"log"
	"path/filepath"
	"strings"
	"time"

	"github.com/fsnotify/fsnotify"
)

func Watch(ctx context.Context, dir string, refresh func() error, partial ...func(...string) error) error {
	watcher, err := fsnotify.NewWatcher()
	if err != nil {
		return err
	}
	addDirectories := func() error {
		watched := make(map[string]bool)
		for _, name := range watcher.WatchList() {
			watched[name] = true
		}
		add := func(name string) error {
			if !watched[name] {
				return watcher.Add(name)
			}
			return nil
		}
		if err := add(dir); err != nil {
			return err
		}
		for _, folder := range []string{"projects", "blog", "memos"} {
			err := filepath.WalkDir(filepath.Join(dir, folder), func(name string, entry fs.DirEntry, err error) error {
				if errors.Is(err, fs.ErrNotExist) {
					return nil
				}
				if err != nil {
					return err
				}
				if !entry.IsDir() {
					return nil
				}
				if strings.HasPrefix(entry.Name(), ".") {
					return fs.SkipDir
				}
				return add(name)
			})
			if err != nil {
				return err
			}
		}
		return nil
	}
	if err := addDirectories(); err != nil {
		watcher.Close()
		return err
	}
	go func() {
		defer watcher.Close()
		timer := time.NewTimer(time.Hour)
		timer.Stop()
		defer timer.Stop()
		poll := time.NewTicker(5 * time.Minute)
		defer poll.Stop()
		paths := map[string]bool{}
		full := false
		flush := func() {
			var err error
			if full || len(partial) == 0 {
				if err = addDirectories(); err == nil {
					err = refresh()
				}
			} else if len(paths) > 0 {
				names := make([]string, 0, len(paths))
				for name := range paths {
					names = append(names, name)
				}
				err = partial[0](names...)
			}
			clear(paths)
			full = err != nil
			if err != nil {
				log.Printf("index refresh failed: %v", err)
				timer.Reset(time.Second)
			}
		}
		for {
			select {
			case <-ctx.Done():
				return
			case event, open := <-watcher.Events:
				if !open {
					return
				}
				rel, err := filepath.Rel(dir, event.Name)
				if err != nil {
					continue
				}
				name := filepath.ToSlash(rel)
				area, _, _ := strings.Cut(name, "/")
				if area != "projects" && area != "blog" && area != "memos" {
					continue
				}
				if strings.HasPrefix(filepath.Base(name), ".") {
					continue
				}
				if !strings.HasSuffix(name, ".md") || len(paths) >= 512 {
					if !event.Has(fsnotify.Create | fsnotify.Remove | fsnotify.Rename) {
						continue
					}
					full = true
				}
				if !full && len(paths) == 0 {
					timer.Reset(80 * time.Millisecond)
				}
				if full {
					timer.Reset(80 * time.Millisecond)
				} else {
					paths[name] = true
				}
			case err, open := <-watcher.Errors:
				if !open {
					return
				}
				log.Printf("watcher: %v", err)
				full = true
				timer.Reset(time.Second)
			case <-timer.C:
				flush()
			case <-poll.C:
				full = true
				flush()
			}
		}
	}()
	return nil
}
