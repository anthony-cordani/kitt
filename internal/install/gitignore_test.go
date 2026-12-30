package install_test

import (
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"testing"
	"time"

	"github.com/anthony-cordani/kitt/internal/manifest"
	"github.com/anthony-cordani/kitt/internal/templates"
	"github.com/anthony-cordani/kitt/internal/testutil"
)

const defaultIgnoreBlock = "# >>> kitt (managed by kitt, do not edit)\n/.agents/skills/\n/.claude/skills/\n# <<< kitt\n"
const reviewIgnoreRules = "/.agents/skills/review/\n/.claude/skills/review\n"
const ignoreDrift = "outdated: .gitignore kitt block (run kitt install)"

func managedIgnoreBlock(rules string) string {
	return "# >>> kitt (managed by kitt, do not edit)\n/.agents/skills/.kitt-installed\n/.agents/skills/.kitt-tmp-*\n" + rules + "# <<< kitt\n"
}

func assertGitignore(t *testing.T, project, want string) {
	t.Helper()
	if got := readText(t, filepath.Join(project, ".gitignore")); got != want {
		t.Fatalf(".gitignore = %q, want %q", got, want)
	}
}

func setManagedGitignore(t *testing.T, project string, managed bool) {
	t.Helper()
	path := filepath.Join(project, manifest.FileName)
	m := loadManifest(t, path)
	m.Gitignore = nil
	if managed {
		m.Gitignore = &manifest.Gitignore{Skills: "managed"}
	}
	if err := m.Save(path); err != nil {
		t.Fatal(err)
	}
}

func TestManagedGitignoreModeSwitch(t *testing.T) {
	project, _ := standard(t)
	path := filepath.Join(project, ".gitignore")
	mustAdd(t, project, "demo/review@^1")
	assertGitignore(t, project, defaultIgnoreBlock)

	const prefix = "# keep before\r\n/build/ \r\n"
	const suffix = "\r\n# keep after\nlocal"
	testutil.WriteFile(t, path, prefix+defaultIgnoreBlock+suffix)
	pin := skillEntry(t, project, "review").Resolved
	setManagedGitignore(t, project, true)

	before := snapshot(t, project)
	n, out := mustDoctor(t, project)
	assertSameTree(t, before, snapshot(t, project))
	if n != 1 || strings.Count(out, ignoreDrift) != 1 {
		t.Errorf("Doctor before restore = %d, %q, want one gitignore drift finding", n, out)
	}

	mustRestore(t, project)
	want := prefix + managedIgnoreBlock(reviewIgnoreRules) + suffix
	assertGitignore(t, project, want)
	if n, out := mustDoctor(t, project); n != 0 || out != "ok\n" {
		t.Fatalf("Doctor after restore = %d, %q", n, out)
	}

	old := time.Unix(1_600_000_000, 0)
	if err := os.Chtimes(path, old, old); err != nil {
		t.Fatal(err)
	}
	info, err := os.Stat(path)
	if err != nil {
		t.Fatal(err)
	}
	mustRestore(t, project)
	assertGitignore(t, project, want)
	after, err := os.Stat(path)
	if err != nil {
		t.Fatal(err)
	}
	if !after.ModTime().Equal(info.ModTime()) {
		t.Fatalf(".gitignore was rewritten on no-op restore: %v -> %v", info.ModTime(), after.ModTime())
	}

	setManagedGitignore(t, project, false)
	assertSingleProblem(t, project, ignoreDrift)
	mustRestore(t, project)
	assertGitignore(t, project, prefix+defaultIgnoreBlock+suffix)
	if got := skillEntry(t, project, "review").Resolved; got.Commit != pin.Commit || got.Hash != pin.Hash {
		t.Fatalf("bare restore changed the pin: %+v -> %+v", pin, got)
	}
}

func TestManagedGitignoreSortedDependenciesAndPruning(t *testing.T) {
	f := dependencyScope(t, false)
	setManagedGitignore(t, f.root, true)
	dependencyRelease(t, f.repo, "leaf", "1.0.0")
	dependencyRelease(t, f.repo, "root", "1.0.0", "leaf@^1")
	dependencyRelease(t, f.repo, "alpha", "1.0.0")
	f.add(t, "root")
	if skillEntry(t, f.root, "leaf").IsDirect() {
		t.Fatal("leaf should be installed as a dependency")
	}
	assertGitignore(t, f.root, managedIgnoreBlock(
		"/.agents/skills/leaf/\n/.agents/skills/root/\n/.claude/skills/leaf\n/.claude/skills/root\n"))

	f.add(t, "alpha")
	assertGitignore(t, f.root, managedIgnoreBlock(
		"/.agents/skills/alpha/\n/.agents/skills/leaf/\n/.agents/skills/root/\n"+
			"/.claude/skills/alpha\n/.claude/skills/leaf\n/.claude/skills/root\n"))

	m := loadManifest(t, f.path)
	delete(m.Skills, "root")
	delete(m.Skills, "leaf")
	f.save(t, m)
	f.restore(t)
	assertGitignore(t, f.root, managedIgnoreBlock("/.agents/skills/alpha/\n/.claude/skills/alpha\n"))
	for _, name := range []string{"leaf", "root"} {
		assertMissing(t, skillPath(f.root, name))
		assertMissing(t, claudePath(f.root, name))
	}
}

func TestManagedGitignoreBootstrap(t *testing.T) {
	project, _ := standard(t)
	setManagedGitignore(t, project, true)
	agents := filepath.Join(project, "AGENTS.md")
	testutil.WriteFile(t, agents, "# Project\n\n"+templates.BootstrapMarker+"\n")
	mustAdd(t, project, "demo/review@^1")
	assertLinkResolves(t, claudePath(project, "kitt-bootstrap"), skillPath(project, "kitt-bootstrap"))
	assertGitignore(t, project, managedIgnoreBlock(
		"/.agents/skills/kitt-bootstrap/\n/.agents/skills/review/\n/.claude/skills/kitt-bootstrap\n/.claude/skills/review\n"))

	assertSingleProblem(t, project, "pending: AGENTS.md setup")
	testutil.WriteFile(t, agents, strings.Replace(readText(t, agents), templates.BootstrapMarker+"\n", "", 1))
	assertSingleProblem(t, project, ignoreDrift)
	mustRestore(t, project)
	assertMissing(t, skillPath(project, "kitt-bootstrap"))
	assertMissing(t, claudePath(project, "kitt-bootstrap"))
	assertGitignore(t, project, managedIgnoreBlock(reviewIgnoreRules))
}

func TestManagedGitignoreForeignPaths(t *testing.T) {
	project, _ := standard(t)
	setManagedGitignore(t, project, true)
	manual := filepath.Join(skillPath(project, "manual"), "SKILL.md")
	foreign := filepath.Join(claudePath(project, "review"), "LOCAL.md")
	testutil.WriteFile(t, manual, "manual skill\n")
	testutil.WriteFile(t, foreign, "foreign entry\n")
	mustAdd(t, project, "demo/review@^1")
	assertGitignore(t, project, managedIgnoreBlock("/.agents/skills/review/\n"))
	assertSingleProblem(t, project, "foreign entry: .claude/skills/review is not a kitt link")

	if got := readText(t, foreign); got != "foreign entry\n" {
		t.Fatalf("foreign Claude entry changed: %q", got)
	}
	if err := os.RemoveAll(claudePath(project, "review")); err != nil {
		t.Fatal(err)
	}
	mustRestore(t, project)
	assertLinkResolves(t, claudePath(project, "review"), skillPath(project, "review"))
	assertGitignore(t, project, managedIgnoreBlock(reviewIgnoreRules))
	if got := readText(t, manual); got != "manual skill\n" {
		t.Fatalf("manual skill changed: %q", got)
	}
}

func TestManagedGitignoreDoctorUsesPresentPaths(t *testing.T) {
	project, _ := standard(t)
	setManagedGitignore(t, project, true)
	mustAdd(t, project, "demo/review@^1")
	state := skillPath(project, ".kitt-installed")
	testutil.WriteFile(t, state, "review\nmissing\nfile\nreview\n")
	testutil.WriteFile(t, skillPath(project, "file"), "not a directory\n")
	if runtime.GOOS != "windows" {
		if err := os.Symlink(skillPath(project, "review"), skillPath(project, "alias")); err != nil {
			t.Fatal(err)
		}
		testutil.WriteFile(t, state, readText(t, state)+"alias\n")
	}
	if n, out := mustDoctor(t, project); n != 0 || out != "ok\n" {
		t.Fatalf("Doctor with stale registry entries = %d, %q", n, out)
	}

	if runtime.GOOS == "windows" {
		return
	}
	link := claudePath(project, "review")
	if err := os.Remove(link); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink("missing", link); err != nil {
		t.Fatal(err)
	}
	before := snapshot(t, project)
	n, out := mustDoctor(t, project)
	if n != 2 || !strings.Contains(out, ignoreDrift) || !strings.Contains(out, "foreign entry: .claude/skills/review") {
		t.Fatalf("Doctor with broken link = %d, %q", n, out)
	}
	assertSameTree(t, before, snapshot(t, project))
	mustRestore(t, project)
	assertGitignore(t, project, managedIgnoreBlock("/.agents/skills/review/\n"))
}

func TestManagedGitignoreDoctorLegacyOwnership(t *testing.T) {
	for _, registry := range []string{"missing", "empty"} {
		t.Run(registry, func(t *testing.T) {
			project, _ := standard(t)
			setManagedGitignore(t, project, true)
			mustAdd(t, project, "demo/review@^1")
			state := skillPath(project, ".kitt-installed")
			if registry == "missing" {
				if err := os.Remove(state); err != nil {
					t.Fatal(err)
				}
			} else {
				testutil.WriteFile(t, state, "")
			}
			before := snapshot(t, project)
			if n, out := mustDoctor(t, project); n != 0 || out != "ok\n" {
				t.Fatalf("Doctor with legacy ownership = %d, %q", n, out)
			}
			assertSameTree(t, before, snapshot(t, project))

			testutil.WriteFile(t, filepath.Join(project, ".gitignore"), managedIgnoreBlock(""))
			before = snapshot(t, project)
			assertSingleProblem(t, project, ignoreDrift)
			assertSameTree(t, before, snapshot(t, project))

			mustRestore(t, project)
			assertGitignore(t, project, managedIgnoreBlock(reviewIgnoreRules))
		})
	}
}
