package jman

import (
	"io/fs"
	"log"
	"os"
	"path/filepath"
	"sort"
	"sync"
	"time"
)

const (
	workspaceCacheMaxBytes = int64(15_000_000_000)
	workspaceCacheMaxAge   = 90 * 24 * time.Hour
)

// Serialize opening and pruning, and keep every live session's directory pinned.
// Cleanup runs only when opening a workspace, never on a timer.
var workspaceCache = struct {
	sync.Mutex
	active map[string]int
}{active: map[string]int{}}

func openWorkspaceCache(dir string) (func(), error) {
	workspaceCache.Lock()
	defer workspaceCache.Unlock()
	if err := os.MkdirAll(dir, 0700); err != nil {
		return nil, err
	}
	workspaceCache.active[dir]++
	now := time.Now()
	touchWorkspaceCache(dir, now)
	if err := pruneWorkspaceCache(filepath.Dir(dir), workspaceCache.active, now, workspaceCacheMaxBytes, workspaceCacheMaxAge); err != nil {
		// A cache maintenance failure must not prevent navigation.
		log.Printf("workspace cache cleanup: %v", err)
	}
	return func() {
		workspaceCache.Lock()
		defer workspaceCache.Unlock()
		touchWorkspaceCache(dir, time.Now())
		workspaceCache.active[dir]--
		if workspaceCache.active[dir] == 0 {
			delete(workspaceCache.active, dir)
		}
	}, nil
}

func touchWorkspaceCache(dir string, now time.Time) {
	if dir != "" {
		if err := os.Chtimes(dir, now, now); err != nil {
			log.Printf("workspace cache last use: %v", err)
		}
	}
}

func pruneWorkspaceCache(root string, active map[string]int, now time.Time, maxBytes int64, maxAge time.Duration) error {
	entries, err := os.ReadDir(root)
	if err != nil {
		return err
	}
	type workspace struct {
		path string
		used time.Time
		size int64
	}
	var workspaces []workspace
	var total int64
	for _, entry := range entries {
		// Do not follow symlinks, including links to directories outside the cache.
		if !entry.IsDir() {
			continue
		}
		info, err := entry.Info()
		if err != nil {
			return err
		}
		w := workspace{path: filepath.Join(root, entry.Name()), used: info.ModTime()}
		if err := filepath.WalkDir(w.path, func(path string, d fs.DirEntry, err error) error {
			if err != nil {
				return err
			}
			if d.Type().IsRegular() {
				info, err := d.Info()
				if err != nil {
					return err
				}
				w.size += info.Size()
			}
			return nil
		}); err != nil {
			return err
		}
		total += w.size
		workspaces = append(workspaces, w)
	}
	sort.Slice(workspaces, func(i, j int) bool {
		if workspaces[i].used.Equal(workspaces[j].used) {
			return workspaces[i].path < workspaces[j].path
		}
		return workspaces[i].used.Before(workspaces[j].used)
	})
	for _, w := range workspaces {
		if active[w.path] > 0 || (now.Sub(w.used) < maxAge && total < maxBytes) {
			continue
		}
		if err := os.RemoveAll(w.path); err != nil {
			return err
		}
		total -= w.size
	}
	return nil
}
