---
name: pctl
description: Use the pctl command line to switch power and lights by friendly name — power on/off/cycle Tasmota and Shelly plugs, Netgear PoE switch ports and KAUF bulbs, set brightness and color, run group actions, read status, and set up or validate the pctl config. Use whenever the user asks to power-cycle, turn on/off, dim, recolor or check a device, outlet, PoE port, lamp or group that pctl manages, or to add a device to the pctl config.
---

# pctl

`pctl` controls power and lights by friendly name. Each outlet, relay, bulb or
PoE port is named once in a config file; after that the name is all you need,
whatever device or protocol sits behind it.

| Device family | Controls |
|---|---|
| Tasmota plugs, relays, bulbs | Power; brightness, color, color temperature on bulbs |
| Shelly plugs and relays (Gen1, Gen2+) | Power only (no dimmers or RGBW) |
| KAUF bulbs (ESPHome) | Power, brightness, RGB color, color temperature |
| Netgear PoE switches (GS305EP/EPP, GS308EP/EPP, GS316EP/EPP) | PoE power per port ("off" disables PoE; the data link stays up) |

## Grammar

```text
pctl [global flags] <target> [action] [value...]
pctl [global flags] <command> [args...]
```

A **target** is a thing, an alias or a group. Names are case-insensitive.
Global flags may appear anywhere; after the target, `-10` or `+10%` is a level,
not a flag.

## Workflow for an agent

1. **Discover names first. Never guess.** Run `pctl -o json list` to get every
   thing (name, aliases, location, capabilities, protect mode) and group.
   Use `pctl groups <group>` to see a group's named actions and steps.
2. **Preview anything destructive** with `-n` / `--dry-run`, especially `off`,
   `cycle`, `toggle` and group actions. Dry run touches nothing.
3. **Run with `-o json`** when you need to read the result, and check the exit
   code.
4. **Do not pass `--force` on your own.** A refusal (exit 3) means the thing is
   protected. Tell the user and ask before retrying with `-f`. Power-cycling a
   protected device can take down something they care about.
5. Confirm with `pctl -o json status <target>` if the outcome matters.

## Target actions

| Action | Meaning |
|---|---|
| `on` | Power on; applies the thing's `default_on` brightness/color if set |
| `off` | Power off |
| `toggle` | Invert. A group moves as a unit: any member on → all off, else all on |
| `cycle [duration]` | Off, wait, on. Default is the device's native cycle or 5s; e.g. `cycle 10s` |
| `status` or nothing | Show state, plus brightness, color, power draw where available |
| `brightness <level>` or `<level>` | Set brightness and turn on |
| `color <color>` or `<color>` | Set color and turn on |
| `<level> <color>` | Both, either order |
| `<group-action>` | A named action defined on a group, e.g. `startup` |

**Levels:** a named level (see `pctl levels`), `40`, `40%`, `+10`, `-10`.
Absolute is 1–100 (use `off`, not 0); relative values clamp to 1–100.

**Colors:** a named color (see `pctl colors`), `#rrggbb`, `rgb(r,g,b)`,
`hsb(h,s,b)`, or a color temperature like `2700K`. A color the device cannot
show is an error, never approximated. A lighting action on a group where any
member lacks the capability is a usage error and nothing runs — check
`capabilities` in `pctl list` first.

### Examples

```sh
pctl xt5i cycle              # power-cycle a player
pctl xt5i cycle 15s          # with a 15 s off-time
pctl desk-lamp 40% warm      # dim and set color
pctl desk-lamp -10           # 10 points dimmer
pctl desk-lamp '#ff8800'     # quote values the shell would interpret
pctl lab-players off         # whole group
pctl bench startup           # group's named action (ordered steps)
pctl status                  # everything
pctl -n bench shutdown       # preview only
pctl -o json status xt5i hd225
```

## Commands

| Command | Purpose |
|---|---|
| `pctl list` | Every thing and group |
| `pctl status [target...]` | Read state; all when no target |
| `pctl groups [group]` | List groups, or one group's actions and steps |
| `pctl colors` / `pctl levels` | Named colors / brightness levels |
| `pctl config path` | Show which config and groups files are in use |
| `pctl config init` | Write starter `config.yaml` and `groups.yaml` (never overwrites) |
| `pctl config validate` | Offline check of structure, names, references, capabilities; warns on unset credential env vars |
| `pctl config check` | Contact every controller; confirm auth and channels |
| `pctl probe <address>` | Identify a device and print a config snippet |
| `pctl completion bash\|zsh\|fish` | Shell completion script |
| `pctl print-skill` | Print this skill; no config, no network, writes nothing |
| `pctl install-skill [--dir DIR] [-f]` | Install this skill into the skills store (`$SM_DEFAULT_STORE_DIR`, else `~/skills`); exit `3` if a different copy is there and `-f` wasn't given. Check whether an installed copy was edited on purpose before forcing |
| `pctl version` / `pctl help` | Version / usage |

## Global flags

| Flag | Meaning |
|---|---|
| `--config <path>` / `--groups <path>` | Override file locations |
| `-o, --output text\|json` | `json` for parsing |
| `-n, --dry-run` | Print planned operations, touch nothing |
| `-f, --force` | Allow off/cycle on protected things without prompting |
| `-t, --timeout <dur>` | Per-operation timeout (default 5s); overrides every controller's `timeout` |
| `-v, --verbose` | Log requests (credentials redacted) — use when debugging |
| `-q, --quiet` | Silent on success; failures/refusals still go to stderr |

## Exit codes

| Code | Meaning | What to do |
|---|---|---|
| 0 | Every target succeeded | — |
| 1 | Usage or config error; nothing attempted | Fix the name/args; run `pctl config validate` |
| 2 | At least one target failed | Read per-target `error`; retry with `-v`; `pctl config check` |
| 3 | Refused: a protected thing needed `--force` | Ask the user before adding `-f` |

For a built-in action on a group, every member is still attempted. For a named
group action, later steps still run unless the failing step has
`stop_on_error`.

## JSON output shapes

Action / status:

```json
{"results": [{"thing": "xt5i", "location": "tswitch1/3", "operation": "cycle",
  "status": "ok|failed|refused|skipped|planned", "error": "...",
  "state": {"on": true, "brightness": 40, "rgb": "#ff8800", "kelvin": 2700, "power_w": 4.2}}],
 "exit_code": 0}
```

Group action: `{"group", "action", "steps": [{"step", "target", "action", "delay", "status", "results": [...]}], "exit_code"}`.

List: `{"things": [{"name", "aliases", "location", "capabilities", "protect", "description"}], "groups": [{"name", "members", "actions"}]}`.

Config check: one entry per controller `{"controller", "channels", "status", "error"}`.
Validate: `{"ok", "warnings", "errors"}`. Probe: `{"address", "type", "model", "snippet"}`.

Optional `state` fields are omitted when the device does not report them.

## Protected things

A thing's `protect` mode guards `off`, `cycle`, and a `toggle` that would turn
it off. `on`, `status`, brightness and color are never restricted.

| Mode | Behavior |
|---|---|
| `never` | Runs normally (default) |
| `confirm` | Prompts on a terminal; without a terminal (as when an agent runs it) refused unless `--force` |
| `force` | Always needs `--force`; never prompts |

## Configuration

Config file search order (first match wins): `--config`, `$PCTL_CONFIG`,
`$XDG_CONFIG_HOME/pctl/config.yaml` (default `~/.config/pctl/config.yaml`),
`/etc/pctl/config.yaml`. Groups file: `--groups`, `$PCTL_GROUPS`,
`groups_file:` in the config, `groups.yaml` next to the config,
`/etc/pctl/groups.yaml`. Run `pctl config path` rather than assuming.

Both files are strict YAML: unknown keys are errors. The main config has
`defaults`, `controllers`, `things`, `colors`, `levels`; groups live only in the
groups file. Names match `[a-z0-9][a-z0-9._-]*`, share one namespace across
things/aliases/groups, and may not collide with command names (`list`,
`status`, ...).

A controller `address` is a host or `host:port` (hostname, IPv4, IPv6 like
`fe80::1` or `[fe80::1]:80`) — no scheme, path or `user@`.

### Credentials

Credentials come **only** from environment variables named in the config:

```yaml
controllers:
  tswitch1:
    type: netgear
    address: 192.168.1.10
    password_env: NETGEAR_PASSWORD_TSWITCH1
```

A literal `password:`/`username:` key is a config error. Variables are read
only when that controller is used, so a missing Netgear password does not
affect a lamp. A failure naming an unset variable means the user must export
it — never write a secret into the config file. Shelly Gen2+ always uses user
`admin`.

### Groups file

```yaml
version: 1
groups:
  lab-players: [xt5i, hd225, ls445]
  bench:
    description: "BrightSign test bench"
    members: [lab-players, bench-strip, desk-lamp]
    actions:
      startup:
        - { target: bench-strip, action: on, stop_on_error: true }
        - { target: lab-players, action: on, delay: 2s }
        - { target: desk-lamp,   action: "30% warm" }
```

Group action names may not collide with built-in actions, named colors or
named levels.

### Adding a device

1. `pctl probe <ip>` — tries Shelly, Tasmota, KAUF, Netgear and prints a
   snippet. Caveat: any device returning 401 on `/cm` (including a KAUF/ESPHome
   bulb with web auth) is reported as Tasmota; sanity-check the type.
   `unreachable` means nothing answered.
2. Paste the snippet into the config, give the thing a name, set
   `password_env` if the device needs auth. KAUF bulbs need no `channel`
   unless using a custom ESPHome config or `url_scheme: name`.
3. `pctl config validate` (offline), then `pctl config check` (live).
4. Test with `pctl <name> status` before switching anything.

## Troubleshooting

- **Unknown target** — run `pctl list`; pctl suggests close matches.
- **Capability error on a lighting action** — the thing (or a group member) is
  a plain plug or PoE port; only power actions apply.
- **Timeouts** — device offline or slow; retry with `-t 15s -v`. A device that
  is always slow (GS30x Netgear switches take ~2.5s per page) should get its own
  `timeout: 20s` under its controller in the config instead of a global raise.
- **Netgear auth** — the login token is cached under
  `$XDG_CACHE_HOME/pctl/netgear/`; expired sessions re-login automatically.
  Persistent failures: check the `password_env` variable is exported.
