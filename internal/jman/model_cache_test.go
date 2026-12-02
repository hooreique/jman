package jman

import (
	"context"
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

type modelCacheFixture struct {
	root    string
	counter string
	jar     string
	script  string
}

// The fake wrapper counts invocations and exports a model with one external jar.
func newModelCacheFixture(t *testing.T) *modelCacheFixture {
	t.Helper()
	t.Setenv("JMAN_CACHE_HOME", t.TempDir())
	t.Setenv("GRADLE_USER_HOME", t.TempDir())
	t.Setenv("JAVA_HOME", "")
	f := &modelCacheFixture{root: t.TempDir()}
	dir := t.TempDir()
	f.counter = filepath.Join(dir, "count")
	f.jar = filepath.Join(dir, "dep.jar")
	f.script = filepath.Join(dir, "model.gradle")
	for path, content := range map[string]string{
		f.jar:                                    "jar",
		f.script:                                 "// init script",
		filepath.Join(f.root, "settings.gradle"): "// settings",
	} {
		if err := os.WriteFile(path, []byte(content), 0600); err != nil {
			t.Fatal(err)
		}
	}
	t.Setenv("JMAN_GRADLE_MODEL", f.script)
	model, _ := json.Marshal(BuildModel{Contexts: []BuildContext{{Project: ":app", Artifacts: []Artifact{{Path: f.jar, Component: "x:y:1"}}}}})
	wrapper := "#!/bin/sh\necho x >> '" + f.counter + "'\ncat > \"$JMAN_MODEL_PATH\" <<'EOF'\n" + string(model) + "\nEOF\n"
	if err := os.WriteFile(filepath.Join(f.root, "gradlew"), []byte(wrapper), 0700); err != nil {
		t.Fatal(err)
	}
	return f
}

func (f *modelCacheFixture) runs(t *testing.T) int {
	t.Helper()
	b, err := os.ReadFile(f.counter)
	if os.IsNotExist(err) {
		return 0
	}
	if err != nil {
		t.Fatal(err)
	}
	return strings.Count(string(b), "x")
}

func (f *modelCacheFixture) load(t *testing.T, refresh bool) (*BuildModel, bool) {
	t.Helper()
	files, _, _, err := scanTree(f.root, false, []string{f.root})
	if err != nil {
		t.Fatal(err)
	}
	model, cached, err := loadModelCached(context.Background(), f.root, files, refresh)
	if err != nil {
		t.Fatal(err)
	}
	if model == nil || len(model.Contexts) != 1 || model.Contexts[0].Project != ":app" {
		t.Fatalf("unexpected model: %#v", model)
	}
	return model, cached
}

func (f *modelCacheFixture) expect(t *testing.T, name string, cached bool, runs int) {
	t.Helper()
	if _, got := f.load(t, false); got != cached || f.runs(t) != runs {
		t.Fatalf("%s: cached=%v runs=%d, want cached=%v runs=%d", name, got, f.runs(t), cached, runs)
	}
}

func TestModelCacheReusesModelForSameInputs(t *testing.T) {
	f := newModelCacheFixture(t)
	f.expect(t, "first load", false, 1)
	f.expect(t, "second load", true, 1)
	f.expect(t, "third load", true, 1)
}

func TestModelCacheInvalidatesOnInputChange(t *testing.T) {
	cases := map[string]func(t *testing.T, f *modelCacheFixture){
		"build file": func(t *testing.T, f *modelCacheFixture) {
			os.WriteFile(filepath.Join(f.root, "settings.gradle"), []byte("// changed"), 0600)
		},
		"init script": func(t *testing.T, f *modelCacheFixture) {
			os.WriteFile(f.script, []byte("// changed script"), 0600)
		},
		"offline": func(t *testing.T, f *modelCacheFixture) {
			os.WriteFile(filepath.Join(f.root, ".jman.json"), []byte(`{"offline":true}`), 0600)
		},
		"gradle java home": func(t *testing.T, f *modelCacheFixture) {
			os.WriteFile(filepath.Join(f.root, ".jman.json"), []byte(`{"gradleJavaHome":"/other/jdk"}`), 0600)
		},
		"gradle user properties": func(t *testing.T, f *modelCacheFixture) {
			os.WriteFile(filepath.Join(os.Getenv("GRADLE_USER_HOME"), "gradle.properties"), []byte("org.gradle.jvmargs=-Xmx1g"), 0600)
		},
		"gradle user init.d": func(t *testing.T, f *modelCacheFixture) {
			dir := filepath.Join(os.Getenv("GRADLE_USER_HOME"), "init.d")
			os.MkdirAll(dir, 0700)
			os.WriteFile(filepath.Join(dir, "extra.gradle"), []byte("// extra"), 0600)
		},
		"project property env": func(t *testing.T, f *modelCacheFixture) {
			t.Setenv("ORG_GRADLE_PROJECT_flavor", "paid")
		},
	}
	for name, change := range cases {
		t.Run(name, func(t *testing.T) {
			f := newModelCacheFixture(t)
			f.expect(t, "first load", false, 1)
			change(t, f)
			f.expect(t, "after change", false, 2)
			f.expect(t, "stable again", true, 2)
		})
	}
}

func TestModelCacheMissesWhenArtifactDisappears(t *testing.T) {
	f := newModelCacheFixture(t)
	f.expect(t, "first load", false, 1)
	if err := os.Remove(f.jar); err != nil {
		t.Fatal(err)
	}
	// The re-export reports the jar again; the cache must recover silently.
	f.expect(t, "missing jar", false, 2)
}

func TestModelCacheRefreshAlwaysReloads(t *testing.T) {
	f := newModelCacheFixture(t)
	f.expect(t, "first load", false, 1)
	if _, cached := f.load(t, true); cached || f.runs(t) != 2 {
		t.Fatalf("refresh used the cache: cached=%v runs=%d", cached, f.runs(t))
	}
	f.expect(t, "after refresh", true, 2)
}

func TestModelCacheIgnoresCorruptOrStaleFiles(t *testing.T) {
	for name, content := range map[string]string{
		"corrupt":         "{not json",
		"old version":     `{"version":0,"key":"k","model":{"contexts":[]}}`,
		"missing model":   `{"version":1,"key":"k"}`,
		"foreign key":     `{"version":1,"key":"other","model":{"contexts":[]}}`,
		"empty":           "",
		"unrelated shape": `[]`,
	} {
		t.Run(name, func(t *testing.T) {
			f := newModelCacheFixture(t)
			f.expect(t, "first load", false, 1)
			path := filepath.Join(modelDir(f.root), "cache.json")
			if err := os.WriteFile(path, []byte(content), 0600); err != nil {
				t.Fatal(err)
			}
			f.expect(t, "after damage", false, 2)
			f.expect(t, "rewritten", true, 2)
		})
	}
}

func TestModelCacheDoesNotStoreFailedExport(t *testing.T) {
	f := newModelCacheFixture(t)
	failing := "#!/bin/sh\necho x >> '" + f.counter + "'\nexit 1\n"
	if err := os.WriteFile(filepath.Join(f.root, "gradlew"), []byte(failing), 0700); err != nil {
		t.Fatal(err)
	}
	files, _, _, err := scanTree(f.root, false, []string{f.root})
	if err != nil {
		t.Fatal(err)
	}
	if _, _, err := loadModelCached(context.Background(), f.root, files, false); err == nil {
		t.Fatal("expected export failure")
	}
	if _, err := os.Stat(filepath.Join(modelDir(f.root), "cache.json")); !os.IsNotExist(err) {
		t.Fatalf("failed export was cached: %v", err)
	}
}

func TestModelCacheTracksCompositeBuildOutsideRoot(t *testing.T) {
	f := newModelCacheFixture(t)
	included := t.TempDir()
	if err := os.WriteFile(filepath.Join(included, "build.gradle"), []byte("// included"), 0600); err != nil {
		t.Fatal(err)
	}
	model, _ := json.Marshal(BuildModel{ProjectRoots: []string{included}, Contexts: []BuildContext{{Project: ":app"}}})
	wrapper := "#!/bin/sh\necho x >> '" + f.counter + "'\ncat > \"$JMAN_MODEL_PATH\" <<'EOF'\n" + string(model) + "\nEOF\n"
	if err := os.WriteFile(filepath.Join(f.root, "gradlew"), []byte(wrapper), 0700); err != nil {
		t.Fatal(err)
	}
	f.expect(t, "first load", false, 1)
	f.expect(t, "second load", true, 1)
	if err := os.WriteFile(filepath.Join(included, "build.gradle"), []byte("// included changed"), 0600); err != nil {
		t.Fatal(err)
	}
	f.expect(t, "included build changed", false, 2)
}
