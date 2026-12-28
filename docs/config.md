# Configuration

File: `$XDG_CONFIG_HOME/gote/config.yaml` (default `~/.config/gote/config.yaml`). Unknown keys are an error. `gote config` prints the file with `semantic.api_key` shown as `<redacted>` (so output is safe to paste) and `gote config-edit` opens it. Config changes apply automatically: the next command notices the file changed and restarts the background server on the new config.

```yaml
notes_dir: ~/notes
editor: nvim
server: true
diagram_dir: diagrams
diagram_png: cache
date_format: iso
```

## Keys

| Key | Default | Meaning |
|---|---|---|
| `notes_dir` | required | Directory holding the notes. Must be an absolute path or start with `~` (expanded); a relative path is an error. Must exist. |
| `editor` | `$EDITOR`, then `vi` | Command used to open notes. Arguments and quoting are allowed (`code -w`, `"/opt/my editor/vim" -u NONE`). Content-search results open at the matching line (`+<line>`) only for `vi`, `vim`, `nvim` and `nano`; other editors open the file. |
| `server` | `true` | `false` runs every command in-process, as if `--no-server` were always set. |
| `new_note_dir` | absent (top of `notes_dir`) | Folder, inside `notes_dir`, for new notes named without a folder (`new`, `open`, `quick save`). `gote new projects/x` still means `projects/x.md`. Same rules as `diagram_dir`. |
| `daily_note` | `daily/{date}_daily` | Path of the daily note inside `notes_dir`; `{date}` becomes `yymmdd` and must be in the filename. To share daily notes with Obsidian's `YYMMDD` format in a `Notes` folder: `Notes/{date}`. |
| `diagram_dir` | `diagrams` | Directory, inside `notes_dir`, where new drawings are created. Must be relative with no `..` or dot-prefixed segments. |
| `diagram_png` | `cache` | Where drawing PNGs (`gote diagram render`) live: `cache` stores them under `$XDG_STATE_HOME/gote/renders/`, `sidecar` writes `<drawing>.png` next to each drawing (and drops the cache), `off` renders only when asked. Cache and sidecar PNGs are re-rendered by the server after each change; unused cache files are pruned. |
| `date_format` | `iso` | How `created:` and `modified:` search filters are written: `iso` (`2026`, `2026-03`, `2026-03-14`, `2026-03-14T10:30`) or `compact` (`yymmddhhmmss` prefixes of even length 2-12: `26`, `2603`, `260314`). Only the one configured form is accepted; anything else is an `invalid` error that names the token and the format. Dates gote prints and writes are always ISO 8601, and filename timestamps stay compact. |
| `semantic` | absent (disabled) | Semantic search block, below. |
| `sync` | absent (disabled) | Git commit-and-push of `notes_dir`, below. |

## `semantic`

Absent or empty disables semantic search. See [embedding.md](embedding.md) for setup.

```yaml
semantic:
  provider: openai
  base_url: https://api.openai.com/v1
  model: text-embedding-3-small
  api_key_cmd: "security find-generic-password -s gote -w"
  exclude_tags: [private]
```

| Key | Default | Meaning |
|---|---|---|
| `semantic.provider` | | `openai` (any OpenAI-compatible `/embeddings` endpoint) or `command`. |
| `semantic.base_url` | `https://api.openai.com/v1` | Endpoint root for `openai`. |
| `semantic.model` | `text-embedding-3-small` for `openai`; required for `command` | Embedding model name. Changing it re-embeds everything; `gote embed` asks for `--yes` first. |
| `semantic.dimensions` | `0` | When above 0, sent to the provider as `dimensions`. |
| `semantic.api_key` | | Literal key (`openai` only). Prefer the two options below; gote warns if the config file has any group or other permission bit set (run `chmod 600`). |
| `semantic.api_key_env` | | Name of an environment variable holding the key. The server inherits the environment of the shell that spawned it. |
| `semantic.api_key_cmd` | | Shell command that prints the key; 10 second timeout. |
| `semantic.embed_cmd` | | Shell command for `provider: command`. Reads `{"model","texts"}` on stdin, writes `{"embeddings"}` to stdout. |
| `semantic.batch_size` | `64` | Texts per embedding request. |
| `semantic.exclude_tags` | `[]` | Notes with any of these tags are never embedded. A note can also opt out with `semantic: false` in its frontmatter. |
| `semantic.price_per_mtok` | | Price per million tokens, used only for cost estimates. |

For `openai`, set exactly one of `api_key`, `api_key_env`, `api_key_cmd`.

## `sync`

Off unless `enabled: true`. When on, the background server commits changes in `notes_dir` once edits have been quiet for `commit_after`, then pushes the current branch to its upstream. It never pulls, merges or force-pushes.

```yaml
sync:
  enabled: true
  commit_after: 2m
  message: "gote: sync {host} {time}"
```

| Key | Default | Meaning |
|---|---|---|
| `sync.enabled` | `false` | Turns sync on. Needs `git` on `PATH`. The other keys are an error without it. |
| `sync.commit_after` | `2m` | How long notes must stay unchanged before a commit (Go duration, at least `1s`). |
| `sync.message` | `gote: sync {host} {time}` | Commit message. `{host}` is the hostname, `{time}` the local time as `2006-01-02 15:04:05`. |

Requirements, checked on every sync and reported as a stop when unmet: `notes_dir` is the top of a git work tree, `HEAD` is on a branch, and that branch has an upstream (`git push -u origin main` once). Commits use your git identity and hooks; git never prompts (`GIT_TERMINAL_PROMPT=0`, ssh `BatchMode=yes`), so credentials must already work non-interactively (ssh agent, credential helper).

Any failure, including a push rejected because the remote has commits you don't, stops sync. Every later `gote` command prints `gote: warning: notes sync stopped: ...` on stderr until you fix the cause (for a rejected push: `git pull` yourself) and run `gote sync`. A merge or rebase in progress only skips the cycle.

Sync runs only while the server does: the server starts with the first `gote` command, not at login. With `server: false` nothing syncs automatically; `gote sync` still works. Use one syncer: do not combine with another auto-commit tool (obsidian-git) on the same directory. With `diagram_png: sidecar`, the PNG written next to each drawing is committed and recommitted on every re-render; list them in `.gitignore` if you don't want that.

## Paths

| What | Where |
|---|---|
| Config | `$XDG_CONFIG_HOME/gote/config.yaml` |
| Templates | `$XDG_CONFIG_HOME/gote/templates/<name>.md` |
| State (mode 0700, owned by you; gote refuses a symlink or foreign-owned directory) | `$XDG_STATE_HOME/gote/` (default `~/.local/state/gote/`): `gote.db` (0600), `gote.sock`, `server.log`, `server.lock`, `web.json` (0600: web port and token), `renders/` (drawing PNG cache), `passphrase.lock` (count of wrong passphrases) |
| Trash | `<notes_dir>/.trash/` |
| Quick note | `<notes_dir>/.quick.md` |
