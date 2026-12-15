package main

import (
	"bytes"
	"maps"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/anthony-cordani/kitt/internal/manifest"
	"github.com/anthony-cordani/kitt/internal/testutil"
)

func TestInitNoDefaultsFlag(t *testing.T) {
	testutil.IsolateHome(t)
	project := testutil.NewRepo(t)
	repo := testutil.NewRepo(t)
	testutil.Release(t, repo, "adr", "1.0.0")
	testutil.WriteFile(t, filepath.Join(repo, "kitt-defaults.toml"), "skills = [\"adr\"]\n")
	testutil.Commit(t, repo, "defaults")
	t.Chdir(project)
	var stdout, stderr bytes.Buffer
	if code := initCmd([]string{"--source", "demo=" + testutil.URL(repo), "--no-defaults"}, &stdout, &stderr); code != 0 {
		t.Fatalf("exit %d, stderr: %s", code, &stderr)
	}
	m, err := manifest.Load(filepath.Join(project, manifest.FileName))
	if err != nil || len(m.Skills) != 0 {
		t.Fatalf("manifest = %+v, %v", m, err)
	}
	if code := initCmd(nil, &stdout, &stderr); code != 0 {
		t.Fatalf("refresh exit %d, stderr: %s", code, &stderr)
	}
	if !strings.Contains(stdout.String(), "added default demo/adr\n") {
		t.Fatalf("stdout:\n%s", &stdout)
	}
}

func TestInitUsage(t *testing.T) {
	var stdout, stderr bytes.Buffer
	if code := initCmd([]string{"--help"}, &stdout, &stderr); code != 0 {
		t.Fatalf("exit %d, stderr: %s", code, &stderr)
	}
	if !strings.Contains(stderr.String(), "Usage: kitt init [-g] [--source alias=url]... [--no-defaults]\n") || !strings.Contains(stderr.String(), "do not add the default skills of the sources") {
		t.Fatalf("usage:\n%s", &stderr)
	}
}

func initTestProject(t *testing.T) (project, userManifest string) {
	t.Helper()
	testutil.IsolateHome(t)
	project = testutil.NewRepo(t)
	t.Chdir(project)
	path, err := manifest.GlobalPath()
	if err != nil {
		t.Fatal(err)
	}
	return project, path
}

func runInit(args ...string) (int, string, string) {
	var stdout, stderr bytes.Buffer
	code := run(append([]string{"init"}, args...), &stdout, &stderr)
	return code, stdout.String(), stderr.String()
}

func assertInitSources(t *testing.T, path string, want map[string]string) *manifest.Manifest {
	t.Helper()
	m, err := manifest.Load(path)
	if err != nil || !maps.Equal(m.Sources, want) {
		t.Fatalf("%s: manifest = %+v, error = %v, want sources %v", path, m, err, want)
	}
	return m
}

func TestInitGlobalSources(t *testing.T) {
	project, path := initTestProject(t)
	repo := testutil.NewRepo(t)
	testutil.Release(t, repo, "adr", "1.0.0")
	testutil.WriteFile(t, filepath.Join(repo, "kitt-defaults.toml"), "skills = [\"adr\"]\n")
	testutil.Commit(t, repo, "defaults")
	url := testutil.URL(repo)
	other := testutil.URL(testutil.NewRepo(t))
	code, stdout, stderr := runInit("-g", "--source", "zulu="+other, "--source", "alpha="+url)
	if code != 0 || stderr != "" || stdout != path+"\nadded source alpha\nadded source zulu\n" {
		t.Fatalf("exit %d, stdout %q, stderr %q", code, stdout, stderr)
	}
	m := assertInitSources(t, path, map[string]string{"alpha": url, "zulu": other})
	if len(m.Skills) != 0 {
		t.Fatalf("global init installed skills: %v", m.Skills)
	}
	entries, err := os.ReadDir(project)
	if err != nil || len(entries) != 1 || entries[0].Name() != ".git" {
		t.Fatalf("project entries = %v, error = %v", entries, err)
	}
	for _, hook := range []string{"post-checkout", "post-merge", "pre-push"} {
		if _, err := os.Stat(filepath.Join(project, ".git", "hooks", hook)); !os.IsNotExist(err) {
			t.Fatalf("stat hook %s: %v, want missing", hook, err)
		}
	}
}

func TestInitGlobalExistingSource(t *testing.T) {
	_, path := initTestProject(t)
	url := testutil.URL(testutil.NewRepo(t))
	other := testutil.URL(testutil.NewRepo(t))
	before := "# preserve formatting\n[sources]\nzulu = \"" + url + "\"\n"
	testutil.WriteFile(t, path, before)
	code, stdout, stderr := runInit("-g", "--source", "zulu="+url)
	if code != 0 || stdout != path+"\n" || stderr != "" {
		t.Fatalf("same URL: exit %d, stdout %q, stderr %q", code, stdout, stderr)
	}
	if data, err := os.ReadFile(path); err != nil || string(data) != before {
		t.Fatalf("same URL rewrote manifest: %q, error = %v", data, err)
	}
	code, stdout, stderr = runInit("-g", "--source", "alpha="+other, "--source", "zulu="+other)
	if code != 1 || stdout != "" || stderr != "kitt init: source zulu already set to "+url+"\n" {
		t.Fatalf("different URL: exit %d, stdout %q, stderr %q", code, stdout, stderr)
	}
	if data, err := os.ReadFile(path); err != nil || string(data) != before {
		t.Fatalf("conflict rewrote manifest: %q, error = %v", data, err)
	}
}

func TestInitGlobalRejectsUnreachableSource(t *testing.T) {
	_, path := initTestProject(t)
	url := testutil.URL(testutil.NewRepo(t))
	missing := testutil.URL(filepath.Join(t.TempDir(), "missing"))
	code, stdout, stderr := runInit("-g", "--source", "alpha="+url, "--source", "zulu="+missing)
	if code != 1 || stdout != "" || !strings.Contains(stderr, "is not a reachable git repository") {
		t.Fatalf("exit %d, stdout %q, stderr %q", code, stdout, stderr)
	}
	if _, err := os.Stat(path); !os.IsNotExist(err) {
		t.Fatalf("stat user manifest: %v, want missing", err)
	}
}

func TestInitGlobalUsageErrors(t *testing.T) {
	_, path := initTestProject(t)
	stdin, writer, err := os.Pipe()
	if err != nil {
		t.Fatal(err)
	}
	if err := writer.Close(); err != nil {
		stdin.Close()
		t.Fatal(err)
	}
	original := os.Stdin
	os.Stdin = stdin
	t.Cleanup(func() {
		os.Stdin = original
		stdin.Close()
	})
	for _, tc := range []struct {
		args []string
		want string
	}{
		{[]string{"-g"}, "requires at least one --source"},
		{[]string{"-g", "--source", "alpha=" + testutil.URL(testutil.NewRepo(t)), "--no-defaults"}, "--no-defaults cannot be used with -g"},
	} {
		code, stdout, stderr := runInit(tc.args...)
		if code != 1 || stdout != "" || !strings.Contains(stderr, tc.want) || !strings.Contains(stderr, "Usage: kitt init [-g]") {
			t.Fatalf("%v: exit %d, stdout %q, stderr %q", tc.args, code, stdout, stderr)
		}
	}
	if _, err := os.Stat(path); !os.IsNotExist(err) {
		t.Fatalf("stat user manifest: %v, want missing", err)
	}
}

func TestInitInheritsUserSources(t *testing.T) {
	project, _ := initTestProject(t)
	repo := testutil.NewRepo(t)
	testutil.Release(t, repo, "adr", "1.0.0")
	testutil.WriteFile(t, filepath.Join(repo, "kitt-defaults.toml"), "skills = [\"adr\"]\n")
	testutil.Commit(t, repo, "defaults")
	url := testutil.URL(repo)
	other := testutil.URL(testutil.NewRepo(t))
	if code, _, stderr := runInit("-g", "--source", "zulu="+other, "--source", "alpha="+url); code != 0 {
		t.Fatalf("global init exit %d, stderr %q", code, stderr)
	}
	code, stdout, stderr := runInit()
	if code != 0 || stderr != "" || !strings.Contains(stdout, "using user-level sources: alpha, zulu\n") || strings.Contains(stdout, "Skills repository URL") {
		t.Fatalf("project init exit %d, stdout %q, stderr %q", code, stdout, stderr)
	}
	m := assertInitSources(t, filepath.Join(project, manifest.FileName), map[string]string{"alpha": url, "zulu": other})
	if m.Skills["adr"] == nil {
		t.Fatal("inherited default skill missing")
	}
}

func TestInitProjectSourcesTakePrecedence(t *testing.T) {
	for _, existing := range []bool{false, true} {
		name := "explicit source"
		if existing {
			name = "existing project"
		}
		t.Run(name, func(t *testing.T) {
			project, path := initTestProject(t)
			userURL := testutil.URL(testutil.NewRepo(t))
			if code, _, stderr := runInit("-g", "--source", "user="+userURL); code != 0 {
				t.Fatalf("global init exit %d, stderr %q", code, stderr)
			}
			projectURL := testutil.URL(testutil.NewRepo(t))
			projectPath := filepath.Join(project, manifest.FileName)
			before := "# keep existing manifest\n[sources]\nlocal = \"" + projectURL + "\"\n"
			args := []string{"--source", "local=" + projectURL}
			if existing {
				testutil.WriteFile(t, projectPath, before)
				args = nil
			}
			code, stdout, stderr := runInit(args...)
			if code != 0 || stderr != "" || strings.Contains(stdout, "using user-level sources") {
				t.Fatalf("exit %d, stdout %q, stderr %q", code, stdout, stderr)
			}
			assertInitSources(t, projectPath, map[string]string{"local": projectURL})
			assertInitSources(t, path, map[string]string{"user": userURL})
			if existing {
				if data, err := os.ReadFile(projectPath); err != nil || string(data) != before {
					t.Fatalf("existing manifest changed: %q, error = %v", data, err)
				}
			}
		})
	}
}

func TestInitMalformedUserManifest(t *testing.T) {
	project, path := initTestProject(t)
	testutil.WriteFile(t, path, "[sources\n")
	code, stdout, stderr := runInit()
	if code != 1 || stdout != "" || !strings.Contains(stderr, path) {
		t.Fatalf("exit %d, stdout %q, stderr %q", code, stdout, stderr)
	}
	if _, err := os.Stat(filepath.Join(project, manifest.FileName)); !os.IsNotExist(err) {
		t.Fatalf("stat project manifest: %v, want missing", err)
	}
}
