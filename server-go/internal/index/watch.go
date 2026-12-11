package index

import (
	"context"
	"errors"
	"io/fs"
	"log"
	"os"
	"path/filepath"
	"strings"
	"time"

	"github.com/fsnotify/fsnotify"
)

func Watch(ctx context.Context, dir string, refresh func() error) error {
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
		poll := time.NewTicker(15 * time.Second)
		defer poll.Stop()
		run := func() {
			if err := addDirectories(); err != nil && !errors.Is(err, os.ErrNotExist) {
				log.Printf("refresh vault watches: %v", err)
			}
			if err := refresh(); err != nil {
				log.Printf("refresh vault index: %v", err)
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
				if relative, err := filepath.Rel(dir, event.Name); err == nil &&
					(relative == "projects" || relative == "blog" || relative == "memos" ||
						strings.HasPrefix(relative, "projects"+string(filepath.Separator)) ||
						strings.HasPrefix(relative, "blog"+string(filepath.Separator)) ||
						strings.HasPrefix(relative, "memos"+string(filepath.Separator))) {
					timer.Reset(80 * time.Millisecond)
				}
			case err, open := <-watcher.Errors:
				if !open {
					return
				}
				log.Printf("vault watcher: %v", err)
				timer.Reset(80 * time.Millisecond)
			case <-timer.C:
				run()
			case <-poll.C:
				run()
			}
		}
	}()
	return nil
}
