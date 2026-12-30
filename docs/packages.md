# Packages

Install extra extensions, skills, prompts, and themes.

```bash
pigo install npm:some-package
pigo install git:github.com/org/repo
pigo install /path/to/local
pigo list
pigo update --extensions
pigo remove some-package
```

Root `-e npm:<pkg>` / `-e git:<url>` install for the current process only and do
not write settings. Use `pigo install` when the next session should auto-load
the package.

`pigo config` toggles discovered resources. `--local` writes
`cwd/.pigo/settings.json`. `--approve` / `--no-approve` override project trust
for that command.

`pigo update` flags: `--self`, `--extensions`, `--models`, `--all`, `--force`,
`--extension <name>`.

If a wrapper or another package manager provides pigo, set
`PIGO_SELF_UPDATE_COMMAND` or the global `selfUpdateCommand` setting so
`pigo update` runs that command instead of the built-in GitHub updater:

```sh
export PIGO_SELF_UPDATE_COMMAND="mise use -g pigo@{version}"
```

`pigo update` runs it only when GitHub has a newer release, or when `--force`
is set. It replaces `{packageName}`, `{version}`, and `{installSpec}`
(`{packageName}@{version}`) with that release. The environment value is split
on spaces. For arguments with spaces, use `selfUpdateCommand` in
`~/.pigo/agent/settings.json`, an argv array such as
`["nix", "profile", "upgrade", "pigo"]`. The environment variable wins over
the setting. Project settings cannot set this command. `pigo update --extensions`
does not run it. If the command exits non-zero, the update fails.

## Manifest

A package root may include `package.json`:

```json
{
  "pigo": {
    "extensions": ["bin/my-ext"],
    "skills": ["skills"],
    "prompts": ["prompts"],
    "themes": ["themes"]
  }
}
```

Without a manifest, pigo looks for `extensions/`, spawnable binaries, and
`.js` / `.ts` files under `~/.pigo/agent/extensions/`.

Settings entries: `packages[]`, plus top-level `extensions` / `skills` /
`prompts` / `themes`. Package entries may set `autoload` and per-kind filters.

See [extensions.md](extensions.md) for how binaries are spawned.
