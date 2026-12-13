package jman

import (
	"context"
	"os"
	"path/filepath"
	"testing"
	"time"
)

func cachedWorkspace(t *testing.T, root, name string, size int, used time.Time) string {
	t.Helper()
	dir := filepath.Join(root, name)
	if err := os.MkdirAll(filepath.Join(dir, "data"), 0700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dir, "data", "index"), make([]byte, size), 0600); err != nil {
		t.Fatal(err)
	}
	if err := os.Chtimes(dir, used, used); err != nil {
		t.Fatal(err)
	}
	return dir
}

func TestPruneWorkspaceCache(t *testing.T) {
	now := time.Now()
	for _, tc := range []struct {
		name   string
		sizes  []int
		ages   []time.Duration
		active map[int]bool
		keep   []bool
	}{
		{"below limit", []int{7, 7}, []time.Duration{time.Hour, 2 * time.Hour}, nil, []bool{true, true}},
		{"exact size limit", []int{5, 10}, []time.Duration{2 * time.Hour, time.Hour}, nil, []bool{false, true}},
		{"oldest first", []int{6, 6, 6}, []time.Duration{time.Hour, 3 * time.Hour, 2 * time.Hour}, nil, []bool{true, false, true}},
		{"multiple evictions", []int{8, 8, 8}, []time.Duration{3 * time.Hour, 2 * time.Hour, time.Hour}, nil, []bool{false, false, true}},
		{"age boundary", []int{1, 1, 1}, []time.Duration{workspaceCacheMaxAge + time.Second, workspaceCacheMaxAge, workspaceCacheMaxAge - time.Second}, nil, []bool{false, false, true}},
		{"age removal suffices", []int{8, 8}, []time.Duration{workspaceCacheMaxAge, time.Hour}, nil, []bool{false, true}},
		{"active old workspace", []int{1, 1}, []time.Duration{workspaceCacheMaxAge, workspaceCacheMaxAge}, map[int]bool{0: true}, []bool{true, false}},
		{"active size counts", []int{12, 4}, []time.Duration{time.Hour, 2 * time.Hour}, map[int]bool{0: true}, []bool{true, false}},
		{"active over limit", []int{20, 1}, []time.Duration{workspaceCacheMaxAge, time.Hour}, map[int]bool{0: true}, []bool{true, false}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			root := t.TempDir()
			active := map[string]int{}
			var dirs []string
			for i, size := range tc.sizes {
				dir := cachedWorkspace(t, root, string(rune('a'+i)), size, now.Add(-tc.ages[i]))
				dirs = append(dirs, dir)
				if tc.active[i] {
					active[dir] = 1
				}
			}
			if err := pruneWorkspaceCache(root, active, now, 15, workspaceCacheMaxAge); err != nil {
				t.Fatal(err)
			}
			for i, dir := range dirs {
				_, err := os.Stat(dir)
				if tc.keep[i] && err != nil {
					t.Fatalf("workspace %d should remain: %v", i, err)
				}
				if !tc.keep[i] && !os.IsNotExist(err) {
					t.Fatalf("workspace %d should be deleted: %v", i, err)
				}
			}
		})
	}
}

func TestPruneWorkspaceCacheDoesNotFollowSymlinks(t *testing.T) {
	root := t.TempDir()
	now := time.Now()
	outside := cachedWorkspace(t, t.TempDir(), "outside", 100, now.Add(-workspaceCacheMaxAge))
	if err := os.Symlink(outside, filepath.Join(root, "linked-workspace")); err != nil {
		t.Fatal(err)
	}
	keep := cachedWorkspace(t, root, "keep", 1, now)
	if err := os.Symlink(outside, filepath.Join(keep, "linked-data")); err != nil {
		t.Fatal(err)
	}
	old := cachedWorkspace(t, root, "old", 1, now.Add(-workspaceCacheMaxAge))
	if err := os.Symlink(outside, filepath.Join(old, "linked-data")); err != nil {
		t.Fatal(err)
	}
	oldTime := now.Add(-workspaceCacheMaxAge)
	if err := os.Chtimes(old, oldTime, oldTime); err != nil {
		t.Fatal(err)
	}
	if err := pruneWorkspaceCache(root, nil, now, 15, workspaceCacheMaxAge); err != nil {
		t.Fatal(err)
	}
	for _, dir := range []string{outside, keep, filepath.Join(root, "linked-workspace")} {
		if _, err := os.Stat(dir); err != nil {
			t.Fatalf("symlink target or recent workspace deleted: %v", err)
		}
	}
	if _, err := os.Stat(old); !os.IsNotExist(err) {
		t.Fatal("old workspace was not deleted")
	}
}

func TestOpenWorkspaceCachePrunesOnDemandAndProtectsLiveWorkspaces(t *testing.T) {
	root := t.TempDir()
	old := cachedWorkspace(t, root, "old", 1, time.Now().Add(-workspaceCacheMaxAge-time.Hour))
	current := cachedWorkspace(t, root, "current", 1, time.Now().Add(-workspaceCacheMaxAge-time.Hour))
	release, err := openWorkspaceCache(current)
	if err != nil {
		t.Fatal(err)
	}
	defer release()
	if _, err := os.Stat(old); !os.IsNotExist(err) {
		t.Fatal("opening a workspace did not prune the old cache")
	}
	// Even an old directory timestamp must not evict a live workspace.
	oldTime := time.Now().Add(-workspaceCacheMaxAge - time.Hour)
	if err := os.Chtimes(current, oldTime, oldTime); err != nil {
		t.Fatal(err)
	}
	nextRelease, err := openWorkspaceCache(filepath.Join(root, "next"))
	if err != nil {
		t.Fatal(err)
	}
	nextRelease()
	if _, err := os.Stat(current); err != nil {
		t.Fatal("live workspace deleted", err)
	}
}

func TestWorkspaceCacheReleaseAndQueryTouchLastUse(t *testing.T) {
	dir := filepath.Join(t.TempDir(), "workspace")
	release, err := openWorkspaceCache(dir)
	if err != nil {
		t.Fatal(err)
	}
	old := time.Now().Add(-workspaceCacheMaxAge - time.Hour)
	if err := os.Chtimes(dir, old, old); err != nil {
		t.Fatal(err)
	}
	s := newSession(t.TempDir())
	s.workspaceDir = dir
	s.workspaceClose = release
	if err := s.acquire(context.Background()); err != nil {
		t.Fatal(err)
	}
	s.release()
	info, err := os.Stat(dir)
	if err != nil || time.Since(info.ModTime()) > time.Minute {
		t.Fatal("query did not touch last use", err)
	}
	if err := os.Chtimes(dir, old, old); err != nil {
		t.Fatal(err)
	}
	s.stop()
	info, err = os.Stat(dir)
	if err != nil || time.Since(info.ModTime()) > time.Minute {
		t.Fatal("stop did not touch last use", err)
	}
	workspaceCache.Lock()
	defer workspaceCache.Unlock()
	if workspaceCache.active[dir] != 0 || s.workspaceClose != nil {
		t.Fatal("stopped session still pins workspace")
	}
}

func TestFailedStartReleasesWorkspaceCache(t *testing.T) {
	t.Setenv("JMAN_CACHE_HOME", t.TempDir())
	t.Setenv("JMAN_JDTLS", filepath.Join(t.TempDir(), "missing-launcher"))
	t.Setenv("JMAN_JDTLS_HOME", "")
	s := newSession(t.TempDir())
	if err := s.start(context.Background()); err == nil {
		t.Fatal("missing launcher should fail")
	}
	workspaceCache.Lock()
	defer workspaceCache.Unlock()
	if s.workspaceDir == "" || workspaceCache.active[s.workspaceDir] != 0 || s.workspaceClose != nil {
		t.Fatal("failed start still pins workspace")
	}
}
