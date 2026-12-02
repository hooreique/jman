package jman

import (
	"context"
	"encoding/json"
	"os"
	"os/exec"
	"path/filepath"
	"sort"
	"strconv"
	"strings"
)

const modelCacheVersion = 1

// A cached Gradle model is reused only when every input that can change the
// export is unchanged. Dynamic versions and SNAPSHOT updates are invisible to
// these inputs on purpose; `jman refresh` is the explicit way to pick them up.
type modelCacheEntry struct {
	Version  int         `json:"version"`
	Key      string      `json:"key"`
	External string      `json:"external"`
	Model    *BuildModel `json:"model"`
}

func modelDir(root string) string {
	return filepath.Join(CacheDir(), "models", digest([]byte(root))[:24])
}

// loadModelCached returns the model and whether it came from the cache. files
// is the scan that was current when the model was requested.
func loadModelCached(ctx context.Context, root string, files map[string]string, refresh bool) (*BuildModel, bool, error) {
	script := os.Getenv("JMAN_GRADLE_MODEL")
	if !isGradleProject(root) || script == "" {
		model, e := loadModel(ctx, root)
		return model, false, e
	}
	key, ok := modelCacheKey(root, script, files)
	path := filepath.Join(modelDir(root), "cache.json")
	if ok && !refresh {
		if model := readModelCache(path, root, key); model != nil {
			return model, true, nil
		}
	}
	model, e := loadModel(ctx, root)
	if e == nil && model != nil && ok {
		if external, err := externalBuildDigest(root, model); err == nil {
			writeModelCache(path, modelCacheEntry{Version: modelCacheVersion, Key: key, External: external, Model: model})
		}
	}
	return model, false, e
}

func readModelCache(path, root, key string) *BuildModel {
	b, e := os.ReadFile(path)
	if e != nil {
		return nil
	}
	var entry modelCacheEntry
	if json.Unmarshal(b, &entry) != nil || entry.Version != modelCacheVersion || entry.Key != key || entry.Model == nil {
		return nil
	}
	// A deleted jar would otherwise surface as ARTIFACT_CHANGED. Re-exporting
	// lets Gradle restore or re-resolve it.
	for _, artifact := range entry.Model.artifactPaths() {
		if _, e := os.Stat(artifact); e != nil {
			return nil
		}
	}
	external, e := externalBuildDigest(root, entry.Model)
	if e != nil || external != entry.External {
		return nil
	}
	return entry.Model
}

func writeModelCache(path string, entry modelCacheEntry) {
	b, e := json.Marshal(entry)
	if e != nil {
		return
	}
	_ = writeFileAtomic(filepath.Dir(path), filepath.Base(path), b)
}

// The key must be computable before the model exists. Build files inside the
// root come from the current scan; everything the scan cannot see (tooling,
// JDK, Gradle user configuration) is added explicitly.
func modelCacheKey(root, script string, files map[string]string) (string, bool) {
	scriptDigest, e := fileDigest(script)
	if e != nil {
		return "", false
	}
	var config Config
	if b, e := os.ReadFile(filepath.Join(root, ".jman.json")); e == nil {
		if json.Unmarshal(b, &config) != nil {
			return "", false
		}
	}
	// Files outside the root belong to composite builds; they are validated
	// through the model's project roots instead (externalBuildDigest). Using
	// only in-root files keeps the key stable no matter how wide the scan was.
	var names []string
	for path := range files {
		if filepath.Ext(path) != ".java" && withinRoot(path, root) {
			names = append(names, path)
		}
	}
	sort.Strings(names)
	var inputs strings.Builder
	for _, path := range names {
		inputs.WriteString(path + "\x00" + files[path] + "\n")
	}
	javaHome := config.GradleJavaHome
	if javaHome == "" {
		javaHome = os.Getenv("JAVA_HOME")
	}
	if javaHome == "" {
		javaHome = resolvedExecutable("java")
	}
	parts := []string{
		"v" + strconv.Itoa(modelCacheVersion),
		digest([]byte(inputs.String())),
		resolvedExecutable(gradleExecutable(root)),
		javaHome,
		scriptDigest,
		boolText(config.Offline),
		gradleUserHomeDigest(),
		gradleProjectEnvironment(),
	}
	return digest([]byte(strings.Join(parts, "\x00"))), true
}

func boolText(v bool) string {
	if v {
		return "1"
	}
	return "0"
}

// Resolve symlinks so a different Gradle or JDK distribution (for example a new
// Nix store path) changes the key even though the command name does not.
func resolvedExecutable(name string) string {
	path := name
	if !strings.ContainsRune(name, filepath.Separator) {
		found, e := exec.LookPath(name)
		if e != nil {
			return name
		}
		path = found
	}
	if resolved, e := filepath.EvalSymlinks(path); e == nil {
		return resolved
	}
	return path
}

func gradleUserHomeDigest() string {
	home := os.Getenv("GRADLE_USER_HOME")
	if home == "" {
		user, e := os.UserHomeDir()
		if e != nil {
			return ""
		}
		home = filepath.Join(user, ".gradle")
	}
	paths := []string{filepath.Join(home, "gradle.properties")}
	if entries, e := os.ReadDir(filepath.Join(home, "init.d")); e == nil {
		for _, entry := range entries {
			if !entry.IsDir() {
				paths = append(paths, filepath.Join(home, "init.d", entry.Name()))
			}
		}
	}
	sort.Strings(paths)
	var inputs strings.Builder
	for _, path := range paths {
		if hash, e := fileDigest(path); e == nil {
			inputs.WriteString(path + "\x00" + hash + "\n")
		}
	}
	return digest([]byte(inputs.String()))
}

// ORG_GRADLE_PROJECT_* variables become Gradle project properties.
func gradleProjectEnvironment() string {
	var vars []string
	for _, entry := range os.Environ() {
		if strings.HasPrefix(entry, "ORG_GRADLE_PROJECT_") {
			vars = append(vars, entry)
		}
	}
	sort.Strings(vars)
	return digest([]byte(strings.Join(vars, "\x00")))
}

// Composite builds live outside the root, so the first scan (root only) cannot
// have hashed them. Hash their build inputs from the model's project roots.
func externalBuildDigest(root string, model *BuildModel) (string, error) {
	var roots []string
	for _, projectRoot := range model.ProjectRoots {
		if !withinRoot(projectRoot, root) {
			roots = append(roots, projectRoot)
		}
	}
	sort.Strings(roots)
	var kept []string
	for _, projectRoot := range roots {
		if len(kept) > 0 && withinRoot(projectRoot, kept[len(kept)-1]) {
			continue
		}
		kept = append(kept, projectRoot)
	}
	var inputs strings.Builder
	for _, projectRoot := range kept {
		_, _, build, e := scanTree(projectRoot, false, model.ProjectRoots)
		if e != nil {
			return "", e
		}
		inputs.WriteString(projectRoot + "\x00" + build + "\n")
	}
	return digest([]byte(inputs.String())), nil
}

// Publish with rename so readers never observe a partially written file.
func writeFileAtomic(dir, name string, b []byte) error {
	f, err := os.CreateTemp(dir, ".tmp-*")
	if err != nil {
		return err
	}
	defer os.Remove(f.Name())
	if _, err = f.Write(b); err == nil {
		err = f.Sync()
	}
	if closeErr := f.Close(); err == nil {
		err = closeErr
	}
	if err != nil {
		return err
	}
	return os.Rename(f.Name(), filepath.Join(dir, name))
}
