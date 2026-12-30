<p align="center">
  <img src="assets/header.svg" alt="kitt" width="720">
</p>

Install, pin and publish AI agent skills per project, straight from git.

kitt gives every project the same AI setup on every machine: an `AGENTS.md` the assistants read first, team rules, a project memory, and a set of [Agent Skills](https://agentskills.io) pinned to exact versions in a versioned `kitt.toml`. Skills stay in your own git repositories: kitt hosts nothing, it resolves and installs.

- **Pinned**: `kitt.toml` records the version, the commit and a content hash of every skill. A clone gets exactly the same skills.
- **Per project or per user**: project skills only load in that project (`kitt install`), user skills load everywhere (`kitt install -g`).
- **Every assistant**: skills live in `.agents/skills/` (read by Codex, Copilot and OpenCode); kitt links them into `.claude/skills/` for Claude Code.
- **Git only**: kitt runs your `git`, with your credentials. No token, no account, no telemetry.

## Install

```sh
brew install anthony-cordani/tap/kitt          # macOS, Linux
scoop bucket add kitt https://github.com/anthony-cordani/scoop-bucket
scoop install kitt                              # Windows
winget install AnthonyCordani.kitt              # Windows (winget)
go install github.com/anthony-cordani/kitt/cmd/kitt@latest
```

Binaries for every platform are also attached to each [GitHub release](https://github.com/anthony-cordani/kitt/releases). kitt needs `git` in your `PATH`.

### Update notice

When a newer kitt release exists, kitt prints one line on stderr with the command to run. It asks GitHub for the latest release at most once a day and sends nothing else. Nothing is printed outside a terminal or when `CI` is set. Set `KITT_NO_UPDATE_CHECK=1` to turn it off. kitt never updates itself.

## Quick start

```sh
cd my-project
kitt init                  # asks for your skills repository, writes the project files
kitt install review@^1     # adds a skill, pins it in kitt.toml
git add -A && git commit -m "Set up AI assistants"
```

No skills repository yet? Start from the public sample [kitt-skills](https://github.com/anthony-cordani/kitt-skills) (humanizer, spec-first, review): `kitt init --source kitt-skills=https://github.com/anthony-cordani/kitt-skills.git`, then `kitt install humanizer`. It also serves as a template for your own skills repository.

Then open your AI assistant in the project and ask it to set up the project. It runs the `kitt-bootstrap` skill: it fills in `AGENTS.md` from the code, proposes rules in `RULES.md`, writes the first project docs, then removes the setup marker.

A teammate who clones the project runs `kitt init` once, which installs the git hooks and the skills. After that, the hook keeps skills in sync on every pull and checkout.

### Default skills

A source can declare default skills in `kitt-defaults.toml` at its root on its default branch. List names without versions:

```toml
skills = ["adr", "code-review"]
```

Only `kitt init` adds these defaults, using the same version constraint and dependency installation as `kitt install <alias>/<skill>`. Re-run `kitt init` to pick up defaults a source added later. Already pinned skills are left untouched, regardless of their source or constraint. Source errors produce warnings and init continues.

Use `kitt init --no-defaults` to skip defaults for one run. To skip specific defaults on every run, add this to the project's `kitt.toml`:

```toml
[defaults]
skip = ["team/adr"]
```

## What kitt writes in a project

| Path | Versioned | Role |
|---|---|---|
| `kitt.toml` | yes | Skill sources and pinned skills |
| `AGENTS.md` | yes | What every assistant reads first; includes the project memory index and the kitt section |
| `RULES.md` | yes | Team rules, for humans and assistants, checked in review |
| `.agents/docs/` | yes | Project memory: one Markdown file per non-obvious topic, in subfolders if you want |
| `.agents/skills/` | no by default | Installed skills (restored by `kitt install`) |
| `.claude/skills/<name>` | no by default | Links for Claude Code, one per skill |
| `.gitignore` | yes | A block managed by kitt for the unversioned paths |
| `.git/hooks/post-merge`, `post-checkout`, `pre-push` | no | Run `kitt install` after a pull or a checkout; warn about stale project docs before a push without ever blocking it |

kitt no longer creates CLAUDE.md: Claude Code reads AGENTS.md. `kitt install` removes the `@AGENTS.md` CLAUDE.md it created in earlier versions.

kitt never overwrites a file it did not create. On a project that already has an `AGENTS.md`, `kitt init` appends what is missing: the project memory section and the kitt section. If `AGENTS.md` already mentions kitt, it leaves that text alone and says so. The Skills section written by an older kitt is replaced in place. Existing git hooks (git-lfs, husky through `core.hooksPath`) are kept: kitt appends its own block.

## Commands

| Command | What it does |
|---|---|
| `kitt init [-g] [--source alias=url]… [--no-defaults]` | Writes missing project files and installs git hooks and skills. With `-g`, saves reachable skills repositories to the user `kitt.toml` for new projects. |
| `kitt install` | Restores every skill exactly as pinned in `kitt.toml`. Fast and offline when nothing changed. |
| `kitt install [source/]skill[@constraint]` | Adds a skill and pins it. The source can be omitted when only one source has a skill of that name. |
| `kitt remote [-g]` | Lists configured skill sources, sorted by alias. |
| `kitt remote add <name> <url>` | Adds a skill source (`-g` goes before `add` for user-level sources). |
| `kitt remote rm <name>` | Removes an unused skill source (`-g` goes before `rm` for user-level sources). |
| `kitt upgrade [skill] [--major]` | Moves skills to their newest release in the same major version, showing the diff of each skill. `--major` allows a new major version. Also moves transitive dependencies within their dependents' ranges. Exact pins (`1.2.0`) are kept. |
| `kitt list` | Installed skills, the skills available in each source with their latest release, and the updates `kitt upgrade` would apply. |
| `kitt show [source/]skill[@constraint]` | Shows a skill's description, the version pinned here and its published versions, without installing anything. Defaults to the latest release. Only the source cache is written. |
| `kitt doctor` | Reports drift: skill modified locally, missing link, outdated `.gitignore` block or docs index, stale project docs. Also checks dependency pins, sources, cycles, snapshots, `via` and orphans. Exit code 2 when something is wrong. Changes nothing. |
| `kitt doctor --docs` | Checks only the project docs; needs neither skills nor a manifest. Exit code 2 when problems are found, 1 outside a project root. |
| `kitt doctor --warn` | Prints problems only; always exits 0 unless the check itself fails. |
| `kitt release <skill>` | In a skills repository: tags and pushes a new version of a skill (see below). |
| `kitt --version` | Prints the installed version. |

`kitt init -g --source alias=url` creates or updates the user `kitt.toml` with skills repositories (repeatable `--source`). It only saves source settings. In a project without a `kitt.toml`, `kitt init` uses those sources if you omit `--source`. If there are no user-level sources, it prompts in a terminal.

`install`, `upgrade`, `list`, `show`, `remote` and `doctor` take `-g` to work on user-level skills instead of the current project. The first time, give the skills repository: `kitt install -g --source alias=url <skill>` creates the user `kitt.toml` (repeatable `--source`). In a project that already has a `kitt.toml`, `kitt install --source alias=url` or `kitt remote add alias url` adds the source to it.

### Version constraints

| Constraint | Picks |
|---|---|
| *(none)* | The latest release, saved as `^<version>` |
| `^1`, `^1.2`, `^1.2.3` | The latest release with major 1, at least the given version |
| `1.2.3` | Exactly 1.2.3, never upgraded |

Without a range, `kitt install foo` selects the latest release, including when `foo` is already direct. An existing transitive-only skill is promoted to direct and keeps its pin. A skill without any release is pinned to the latest commit of the default branch.

## Skill dependencies

Declare requirements in `SKILL.md` frontmatter:

```yaml
metadata:
  version: "2.0.0"
  requires: "code-review@^1.0.0 public/security@^1 adr@1.2.3"
```

Use a space-separated string: kitt < 0.2.0 reads metadata values as strings and fails on a YAML list, so a list in a published skill breaks consumers still on 0.1.x. kitt >= 0.2.0 also accepts a list.

kitt reads `metadata.requires` as skill dependencies whenever a string or list entry contains `@`. If a skill uses `metadata.requires` for something else (such as `node@18`), it must not use `@` there or kitt treats it as a skill dependency; values without `@` (such as `python3`) are ignored.

Use `name@constraint` for the same source or `alias/name@constraint` for another source configured in `[sources]`. A constraint is mandatory: only exact `X.Y.Z` and caret `^X[.Y[.Z]]` are accepted. Caret means the same major at or above the floor, including major zero: `^0.2` accepts later `0.x` releases. Dependencies must have published releases; a branch-tip pin cannot satisfy a requirement.

- `install <skill>` resolves its dependencies and reuses compatible pins; `install` restores the pinned set. Installing an existing transitive skill without a range marks it direct and keeps its pin.
- `upgrade` also moves transitive dependencies to the newest release allowed by their dependents' ranges. `--major` never overrides a dependent's range and prints a note when it blocks a newer major. It checks the resulting dependency graph, including every dependent's range. There is one version per skill name per scope (project or user); conflicting ranges or sources fail with all requesters listed and apply nothing.
- `list` shows a dependency tree, shared skills and direct installs when dependency edges or transitive-only entries exist; otherwise it keeps the flat table. `doctor` checks dependency consistency offline and reports orphaned transitive skills. Orphans are kept; there is no remove command.
- `release <skill>` validates every immediate requirement before creating a tag: syntax, known alias, a matching published release and the skill's presence at that release. Bare requirements use the selected release remote (`--remote`, default `origin`); qualified requirements use the skills repository root's `kitt.toml`, never the user manifest. Local-only tags do not count.

In `kitt.toml`, `direct` defaults to `true`; transitive-only entries have `direct = false` and no generated `version` constraint. `via` lists sorted, unique immediate parent names, including for direct installs that are also dependencies. `resolved.requires` snapshots the pinned requirements with explicit aliases; `[]` means a known leaf, while an absent key means legacy/unknown metadata. Kitt keeps these dependency keys while edges or transitive-only entries remain, including retained orphans:

```toml
[skills.code-review]
source = "team"
direct = false
via = ["review"]
[skills.code-review.resolved]
version = "1.4.0"
commit = "9f1c2e7a…"
hash = "h1:Lr…"
requires = []
```

**Projects and skills using dependencies need kitt >= 0.2.0.** Projects without dependencies keep the existing manifest format. Older kitt rejects `direct`, `via` and `resolved.requires` as unknown keys and does not resolve `metadata.requires`; update teammates, CI and hook installations before sharing dependencies.

## `kitt.toml`

```toml
[sources]
team = "git@gitlab.example.com:ai/skills.git"
public = "https://github.com/someone/skills.git"

[skills.review]
source = "team"
version = "^1.4.0"
[skills.review.resolved]          # written by kitt
version = "1.4.0"
commit = "9f1c2e7a…"
hash = "h1:Lr…"
```

You can edit `[sources]` and the `source` / `version` of a skill by hand; `kitt install` resolves and pins entries that have no `resolved` block. A `version` edit that excludes the current pin makes install and upgrade fail with a stale-pin error. Restore a range that includes the pin, or delete that skill's `resolved` block and run `kitt install` to resolve it again. After changing a skill's source, clear its `resolved` block too. User-level skills use the same format in `~/Library/Application Support/kitt/kitt.toml` (macOS), `~/.config/kitt/kitt.toml` (Linux) or `%AppData%\kitt\kitt.toml` (Windows), and install into `~/.agents/skills/`.

### Keep local skills in Git

By default, kitt ignores all of `.agents/skills/` and `.claude/skills/`. To version your own skills alongside installed ones, add this line at the top of the project's `kitt.toml`, before any table headers:

```toml
gitignore.skills = "managed"
```

Run `kitt install`. The generated block now ignores the local `.kitt-installed` registry, reserved `.kitt-tmp-*` paths under `.agents/skills/`, each installed skill (including dependencies and `kitt-bootstrap` when present), and its matching Claude link. Git can track skills you add by hand. Other ignore rules still apply, and files already tracked stay tracked.

Remove the setting and run `kitt install` to restore the default block. Use `kitt doctor` to check for drift. Update kitt on all machines that run it, including via Git hooks, before opting in. Older versions reject the new key.

## Project memory

`.agents/docs/` holds what the code does not say: a flow, a decision, a trap. `AGENTS.md` tells assistants to check it before exploring the code, and kitt keeps its index up to date.

Docs can live in subfolders, such as `.agents/docs/adrs/`: kitt indexes and checks them all. A `README.md` stays out of the index, in any folder.

```markdown
---
title: Drive sync flow
description: How a Drive change reaches the RAG corpus, and where it can fail.
paths:
  - src/sync/**
verified: 3f2a9c1e…
---
```

`kitt doctor` reports a document as stale when the code under `paths` changed after the `verified` commit. The pre-push hook warns about stale docs and never blocks a push.

### In CI

A stale doc means the code under `paths` changed since `verified`, not that the doc is wrong. Warn by default and fail only if the project wants it: `kitt doctor --docs --warn` warns, with GitHub annotations under GitHub Actions; `kitt doctor --docs` fails with exit code 2.

CI needs the full history: use `fetch-depth: 0` for `actions/checkout`, or `GIT_DEPTH: 0` on GitLab. On GitLab, `kitt doctor --docs` with `allow_failure: {exit_codes: [2]}` shows a warning on the job.

## Skills repositories

Any git repository can be a source if it follows this layout:

```
skills/
  review/
    SKILL.md          # Agent Skills format, version in metadata.version
    references/…
  adr/
    SKILL.md
```

```markdown
---
name: review
description: Review a diff against RULES.md. Use before opening a merge request.
metadata:
  version: "1.4.0"
---
```

- One directory per skill under `skills/`; the directory name is the skill name (lowercase letters, digits and hyphens).
- A release of a skill is a git tag `<name>/v<X.Y.Z>`, e.g. `review/v1.4.0`. Each skill has its own versions.
- Use semantic versioning: major when the assistant behaves differently, minor for an addition, patch for wording.
- Names starting with `kitt-` are reserved.

### Publishing a version

1. Change the skill and bump `metadata.version` in its `SKILL.md`, in a merge request.
2. Once it is merged, from an up-to-date default branch: `kitt release review`.

`kitt release` refuses to publish unless you are on the default branch, level with the remote, with a clean working tree, a version greater than the last release, and changes in the skill since that release. It then creates the tag and pushes it.

### Who can publish (configure your git host)

kitt does not manage permissions: your git host does. Protect two things.

**GitHub**

1. *Settings → Rules → Rulesets → New branch ruleset*: target the default branch, enable *Require a pull request before merging*.
2. *New tag ruleset*: target the pattern `*/v*`, enable *Restrict creations*, *Restrict updates* and *Restrict deletions*, and add the people or teams allowed to publish to the bypass list.

**GitLab**

1. *Settings → Repository → Protected branches*: protect the default branch, *Allowed to push and merge: No one*, *Allowed to merge: Maintainers*.
2. *Settings → Repository → Protected tags*: protect the wildcard `*/v*`, *Allowed to create: Maintainers*.

With protected tags, `kitt release` from someone not allowed fails at the push, and kitt removes the local tag.

## License

[MIT](LICENSE)
