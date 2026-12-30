package main

import (
	"bytes"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/anthony-cordani/kitt/internal/install"
	"github.com/anthony-cordani/kitt/internal/scaffold"
	"github.com/anthony-cordani/kitt/internal/testutil"
	"github.com/anthony-cordani/kitt/internal/updatecheck"
)

func TestRunHelpListsEightCommands(t *testing.T) {
	var stdout, stderr bytes.Buffer
	if code := run([]string{"--help"}, &stdout, &stderr); code != 0 {
		t.Fatalf("exit %d\nstderr: %s", code, stderr.String())
	}
	for _, name := range []string{"init", "install", "remote", "upgrade", "list", "show", "doctor", "release"} {
		if !strings.Contains(stdout.String(), "\n  "+name+" ") {
			t.Errorf("stdout does not list %s\n%s", name, stdout.String())
		}
	}
}

func TestRunWithNoArgsExitsZero(t *testing.T) {
	var stdout, stderr bytes.Buffer
	if code := run(nil, &stdout, &stderr); code != 0 {
		t.Fatalf("exit %d\nstdout: %s\nstderr: %s", code, stdout.String(), stderr.String())
	}
}

func TestRunUnknownCommandPrintsUsage(t *testing.T) {
	var stdout, stderr bytes.Buffer
	if code := run([]string{"nope"}, &stdout, &stderr); code != 1 {
		t.Fatalf("exit %d, want 1", code)
	}
	if !strings.Contains(stderr.String(), "unknown command \"nope\"") {
		t.Fatalf("stderr missing unknown command:\n%s", stderr.String())
	}
	if !strings.Contains(stderr.String(), "Usage:") {
		t.Fatalf("stderr missing usage:\n%s", stderr.String())
	}
}

func TestRunSubcommandHelpExitsZero(t *testing.T) {
	for _, name := range []string{"init", "install", "remote", "upgrade", "list", "doctor", "release"} {
		t.Run(name, func(t *testing.T) {
			var stdout, stderr bytes.Buffer
			if code := run([]string{name, "-h"}, &stdout, &stderr); code != 0 {
				t.Fatalf("exit %d\nstdout: %s\nstderr: %s", code, stdout.String(), stderr.String())
			}
		})
	}
}

func TestRunRejectsBadArgumentCounts(t *testing.T) {
	testutil.IsolateHome(t)
	t.Chdir(t.TempDir())
	cases := [][]string{
		{"install", "a", "b"},
		{"upgrade", "a", "b"},
		{"list", "x"},
		{"doctor", "x"},
		{"release"},
		{"release", "a", "b"},
		{"init", "x"},
	}
	for _, args := range cases {
		t.Run(strings.Join(args, " "), func(t *testing.T) {
			var stdout, stderr bytes.Buffer
			if code := run(args, &stdout, &stderr); code != 1 {
				t.Fatalf("exit %d, want 1\nstderr: %s", code, stderr.String())
			}
		})
	}
}

func TestRunInitSourceFlagRequiresEquals(t *testing.T) {
	testutil.IsolateHome(t)
	t.Chdir(t.TempDir())
	var stdout, stderr bytes.Buffer
	if code := run([]string{"init", "--source", "bad"}, &stdout, &stderr); code != 1 {
		t.Fatalf("exit %d, want 1\nstderr: %s", code, stderr.String())
	}
	if !strings.Contains(stderr.String(), "alias=url") {
		t.Fatalf("stderr = %q", stderr.String())
	}
}

func TestRunManagedGitignore(t *testing.T) {
	testutil.IsolateHome(t)
	project := testutil.NewRepo(t)
	repo := testutil.NewRepo(t)
	testutil.Release(t, repo, "leaf", "1.0.0")
	testutil.WriteSkillRequires(t, repo, "review", "1.0.0", []string{"leaf@^1"})
	testutil.Commit(t, repo, "review 1.0.0")
	testutil.Git(t, repo, "tag", "review/v1.0.0")
	t.Chdir(project)

	const managed = "gitignore.skills = \"managed\"\n"
	const defaultIgnore = "# >>> kitt (managed by kitt, do not edit)\n/.agents/skills/\n/.claude/skills/\n# <<< kitt\n"
	const manualStatus = "?? .agents/skills/manual/SKILL.md\n?? .claude/skills/manual/SKILL.md"
	roots := []string{".agents/skills", ".claude/skills"}
	sources := "[sources]\ndemo = \"" + testutil.URL(repo) + "\"\n"
	manifest := filepath.Join(project, "kitt.toml")
	testutil.WriteFile(t, manifest, sources)

	read := func(path string) string {
		t.Helper()
		data, err := os.ReadFile(filepath.Join(project, path))
		if err != nil {
			t.Fatal(err)
		}
		return string(data)
	}
	assertDefaultIgnore := func() {
		t.Helper()
		if got := read(".gitignore"); got != defaultIgnore {
			t.Fatalf(".gitignore = %q, want %q", got, defaultIgnore)
		}
	}
	assertStatus := func(stage, want string) {
		t.Helper()
		got := testutil.Git(t, project, "status", "--porcelain=v1", "--untracked-files=all", "--", ".agents/skills", ".claude/skills")
		t.Logf("%s git status = %q", stage, got)
		if got != want {
			t.Fatalf("%s git status = %q, want %q", stage, got, want)
		}
	}
	assertRun := func(wantCode int, wantStderr string, args ...string) {
		t.Helper()
		var stdout, stderr bytes.Buffer
		if code := run(args, &stdout, &stderr); code != wantCode || !strings.Contains(stderr.String(), wantStderr) {
			t.Fatalf("%v exit %d, want %d with stderr containing %q\nstdout: %s\nstderr: %s", args, code, wantCode, wantStderr, stdout.String(), stderr.String())
		}
	}

	assertRun(0, "", "install", "demo/review@^1")
	assertDefaultIgnore()
	for _, root := range roots {
		testutil.WriteFile(t, filepath.Join(project, root, "manual", "SKILL.md"), "manual skill\n")
	}
	assertStatus("default", "")

	testutil.WriteFile(t, manifest, managed+read("kitt.toml"))
	if code, stdout, stderr := runDoctor(); code != 2 || !strings.Contains(stdout, "outdated: .gitignore kitt block") {
		t.Fatalf("doctor exit %d, want 2 with outdated .gitignore\nstdout: %s\nstderr: %s", code, stdout, stderr)
	}
	assertRun(0, "", "install")
	if code, stdout, stderr := runDoctor(); code != 0 {
		t.Fatalf("doctor exit %d, want 0\nstdout: %s\nstderr: %s", code, stdout, stderr)
	}

	agents := filepath.Join(project, "AGENTS.md")
	const agentsBody = "# Project\n"
	testutil.WriteFile(t, agents, agentsBody+"\n<!-- kitt:bootstrap -->\n")
	assertRun(0, "", "install")
	installed := []string{"review", "leaf", "kitt-bootstrap"}
	for _, root := range roots {
		for _, name := range installed {
			read(filepath.Join(root, name, "SKILL.md"))
		}
	}
	read(".agents/skills/.kitt-installed")
	for _, rel := range []string{".kitt-tmp-plan-123/skill/SKILL.md", ".kitt-tmp-backup-123/skill/SKILL.md", ".kitt-tmp-state-123", ".kitt-tmp-rollback-123"} {
		testutil.WriteFile(t, filepath.Join(project, ".agents", "skills", rel), "temporary\n")
	}
	assertStatus("managed with installed skills", manualStatus)

	testutil.WriteFile(t, agents, agentsBody)
	testutil.WriteFile(t, manifest, managed+sources)
	assertRun(0, "", "install")
	for _, root := range roots {
		for _, name := range installed {
			path := filepath.Join(project, root, name)
			if _, err := os.Lstat(path); !os.IsNotExist(err) {
				t.Fatalf("expected %s to be removed, stat error: %v", path, err)
			}
		}
		testutil.WriteFile(t, filepath.Join(project, root, "review", "SKILL.md"), "manual review skill\n")
	}
	assertStatus("managed after pruning", "?? .agents/skills/manual/SKILL.md\n?? .agents/skills/review/SKILL.md\n"+
		"?? .claude/skills/manual/SKILL.md\n?? .claude/skills/review/SKILL.md")

	testutil.WriteFile(t, manifest, sources)
	assertRun(0, "", "install")
	assertDefaultIgnore()
	assertStatus("default restored", "")

	testutil.WriteFile(t, manifest, "gitignore.skills = \"unknown\"\n"+sources)
	assertRun(1, "gitignore.skills", "install")
}

func TestRunDoctorExitCodes(t *testing.T) {
	testutil.IsolateHome(t)
	project := testutil.NewRepo(t)
	sources := map[string]string{"demo": testutil.URL(testutil.NewRepo(t))}
	if err := scaffold.Init(scaffold.Options{Root: project, Sources: sources, Out: io.Discard}); err != nil {
		t.Fatal(err)
	}

	t.Run("pending setup", func(t *testing.T) {
		t.Chdir(project)
		code, stdout, stderr := runDoctor()
		if code != 2 || !strings.Contains(stdout, "pending: AGENTS.md setup") {
			t.Fatalf("exit %d, want 2\nstdout: %s\nstderr: %s", code, stdout, stderr)
		}
	})
	t.Run("healthy", func(t *testing.T) {
		agents := filepath.Join(project, "AGENTS.md")
		data, err := os.ReadFile(agents)
		if err != nil {
			t.Fatal(err)
		}
		body := strings.Replace(string(data), "<!-- kitt:bootstrap -->\r\n", "", 1)
		body = strings.Replace(body, "<!-- kitt:bootstrap -->\n", "", 1)
		testutil.WriteFile(t, agents, body)
		t.Chdir(project)
		code, stdout, stderr := runDoctor()
		if code != 0 {
			t.Fatalf("exit %d, want 0\nstdout: %s\nstderr: %s", code, stdout, stderr)
		}
	})
	t.Run("problem", func(t *testing.T) {
		if err := os.Remove(filepath.Join(project, ".gitignore")); err != nil {
			t.Fatal(err)
		}
		t.Chdir(project)
		code, stdout, stderr := runDoctor()
		if code != 2 {
			t.Fatalf("exit %d, want 2\nstdout: %s\nstderr: %s", code, stdout, stderr)
		}
	})
	t.Run("no manifest", func(t *testing.T) {
		t.Chdir(t.TempDir())
		code, stdout, stderr := runDoctor()
		if code != 1 {
			t.Fatalf("exit %d, want 1\nstdout: %s\nstderr: %s", code, stdout, stderr)
		}
	})
}

func runDoctor() (int, string, string) {
	var stdout, stderr bytes.Buffer
	code := run([]string{"doctor"}, &stdout, &stderr)
	return code, stdout.String(), stderr.String()
}

func reviewProject(t *testing.T) {
	t.Helper()
	testutil.IsolateHome(t)
	project := testutil.NewRepo(t)
	skills := testutil.NewRepo(t)
	for _, version := range []string{"1.0.0", "1.4.0", "2.0.0"} {
		testutil.Release(t, skills, "review", version)
	}
	testutil.WriteFile(t, filepath.Join(project, "kitt.toml"), "[sources]\ndemo = \""+testutil.URL(skills)+"\"\n")
	t.Chdir(project)
}

func TestRunShowPrintsHeader(t *testing.T) {
	t.Run("project", func(t *testing.T) {
		reviewProject(t)
		var stdout, stderr bytes.Buffer
		if code := run([]string{"show", "review"}, &stdout, &stderr); code != 0 {
			t.Fatalf("exit %d\nstderr: %s", code, stderr.String())
		}
		if !strings.Contains(stdout.String(), "review 2.0.0 (demo)") {
			t.Fatalf("stdout = %q", stdout.String())
		}
	})
	t.Run("global", func(t *testing.T) {
		testutil.IsolateHome(t)
		repo := testutil.NewRepo(t)
		testutil.Release(t, repo, "review", "1.0.0")
		if err := install.AddSources(install.Options{Global: true, Out: io.Discard}, map[string]string{"demo": testutil.URL(repo)}); err != nil {
			t.Fatal(err)
		}
		t.Chdir(t.TempDir())
		var stdout, stderr bytes.Buffer
		if code := run([]string{"show", "-g", "review"}, &stdout, &stderr); code != 0 {
			t.Fatalf("exit %d\nstderr: %s", code, stderr.String())
		}
		if !strings.Contains(stdout.String(), "review 1.0.0 (demo)") {
			t.Fatalf("stdout = %q", stdout.String())
		}
	})
}

func TestRunShowUsageAndUnknown(t *testing.T) {
	reviewProject(t)
	for _, args := range [][]string{{"show"}, {"show", "a", "b"}} {
		t.Run(strings.Join(args, " "), func(t *testing.T) {
			var stdout, stderr bytes.Buffer
			if code := run(args, &stdout, &stderr); code != 1 {
				t.Fatalf("exit %d, want 1\nstderr: %s", code, stderr.String())
			}
			if !strings.Contains(stderr.String(), "Usage: kitt show") {
				t.Fatalf("stderr = %q", stderr.String())
			}
		})
	}
	var stdout, stderr bytes.Buffer
	if code := run([]string{"show", "nope"}, &stdout, &stderr); code != 1 {
		t.Fatalf("exit %d, want 1\nstderr: %s", code, stderr.String())
	}
	if !strings.Contains(stderr.String(), "kitt show:") {
		t.Fatalf("stderr = %q", stderr.String())
	}
}

func TestVersion(t *testing.T) {
	for _, arg := range []string{"--version", "version"} {
		var stdout, stderr bytes.Buffer
		if code := run([]string{arg}, &stdout, &stderr); code != 0 {
			t.Fatalf("run(%s) = %d, stderr %q", arg, code, stderr.String())
		}
		if got := stdout.String(); !strings.HasPrefix(got, "kitt ") || strings.TrimSpace(got) == "kitt" {
			t.Fatalf("run(%s) stdout = %q, want \"kitt <version>\"", arg, got)
		}
	}
}

func TestRunWithUpdateNotice(t *testing.T) {
	const notice = "Kitt update available 0.4.0 -> 9.9.9 (run: brew upgrade anthony-cordani/tap/kitt)\n"
	for _, tc := range []struct {
		name   string
		args   []string
		status int
		code   int
		notice bool
	}{
		{"version", []string{"--version"}, http.StatusOK, 0, true},
		{"command failure", []string{"nope"}, http.StatusOK, 1, true},
		{"server error", []string{"nope"}, http.StatusInternalServerError, 1, false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			var requests atomic.Int32
			server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				requests.Add(1)
				w.WriteHeader(tc.status)
				io.WriteString(w, `{"tag_name":"v9.9.9"}`)
			}))
			defer server.Close()
			var stdout, stderr bytes.Buffer
			now := time.Date(2026, time.November, 4, 12, 0, 0, 0, time.UTC)
			checker := &updatecheck.Checker{
				Current:   "0.4.0",
				URL:       server.URL,
				CachePath: filepath.Join(t.TempDir(), "update-check.json"),
				Hint:      "run: brew upgrade anthony-cordani/tap/kitt",
				Out:       &stderr,
				Now:       func() time.Time { return now },
				Wait:      10 * time.Second,
			}
			if code := runWithUpdateNotice(tc.args, &stdout, &stderr, checker); code != tc.code {
				t.Errorf("exit %d, want %d", code, tc.code)
			}
			if tc.code == 0 {
				if got, want := stdout.String(), "kitt "+currentVersion()+"\n"; got != want {
					t.Errorf("stdout = %q, want %q", got, want)
				}
				if got := stderr.String(); got != notice {
					t.Errorf("stderr = %q, want %q", got, notice)
				}
			} else {
				if stdout.Len() != 0 {
					t.Errorf("stdout = %q, want empty", stdout.String())
				}
				var want bytes.Buffer
				run(tc.args, io.Discard, &want)
				if tc.notice {
					want.WriteString(notice)
				}
				if got := stderr.String(); got != want.String() {
					t.Errorf("stderr = %q, want %q", got, want.String())
				}
			}
			if got := requests.Load(); got != 1 {
				t.Errorf("requests = %d, want 1", got)
			}
		})
	}
}

func TestRunWithUpdateNoticeNil(t *testing.T) {
	var stdout, stderr bytes.Buffer
	if code := runWithUpdateNotice([]string{"--version"}, &stdout, &stderr, nil); code != 0 {
		t.Errorf("exit %d, want 0", code)
	}
	if got, want := stdout.String(), "kitt "+currentVersion()+"\n"; got != want {
		t.Errorf("stdout = %q, want %q", got, want)
	}
	if stderr.Len() != 0 {
		t.Errorf("stderr = %q, want empty", stderr.String())
	}
}
