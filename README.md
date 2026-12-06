# powerctl and pctl

`powerctl` is a Go library, and `pctl` is a command-line tool built on it, for switching power and lights by friendly name.

Lab and bench equipment hangs off a mix of devices that each speak their own protocol: Tasmota plugs, Shelly relays, KAUF smart bulbs and Netgear PoE switches. You name each outlet, bulb or PoE port once in a config file. After that, `pctl xt5i cycle` power-cycles a player and `pctl desk-lamp 40% warm` dims a lamp, without caring which device or protocol sits behind the name.

| Device family | Controls | Protocol |
|---|---|---|
| Tasmota plugs, relays and bulbs | Power; brightness, color and color temperature on bulbs | HTTP `/cm?cmnd=...` |
| Shelly plugs and relays (Gen1 and Gen2+) | Power | Gen1 REST, Gen2+ JSON-RPC |
| KAUF bulbs (ESPHome firmware) | Power, brightness, RGB color, color temperature | ESPHome web_server REST |
| Netgear PoE switches (GS305EP/EPP, GS308EP/EPP, GS316EP/EPP) | PoE power per port | Netgear web API through [go-netgear](https://github.com/gherlein/go-netgear) |

Shelly dimmers and RGBW devices are not supported. For a Netgear port, "off" means PoE is disabled. The data link stays up.

```mermaid
flowchart LR
    user["pctl xt5i cycle"] --> cli[pctl CLI]
    cli --> manager[powerctl Manager]
    config[("config.yaml<br/>groups.yaml")] --> manager
    env["environment variables<br/>(credentials)"] --> manager
    manager --> netgear[Netgear driver]
    manager --> shelly[Shelly driver]
    manager --> tasmota[Tasmota driver]
    manager --> kauf[KAUF driver]
    netgear --> switch[PoE switch port]
    shelly --> relay[Shelly relay]
    tasmota --> plug[Tasmota plug or bulb]
    kauf --> bulb[KAUF bulb]
```

The full design is in [VISION.md](VISION.md).

## Prerequisites

- To install a release: nothing beyond Linux or macOS. Release binaries are static (no cgo).
- To build from source: Go 1.26 or later and `make`.
- To run a release snapshot: [GoReleaser](https://goreleaser.com).

Only linux/amd64 has been tested so far. Release archives are also produced for linux arm64 and armv7 and for macOS amd64 and arm64, but those builds have not been exercised on real hardware.

## Install

Every method installs the same static `pctl`; `pctl --version` shows which
version you have.

### Debian and Ubuntu: install or upgrade in one step

```sh
arch=$(dpkg --print-architecture)   # amd64, arm64 or armhf (armv7)
[ "$arch" = armhf ] && arch=armv7
d=$(mktemp -d)
gh release download -R emergingrobotics/powerctl -p "powerctl_*_linux_${arch}.deb" -D "$d"
sudo apt install "$d"/powerctl_*_linux_${arch}.deb
```

This installs the newest release's `powerctl` package: `pctl` into `/usr/bin`,
and this README into `/usr/share/doc/powerctl/`. The repository is private, so
the download goes through an authenticated `gh` rather than `curl`. There is no
apt repository yet, so run the same lines again to upgrade. `sudo apt remove
powerctl` removes it. `make deb` builds the same packages from a checkout into
`dist/`.

If you also have a copy from `make install` (`~/bin/pctl`), remove it, or it
may run instead of the packaged one: check with `type -a pctl`.

### Homebrew

```sh
brew tap gherlein/tap
brew trust gherlein/tap
brew install powerctl
pctl --version
```

The trust step is required because Homebrew refuses to load formulae from an untrusted tap. This needs a published release and a public repository.

### Release binaries

Download the archive for your platform from the GitHub Releases page, extract it, and put `pctl` on your `PATH`. Archives are named `powerctl_<version>_<os>_<arch>.tar.gz`, where the platform is one of `linux_amd64`, `linux_arm64`, `linux_armv7`, `darwin_amd64` or `darwin_arm64`. Each release carries a `checksums.txt`.

### Go install

```sh
go install github.com/emergingrobotics/powerctl/cmd/pctl@latest
```

### From source

```sh
make build        # writes bin/pctl
make run-tests    # full race-enabled suite
```

## Quick start

1. Write a starter config and groups file:

   ```sh
   pctl config init
   ```

   This creates `~/.config/pctl/config.yaml` and `~/.config/pctl/groups.yaml` (honoring `XDG_CONFIG_HOME`). It refuses to overwrite files that exist. The files are commented examples, so edit the addresses and names to match your devices.

2. Identify an unknown device and get a config snippet to paste in:

   ```sh
   pctl probe 192.168.1.41
   ```

   Probe tries Shelly, then Tasmota, then KAUF, then Netgear. Tasmota is recognized by a `401` on `/cm`, so any device that password-protects that path, including a KAUF bulb or other ESPHome device with web auth enabled, is reported as Tasmota; check the snippet before using it. If nothing answers at all, probe says `unreachable` and shows the connection error.

   KAUF bulbs need no `channel`: pctl finds the light entity (for example `kauf_bulb_595cba`) by reading the bulb's ESPHome `/events` stream on first use. Set `channel` only for a custom ESPHome config, or when using `url_scheme: name` (which requires it). Probe recognizes a KAUF bulb the same way.

3. Export the credentials your config names (see [Credentials](#credentials)):

   ```sh
   export NETGEAR_PASSWORD_TSWITCH1='...'
   ```

4. Validate, then check that every controller answers:

   ```sh
   pctl config validate    # offline: structure, names, references, capabilities
   pctl config check       # reaches every controller, confirms auth and channels
   ```

5. Control things by name:

   ```sh
   pctl xt5i cycle
   pctl desk-lamp 40% warm
   pctl lab-players off
   pctl bench startup
   pctl status
   ```

## Configuration

`pctl` searches for the config file in this order and uses the first match:

1. `--config <path>`
2. `PCTL_CONFIG`
3. `$XDG_CONFIG_HOME/pctl/config.yaml` (default `~/.config/pctl/config.yaml`)
4. `/etc/pctl/config.yaml`

The groups file is optional and is found separately:

1. `--groups <path>`
2. `PCTL_GROUPS`
3. `groups_file:` in the main config (relative to the config's directory)
4. `groups.yaml` next to the config
5. `/etc/pctl/groups.yaml`

If a path was given explicitly and the file is missing, that is an error. `pctl config path` prints what was resolved.

Both files are YAML and are decoded strictly: an unknown key is an error. The main config holds `defaults`, `controllers`, `things`, `colors` and `levels`. A controller owns channels (a PoE switch has one per port) and a thing is the friendly name for one channel. The commented starter file written by `pctl config init` shows every key. Groups live only in the groups file, so a `groups:` key in the main config is an error.

Names for things, aliases and groups share one namespace, are case-insensitive, and must match `[a-z0-9][a-z0-9._-]*`. They may not collide with a command name such as `list` or `status`.

A controller `address` is a host or `host:port`: a hostname, an IPv4 address, or an IPv6 literal (bare, `fe80::1`, or bracketed with a port, `[fe80::1]:80`). A scheme, path, query or `user@` part is a config error.

Defaults: per-operation timeout `5s`, cycle off-time `5s`, up to 8 targets operated on at once.

### Credentials

Credentials come only from environment variables, and the config names which ones to read. A controller sets `password_env` (and `username_env` where a device needs a username). A literal `password:` or `username:` key is a config error.

```yaml
controllers:
  tswitch1:
    type: netgear
    address: 192.168.1.10
    password_env: NETGEAR_PASSWORD_TSWITCH1
```

A controller with no `password_env` is used without authentication. Variables are read when a controller is first used, so `pctl desk-lamp on` does not need the Netgear variables. If a named variable is unset or empty when needed, that target fails with an error naming the variable, and `pctl config validate` prints a warning for each one that is currently unset. Shelly Gen2+ always uses the username `admin`.

go-netgear's own environment lookup (`NETGEAR_PASSWORD_<host>`, `NETGEAR_SWITCHES`) is disabled. To reuse an existing variable, name it in `password_env`. The Netgear token cache lives under `$XDG_CACHE_HOME/pctl/netgear/`, so repeated runs do not log in every time.

### Groups file

A group is a list of members (things, aliases or other groups). The long form adds named actions, run as `pctl <group> <action>`. Each step runs after the previous one, with an optional `delay` and `stop_on_error`.

```yaml
version: 1

groups:
  lab-players: [xt5i, hd225, ls445]

  bench:
    description: "Everything on the BrightSign test bench"
    members: [lab-players, bench-strip, desk-lamp]
    actions:
      startup:
        - { target: bench-strip, action: on, stop_on_error: true }
        - { target: lab-players, action: on, delay: 2s }
        - { target: desk-lamp,   action: "30% warm" }
      shutdown:
        - { target: lab-players, action: off }
        - { target: desk-lamp,   action: off }
        - { target: bench-strip, action: off, delay: 5s }
```

Group action names may not collide with built-in actions, named colors or named levels.

## Command reference

```text
pctl [global flags] <target> [action] [value...]
pctl [global flags] <command> [args...]
```

A target is a thing, an alias or a group. Global flags may appear anywhere. After the target, a token like `-10` or `+10%` is a level value, not a flag.

### Target actions

| Action | Meaning |
|---|---|
| `on` | Power on. Applies the thing's `default_on` brightness and color if set |
| `off` | Power off |
| `toggle` | Invert state. A group moves as a unit: if any member is on, all turn off; otherwise all turn on |
| `cycle [duration]` | Off, wait, on. Uses the device's native cycle where one exists. Without a duration, the device default or 5s |
| `status` (or no action) | Show state, plus brightness, color and power draw where available |
| `brightness <level>` or `<level>` | Set brightness and turn on. A named level, `40`, `40%`, `+10` or `-10` |
| `color <color>` or `<color>` | Set color and turn on. A named color, `#rrggbb`, `rgb(r,g,b)`, `hsb(h,s,b)` or `2700K` |
| `<level> <color>` | Both, in either order: `pctl desk-lamp 30% warm` |
| `<group-action>` | A group's named action, such as `pctl bench startup` |

Absolute levels are 1 to 100; use `off` instead of 0. Relative levels clamp to the range 1 to 100. A color a device cannot show is an error, never an approximation. Applying a lighting action to a group where a member lacks the capability is a usage error and nothing runs.

### Commands

| Command | Purpose |
|---|---|
| `pctl list` | List every thing (aliases, controller and channel, capabilities, protection) and every group; JSON is `{"things": [...], "groups": [...]}` |
| `pctl status [target...]` | Read state; everything when no target is given |
| `pctl groups [group]` | List groups, or show one group's actions and steps |
| `pctl colors` | List named colors |
| `pctl levels` | List named brightness levels |
| `pctl config init` | Write starter config and groups files |
| `pctl config validate` | Validate both files with no network access |
| `pctl config check` | Reach every controller and confirm auth and channels |
| `pctl config path` | Print the resolved config and groups file paths |
| `pctl probe <address>` | Identify a device and print a config snippet |
| `pctl completion bash\|zsh\|fish` | Print a shell completion script |
| `pctl install-skill [--dir DIR] [-f]` | Install pctl's agent skill into the skills store (see [Agent skill](#agent-skill)) |
| `pctl print-skill` | Print pctl's agent skill (`SKILL.md`) to stdout |
| `pctl version` | Print the version |
| `pctl help` | Print usage |

### Global flags

| Flag | Meaning |
|---|---|
| `--config <path>` | Config file override |
| `--groups <path>` | Groups file override |
| `-o, --output text\|json` | Output format; `json` is for scripts |
| `-f, --force` | Allow off and cycle on protected things without a prompt |
| `-n, --dry-run` | Print the operations that would run and touch nothing |
| `-t, --timeout <dur>` | Per-operation timeout |
| `-v, --verbose` | Log requests, with credentials redacted |
| `-q, --quiet` | Print nothing on success; failed and refused results still go to stderr |
| `-h, --help` | Print usage |
| `--version` | Print the bare version (`X.Y.Z`) and exit |

### Protected things

A thing's `protect` mode (default from `defaults.protect`, itself `never`) guards `off`, `cycle` and a `toggle` that would turn it off. `on`, `status`, brightness and color are never restricted.

| Mode | Behavior |
|---|---|
| `never` | Runs normally |
| `confirm` | Prompts on a terminal. Without one, refused unless `--force` |
| `force` | Always needs `--force`; never prompts |

### Exit codes

| Code | Meaning |
|---|---|
| 0 | Every target succeeded |
| 1 | Usage or config error; nothing was attempted |
| 2 | At least one target failed |
| 3 | Refused: a protected thing needed `--force`, and nothing failed |

For a built-in action on a group, every member is still attempted. For a named group action, later steps still run unless the failed step sets `stop_on_error`.

### Shell completion

```sh
# bash (add to ~/.bashrc); eval rather than source <(...), which bash 3.2 on macOS ignores
eval "$(pctl completion bash)"
# zsh (add to ~/.zshrc, after compinit)
source <(pctl completion zsh)
# fish
pctl completion fish | source
```

Completion includes thing, group, color and level names from your config.

### Agent skill

`pctl` carries, inside the binary, an agent skill that teaches an AI coding
agent to drive it. It follows the
[Skill Self-Installation Specification](https://github.com/gherlein/skill-embedding-standard/blob/main/SKILL-INSTALL-SPEC.md),
so it works with [skills-mapper](https://github.com/gherlein/sm) (`sm`):

```sh
pctl print-skill               # show it to an agent once; writes nothing
pctl install-skill             # install it into the skills store
pctl install-skill --force     # replace a copy that differs (an older pctl's, or one you edited)
pctl install-skill --dir DIR   # install into DIR instead, for this run only
sm sync                        # mirror the store into each agent's skills folder
```

The store is `$SM_DEFAULT_STORE_DIR` when set, else `~/skills`; the skill lands
in its `pctl` folder. Neither command reads the config file or touches the
network, so they work on a machine with no config. `install-skill` exits `0`
when installed or already identical, `1` on a usage error (including an empty
`--dir`), `2` when the store can't be written, and `3` when a different copy is
there and `--force` wasn't given.

## Library usage

`powerctl.New(cfg, registry, options...)` builds a `Manager` from a loaded config and a driver registry; `driver/all.Registry()` registers all four drivers. You can also use one driver directly, without any config file. [examples/basic](examples/basic/main.go) switches on a Shelly relay and reads it back:

```go
controller := shelly.New(os.Args[1], shelly.WithCredentials(credentials.New("", "SHELLY_PASSWORD", os.LookupEnv)))
endpoint, err := controller.Endpoint("0")
if err != nil {
	log.Fatal(err)
}
if err := endpoint.SetPower(ctx, true); err != nil {
	log.Fatal(err)
}
state, err := endpoint.State(ctx)
```

For tests, `powerctltest` provides a fake driver.

## Netgear sessions

The Netgear driver caches the switch's login token. When the switch rejects an expired token, go-netgear (v0.0.8 or later) returns `ErrSessionExpired`, and the driver logs in again once and retries the operation.

## Common tasks

| Task | Command |
|---|---|
| Build `bin/pctl` | `make build` |
| Run the full test suite | `make run-tests` |
| Run one package or test | `make test PKG=./pkg/powerctl RUN=TestName` |
| Vet and format check | `make check` |
| Test against real devices (opt-in) | `make test-hardware` with `PCTL_HARDWARE_CONFIG` and `PCTL_HARDWARE_TARGETS` set |
| Build everything a release publishes, locally | `make snapshot` (writes `dist/`, publishes nothing); `make deb` also lists the `.deb` files |
| Remove build output | `make clean` |

### Releasing

Releases are built by [GoReleaser](https://goreleaser.com) from
`.goreleaser.yaml`: static binaries, one `.tar.gz` per platform, `.deb`
packages for Linux amd64, arm64 and armv7, checksums, and the Homebrew formula
pushed to [gherlein/homebrew-tap](https://github.com/gherlein/homebrew-tap).
`version/VERSION` is the single source of truth for the version: it is embedded
in the binary (`pctl --version`, `pctl version`).

```sh
make prereqs      # installs goreleaser if missing
make snapshot     # builds everything into dist/ and publishes nothing
```

To release, set `version/VERSION` to the new `X.Y.Z`, commit it on `main`, and
run `make release`. It refuses, changing nothing, unless the tree is clean, the
branch is `main` and up to date with `origin/main`, and `vX.Y.Z` is not already
on another commit. Then it tags HEAD `vX.Y.Z`, pushes `main` and the tag, and
publishes. The GitHub token comes from `GITHUB_TOKEN` or `gh auth token`;
`HOMEBREW_TAP_TOKEN` overrides it for the tap push only.

## Project structure

```text
cmd/pctl/              the CLI
pkg/powerctl/          Manager, planning, execution, reports
pkg/powerctl/config/   config and groups file loading and validation
pkg/powerctl/credentials/  environment-variable credentials
pkg/powerctl/driver/   netgear, shelly, tasmota and kauf drivers; all.Registry()
pkg/powerctl/powerctltest/  fake driver for tests
examples/basic/        library usage without a config file
version/               VERSION (the release version) embedded as version.Version
skill/pctl/            the agent skill embedded in pctl (install-skill, print-skill)
internal/installskill/ writes the skill into the store (copy of gofi's; keep in step)
VISION.md              design and decisions
```
