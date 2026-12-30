// Package install pins and installs skills from a kitt manifest.
package install

import (
	"errors"
	"fmt"
	"io"
	"io/fs"
	"maps"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"slices"
	"sort"
	"strings"

	"github.com/anthony-cordani/kitt/internal/manifest"
	"github.com/anthony-cordani/kitt/internal/skill"
	"github.com/anthony-cordani/kitt/internal/source"
	"github.com/anthony-cordani/kitt/internal/templates"
)

const (
	gitignoreStart = "# >>> kitt (managed by kitt, do not edit)"
	gitignoreEnd   = "# <<< kitt"
	tempPrefix     = ".kitt-tmp-"
)

// Options selects where skills are installed.
type Options struct {
	Global bool      // user level instead of project
	Root   string    // project root (used when Global is false)
	Out    io.Writer // progress messages
}

// Restore installs every skill of the manifest exactly as pinned, pinning entries that are not yet resolved.
func Restore(opts Options) error {
	return planAndInstall(opts, nil)
}

// Add resolves ref ("[source/]skill[@constraint]"), plans its closure, and installs it.
func Add(opts Options, ref string) error {
	return planAndInstall(opts, &ref)
}

// AddSources adds sources to the target's kitt.toml: the user-level one with -g, created when it
// is missing, or the project's one, which must already exist (creating a project is kitt init's
// job). Only kitt.toml is written. Every URL is checked before anything is written; an alias
// already set to another URL is an error, one already set to the same URL is a no-op.
func AddSources(opts Options, sources map[string]string) error {
	p, err := locate(opts)
	if err != nil {
		return err
	}
	return addSources(p, sources, opts.Out, false)
}

// InitGlobalSources records sources for new projects and displays the user manifest path.
func InitGlobalSources(sources map[string]string, out io.Writer) error {
	path, err := manifest.GlobalPath()
	if err != nil {
		return err
	}
	return addSources(paths{manifest: path, global: true}, sources, out, true)
}

func addSources(p paths, sources map[string]string, out io.Writer, initGlobal bool) error {
	m, err := manifest.Load(p.manifest)
	created := errors.Is(err, fs.ErrNotExist)
	if created {
		if !p.global {
			return fmt.Errorf("no kitt.toml here: run kitt init --source <alias>=<url>")
		}
		m = &manifest.Manifest{Sources: map[string]string{}, Skills: map[string]*manifest.Skill{}}
	} else if err != nil {
		return err
	}
	var added []string
	for _, alias := range slices.Sorted(maps.Keys(sources)) {
		url := sources[alias]
		existing, known := m.Sources[alias]
		if known && existing != url {
			return fmt.Errorf("source %s already set to %s", alias, existing)
		}
		if !known || initGlobal {
			if err := source.Check(url); err != nil {
				return fmt.Errorf("source %s: %s is not a reachable git repository", alias, url)
			}
		}
		if !known {
			m.Sources[alias] = url
			added = append(added, alias)
		}
	}
	if len(added) != 0 {
		if err := m.Save(p.manifest); err != nil {
			return err
		}
	}
	out = outputOf(out)
	if initGlobal {
		fmt.Fprintln(out, p.manifest)
	} else if created && len(added) != 0 {
		fmt.Fprintf(out, "created %s\n", p.manifest)
	}
	for _, alias := range added {
		fmt.Fprintf(out, "added source %s\n", alias)
	}
	return nil
}

// paths are the directories for one install target.
type paths struct {
	global    bool
	root      string
	manifest  string
	skillsDir string
	claudeDir string
	installed *installedState
}

func locate(opts Options) (paths, error) {
	if opts.Global {
		home, err := os.UserHomeDir()
		if err != nil {
			return paths{}, fmt.Errorf("locate home dir: %w", err)
		}
		mf, err := manifest.GlobalPath()
		if err != nil {
			return paths{}, err
		}
		return paths{
			global:    true,
			root:      home,
			manifest:  mf,
			skillsDir: filepath.Join(home, ".agents", "skills"),
			claudeDir: filepath.Join(home, ".claude", "skills"),
		}, nil
	}
	return paths{
		root:      opts.Root,
		manifest:  filepath.Join(opts.Root, manifest.FileName),
		skillsDir: filepath.Join(opts.Root, ".agents", "skills"),
		claudeDir: filepath.Join(opts.Root, ".claude", "skills"),
	}, nil
}

func load(p paths) (*manifest.Manifest, error) {
	m, err := manifest.Load(p.manifest)
	if err == nil {
		return m, nil
	}
	if errors.Is(err, fs.ErrNotExist) {
		if p.global {
			return nil, fmt.Errorf("%s not found: run kitt install -g --source <alias>=<url> <skill>", p.manifest)
		}
		return nil, fmt.Errorf("kitt.toml not found in %s: run kitt init, or create it with a [sources] table", p.root)
	}
	return nil, err
}

func openFetch(alias, url string) (*source.Source, error) {
	src, err := source.Open(alias, url)
	if err != nil {
		return nil, fmt.Errorf("open source %s: %w", alias, err)
	}
	if err := src.Fetch(); err != nil {
		return nil, fmt.Errorf("fetch source %s: %w", alias, err)
	}
	return src, nil
}

func hashMatches(dest, want string) (bool, error) {
	info, err := os.Lstat(dest)
	if err != nil {
		if errors.Is(err, fs.ErrNotExist) {
			return false, nil
		}
		return false, fmt.Errorf("stat skill: %w", err)
	}
	if !info.IsDir() {
		return false, nil
	}
	got, err := skill.Hash(dest)
	if err != nil {
		return false, fmt.Errorf("hash skill %s: %w", filepath.Base(dest), err)
	}
	return got == want, nil
}

func versionLabel(version, commit string) string {
	if version != "" {
		return version
	}
	return shortCommit(commit)
}

func shortCommit(commit string) string {
	if len(commit) < 7 {
		return commit
	}
	return commit[:7]
}

func sortedNames(skills map[string]*manifest.Skill) []string {
	names := make([]string, 0, len(skills))
	for name := range skills {
		names = append(names, name)
	}
	sort.Strings(names)
	return names
}

func outputOf(w io.Writer) io.Writer {
	if w == nil {
		return io.Discard
	}
	return w
}

// syncLinks makes .claude/skills point at each managed skill.
// Project installs also drop links kitt previously created for skills that are gone.
func syncLinks(p paths, names []string, previouslyInstalled map[string]bool, out io.Writer) error {
	if len(names) > 0 {
		if err := os.MkdirAll(p.claudeDir, 0o755); err != nil {
			return fmt.Errorf("create claude skills dir: %w", err)
		}
	}
	for _, name := range names {
		if err := ensureLink(p, name, out); err != nil {
			return err
		}
	}
	if p.global {
		return nil
	}
	return pruneLinks(p, names, previouslyInstalled)
}

func ensureLink(p paths, name string, out io.Writer) error {
	link := filepath.Join(p.claudeDir, name)
	dest := filepath.Join(p.skillsDir, name)
	if _, err := os.Lstat(link); err != nil {
		if !errors.Is(err, fs.ErrNotExist) {
			return fmt.Errorf("stat %s: %w", link, err)
		}
		return createLink(p, link, dest, name)
	}
	if sameDir(link, dest) {
		return nil
	}
	fmt.Fprintf(out, "warning: %s is not managed by kitt, left untouched\n", link)
	return nil
}

func createLink(p paths, link, dest, name string) error {
	if runtime.GOOS == "windows" {
		abs, err := filepath.Abs(dest)
		if err != nil {
			return fmt.Errorf("resolve skill %s: %w", name, err)
		}
		if err := validateJunctionPaths(link, abs); err != nil {
			return err
		}
		cmd := exec.Command("cmd", "/c", "mklink", "/J", link, abs)
		configureJunctionCommand(cmd, link, abs)
		msg, err := cmd.CombinedOutput()
		if err != nil {
			text := strings.TrimSpace(string(msg))
			if text != "" {
				return fmt.Errorf("create junction %s: %s: %w", link, text, err)
			}
			return fmt.Errorf("create junction %s: %w", link, err)
		}
		return nil
	}
	target, err := symlinkTarget(p, name)
	if err != nil {
		return err
	}
	if err := os.Symlink(target, link); err != nil {
		return fmt.Errorf("create symlink %s: %w", link, err)
	}
	return nil
}

// symlinkTarget is relative inside a project and absolute for a user install.
func symlinkTarget(p paths, name string) (string, error) {
	if p.global {
		return filepath.Abs(filepath.Join(p.skillsDir, name))
	}
	return "../../.agents/skills/" + name, nil
}

func pruneLinks(p paths, names []string, previouslyInstalled map[string]bool) error {
	entries, err := os.ReadDir(p.claudeDir)
	if err != nil {
		if errors.Is(err, fs.ErrNotExist) {
			return nil
		}
		return fmt.Errorf("read claude skills dir: %w", err)
	}
	absSkills, err := filepath.Abs(p.skillsDir)
	if err != nil {
		return fmt.Errorf("resolve skills dir: %w", err)
	}
	for _, ent := range entries {
		name := ent.Name()
		if slices.Contains(names, name) || !previouslyInstalled[name] {
			continue
		}
		link := filepath.Join(p.claudeDir, name)
		target, err := os.Readlink(link)
		if err != nil {
			continue
		}
		absTarget, err := absoluteLinkTarget(p.claudeDir, target)
		if err != nil {
			return err
		}
		if !withinDir(absSkills, absTarget) {
			continue
		}
		if err := os.Remove(link); err != nil {
			return fmt.Errorf("remove link %s: %w", link, err)
		}
	}
	return nil
}

func absoluteLinkTarget(claudeDir, target string) (string, error) {
	if !filepath.IsAbs(target) {
		target = filepath.Join(claudeDir, target)
	}
	abs, err := filepath.Abs(target)
	if err != nil {
		return "", fmt.Errorf("resolve link target: %w", err)
	}
	return abs, nil
}

func withinDir(root, target string) bool {
	rel, err := filepath.Rel(root, target)
	if err != nil || rel == ".." || strings.HasPrefix(rel, ".."+string(filepath.Separator)) || filepath.IsAbs(rel) {
		return false
	}
	return true
}

// pruneSkills removes project skill directories that are not managed.
func pruneSkills(state *installedState, managed []string, out io.Writer) error {
	dir := state.dir
	entries, err := os.ReadDir(dir)
	if err != nil {
		if errors.Is(err, fs.ErrNotExist) {
			return nil
		}
		return fmt.Errorf("read skills dir: %w", err)
	}
	names := make([]string, len(entries))
	for i, ent := range entries {
		names[i] = ent.Name()
	}
	sort.Strings(names)
	for _, name := range names {
		if slices.Contains(managed, name) || name == installedFile || strings.HasPrefix(name, tempPrefix) {
			continue
		}
		if !state.names[name] {
			fmt.Fprintf(out, "warning: .agents/skills/%s is not managed by kitt, left untouched\n", name)
			continue
		}
		if err := os.RemoveAll(filepath.Join(dir, name)); err != nil {
			return fmt.Errorf("remove %s: %w", name, err)
		}
		if err := state.remove(name); err != nil {
			return err
		}
		fmt.Fprintf(out, "removed %s\n", name)
	}
	for name := range state.names {
		if !slices.Contains(managed, name) {
			if err := state.remove(name); err != nil {
				return err
			}
		}
	}
	return nil
}

func writeGitignore(root, block string) error {
	path := filepath.Join(root, ".gitignore")
	data, err := os.ReadFile(path)
	if err != nil && !errors.Is(err, fs.ErrNotExist) {
		return fmt.Errorf("read .gitignore: %w", err)
	}
	updated, changed := mergeGitignore(string(data), block)
	if !changed {
		return nil
	}
	if err := os.WriteFile(path, []byte(updated), 0o644); err != nil {
		return fmt.Errorf("write .gitignore: %w", err)
	}
	return nil
}

func mergeGitignore(existing, block string) (string, bool) {
	if start, end, ok := findManagedBlock(existing); ok {
		updated := existing[:start] + block + existing[end:]
		return updated, updated != existing
	}
	if existing == "" {
		return block, true
	}
	updated := existing
	if !strings.HasSuffix(updated, "\n") {
		updated += "\n"
	}
	updated += block
	return updated, updated != existing
}

func renderGitignore() string {
	var b strings.Builder
	b.WriteString(gitignoreStart)
	b.WriteByte('\n')
	b.WriteString("/.agents/skills/\n")
	b.WriteString("/.claude/skills/\n")
	b.WriteString(gitignoreEnd)
	b.WriteByte('\n')
	return b.String()
}

func projectGitignore(p paths, m *manifest.Manifest, active bool) (string, error) {
	if m.Gitignore == nil || m.Gitignore.Skills != "managed" {
		return renderGitignore(), nil
	}
	state := p.installed
	if state == nil {
		// Doctor uses the same ownership evidence with writes deferred.
		var err error
		state, err = readInstalledWithMode(p, m, true)
		if err != nil {
			return "", err
		}
		for _, name := range sortedNames(m.Skills) {
			if err := state.adopt(name, m.Skills[name]); err != nil {
				return "", err
			}
		}
	}

	var b strings.Builder
	b.WriteString(gitignoreStart + "\n")
	b.WriteString("/.agents/skills/" + installedFile + "\n")
	b.WriteString("/.agents/skills/" + tempPrefix + "*\n")
	var claude []string
	for _, name := range slices.Sorted(maps.Keys(state.names)) {
		if !active && name == templates.BootstrapSkill {
			continue
		}
		dest := filepath.Join(p.skillsDir, name)
		info, err := os.Lstat(dest)
		if errors.Is(err, fs.ErrNotExist) {
			continue
		}
		if err != nil {
			return "", fmt.Errorf("stat installed skill %s: %w", name, err)
		}
		if !info.IsDir() {
			continue
		}
		b.WriteString("/.agents/skills/" + name + "/\n")
		if sameDir(filepath.Join(p.claudeDir, name), dest) {
			claude = append(claude, name)
		}
	}
	for _, name := range claude {
		b.WriteString("/.claude/skills/" + name + "\n")
	}
	b.WriteString(gitignoreEnd + "\n")
	return b.String(), nil
}

// findManagedBlock returns the byte range of the managed block, including the
// newline that ends the closing marker when it has one.
func findManagedBlock(s string) (start, end int, ok bool) {
	start = lineIndex(s, gitignoreStart)
	if start < 0 {
		return 0, 0, false
	}
	rest := skipLine(s, start)
	rel := lineIndex(s[rest:], gitignoreEnd)
	if rel < 0 {
		return 0, 0, false
	}
	return start, skipLine(s, rest+rel), true
}

func lineIndex(s, marker string) int {
	for from := 0; from <= len(s); {
		i := strings.Index(s[from:], marker)
		if i < 0 {
			return -1
		}
		abs := from + i
		if lineMatch(s, abs, len(marker)) {
			return abs
		}
		from = abs + 1
	}
	return -1
}

func lineMatch(s string, abs, n int) bool {
	if abs > 0 && s[abs-1] != '\n' {
		return false
	}
	end := abs + n
	if end > len(s) {
		return false
	}
	return end == len(s) || s[end] == '\n' || s[end] == '\r'
}

func skipLine(s string, i int) int {
	for i < len(s) && s[i] != '\n' {
		i++
	}
	if i < len(s) {
		return i + 1
	}
	return i
}

// sameDir reports whether two paths reach the same directory once links are followed.
// It compares file identities, not resolved paths: on Windows filepath.EvalSymlinks
// does not follow the junctions kitt creates.
func sameDir(a, b string) bool {
	ia, err := os.Stat(a)
	if err != nil {
		return false
	}
	ib, err := os.Stat(b)
	if err != nil {
		return false
	}
	return os.SameFile(ia, ib)
}

// validateManifestNames runs before any manifest key can reach a filesystem path.
func validateManifestNames(m *manifest.Manifest) error {
	for _, name := range sortedNames(m.Skills) {
		if err := skill.ValidName(name); err != nil {
			reason := strings.TrimPrefix(err.Error(), fmt.Sprintf("invalid skill name %q: ", name))
			return fmt.Errorf("invalid skill name in kitt.toml: %q: %s", name, reason)
		}
		if strings.HasPrefix(name, "kitt-") {
			return fmt.Errorf("invalid skill name in kitt.toml: %q: skill names starting with kitt- are reserved", name)
		}
	}
	return nil
}

func validateJunctionPaths(link, target string) error {
	if strings.ContainsAny(link, "&|<>^%!\"") || strings.ContainsAny(target, "&|<>^%!\"") {
		return fmt.Errorf("cannot create a junction for a path containing one of & | < > ^ %% ! \"")
	}
	return nil
}

// cmd.exe treats '=' as a separator in unquoted arguments. Quote both native,
// absolute paths even when Go's ordinary argument quoting would omit quotes.
func junctionCommandLine(link, target string) string {
	return fmt.Sprintf(`cmd /c mklink /J "%s" "%s"`, link, target)
}
