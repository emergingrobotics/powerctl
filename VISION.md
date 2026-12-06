# powerctl / pctl: Vision

## 1. Summary

`powerctl` (`github.com/emergingrobotics/powerctl`) is a Go library and `pctl` is a CLI built on it. Together they give one interface for switching power and lights across devices that otherwise each speak their own protocol:

| Device family | What it controls | Protocol |
|---|---|---|
| **Tasmota** (plugs, relays, bulbs) | Power, plus brightness, color and color temperature on bulbs | HTTP `/cm?cmnd=...` |
| **Shelly** plugs and relays (Gen1 and Gen2+) | Power (relay on/off) | Gen1 REST `/relay/N`, Gen2+ JSON-RPC `/rpc/Switch.*` |
| **KAUF** bulbs (ESPHome firmware) | Power, brightness, RGB color, color temperature | ESPHome web_server REST `/light/<id>/...` |
| **Netgear PoE switches** (GS305EP/EPP, GS308EP/EPP, GS316EP/EPP) | PoE power per port | Netgear web API, via [`github.com/gherlein/go-netgear`](https://github.com/gherlein/go-netgear) |

The user names **things** (`dgx2`, `xt5i`, `desk-lamp`) once, in a global config file. A second, optional **groups file** collects things into named groups. A group can take any action as a unit, and it can also carry its own named actions, such as `startup` or `shutdown`, that run a defined sequence across its members. After that the user controls everything by name and never needs to know which device or protocol sits behind each one:

```bash
pctl dgx2 on            # Shelly plug feeding the DGX2 turns on
pctl xt5i off           # PoE on port 2 of switch "tswitch1" turns off
pctl xt5i cycle         # power-cycle the player on that PoE port
pctl desk-lamp 40%      # KAUF bulb brightness to 40%
pctl desk-lamp warm     # named color "warm" (a color temperature) from config
pctl lab-players off    # a group: every player on the bench turns off together
pctl bench startup      # a named group action: strip on, wait 2s, players on, lamp to 30% warm
pctl status             # current state of everything in the config
```

## 2. Goals

1. **One name, one command.** `pctl <thing> <action>` works the same way for every backend.
2. **Config files are the source of truth.** Devices, credentials, things and named colors live in the main config file. Groups and their named actions live in a separate groups file. Both are human-edited. The split lets device and credential setup stay stable while groups are edited often, kept per project or bench, or swapped out.
3. **A library first, then a CLI.** All behavior lives in the `powerctl` Go packages. `pctl` only parses arguments, loads config and formats output. Other Go programs (test harnesses, BrightSign bench automation, a future web UI or daemon) can import the library and get exactly the same behavior.
4. **Capability-aware.** A thing advertises what it can do: power, brightness, color, color temperature, cycle. Asking a Shelly plug for `red` is a clear error, not a silent no-op.
5. **Human-friendly vocabulary.** Colors (`red`, `warm`, `daylight`, `brand-purple`) and brightness levels (`dim`, `half`, `full`) are names defined in config. Raw values (`#ff00ff`, `2700K`, `40%`) also work.
6. **Shared physical controllers.** One Netgear switch serves many things, one per port. The library opens one authenticated session per switch and reuses it across all those ports.
7. **Safe by default for things that matter.** Hard-cutting power to a server (`dgx2`) or to a switch uplink should need explicit intent.
8. **Portable.** Pure Go with no cgo, so it runs on Linux desktops and servers, Raspberry Pi and other ARM SBCs, macOS, and inside containers. Single static binary. v1 release targets: Linux amd64, arm64 and armv7, and macOS amd64 and arm64. Releases are built with GoReleaser, published to GitHub Releases, and installable through the `gherlein/homebrew-tap` Homebrew formula.

## 3. Non-Goals (for v1)

- Not a home-automation platform. No schedules, automations, rules engine or persistent daemon. Section 12 lists these as possible later work.
- No device provisioning: no Wi-Fi onboarding, firmware flashing, or Tasmota/ESPHome configuration.
- No MQTT transport in v1. Every backend is reached directly over HTTP on the LAN. The architecture leaves room to add MQTT later as a transport for Tasmota and Shelly.
- No Home Assistant integration.
- No energy metering dashboards. If a device reports power draw, `status` shows it, but there is no history or graphing.

## 4. Core Concepts

```mermaid
classDiagram
    class Config {
        defaults
        controllers
        things
        groups
        colors
        levels
    }
    class Controller {
        name
        type: netgear | shelly | tasmota | kauf
        address
        credentials
    }
    class Thing {
        name
        aliases
        controller ref OR inline device
        channel (port / relay / light id)
        protect
        description
    }
    class GroupsFile {
        groups
    }
    class Group {
        name
        members: things or groups
        actions: named action sequences
    }
    class GroupAction {
        name
        steps
    }
    class Step {
        target: thing or group
        action
        delay
    }
    class NamedColor {
        name
        rgb | hsb | kelvin
    }
    class NamedLevel {
        name
        percent
    }
    Config "1" --> "*" Controller
    Config "1" --> "*" Thing
    GroupsFile "1" --> "*" Group
    Config "1" --> "*" NamedColor
    Config "1" --> "*" NamedLevel
    Thing "*" --> "1" Controller : uses
    Group "*" --> "*" Thing : contains
    Group "1" --> "*" GroupAction : defines
    GroupAction "1" --> "*" Step : ordered
    Step "*" --> "1" Thing : targets
```

- **Controller**: a physical, network-addressable device that holds credentials and a connection: a Netgear switch, a Shelly, a Tasmota device or a KAUF bulb. Several things can share one controller (switch ports, multi-relay Shelly Pro 4PM, multi-relay Tasmota boards).
- **Thing**: a user-meaningful name for one controllable endpoint, which is a controller plus a channel. Examples: "port 2 on tswitch1", "relay 0 on shelly-dgx2", "the light on kauf-desk". Usually the name is the *load*, such as `xt5i` or `dgx2`, rather than the device that powers it.
- **Channel**: the sub-address inside a controller. It means a PoE port number for Netgear, a relay or switch id for Shelly, a `PowerN` index for Tasmota, and the ESPHome light entity id for KAUF.
- **Group**: a named set of things or other groups, defined in the groups file (Section 5.6). Any built-in action given on the command line (`on`, `off`, `cycle`, `50%`, `warm`) fans out to every member concurrently. Nested groups are flattened, and cycles are rejected when the config loads.
- **Group action**: a named, ordered list of steps that belongs to a group, for example `bench startup`. Each step applies an action to a thing or group, optionally after a delay. Different members can get different actions (the strip on, the lamp at 30% warm), so the group acts as a unit with one command.
- **Named color / named level**: vocabulary that maps friendly words to concrete values.

To keep simple setups simple, a single-endpoint device such as a Shelly Plug S or a KAUF bulb can be declared *inline* on the thing, without a separate controller entry.

## 5. Configuration

### 5.1 Location and resolution

Search order (first match wins):

1. `--config <path>` flag
2. `PCTL_CONFIG` environment variable
3. `$XDG_CONFIG_HOME/pctl/config.yaml` (default `~/.config/pctl/config.yaml`)
4. `/etc/pctl/config.yaml`, for shared lab machines and SBCs

If no config file is found, `pctl` fails with a clear message and points to `pctl config init`.

The **groups file** is resolved separately (first match wins):

1. `--groups <path>` flag
2. `PCTL_GROUPS` environment variable
3. `groups_file:` key in the main config (relative paths resolve against the main config's directory)
4. `groups.yaml` next to the resolved main config, for example `~/.config/pctl/groups.yaml`
5. `/etc/pctl/groups.yaml`

The groups file is optional. If none of the default locations has one, `pctl` runs with no groups. If a path was given explicitly (flag, environment variable or `groups_file:`) and the file is missing, that is an error.

### 5.2 Format

Both the main config and the groups file are YAML, because the nested maps and step lists read well and comment cleanly. Each file is validated strictly: unknown keys, dangling references, duplicate names or aliases, channel conflicts and group cycles are all load-time errors, and nothing is "best effort ignored".

### 5.3 Example

```yaml
version: 1

groups_file: groups.yaml   # optional; see 5.1 for the full resolution order

defaults:
  timeout: 5s
  transition: 0s          # bulb fade time when the backend supports it
  protect: never          # default protect mode for things that do not set one (Section 6.6)

controllers:
  tswitch1:
    type: netgear
    address: 192.168.1.10
    password_env: NETGEAR_PASSWORD_TSWITCH1   # names the variable; the secret itself is never in this file

  tswitch16:
    type: netgear
    address: tswitch16.lab
    password_env: NETGEAR_PASSWORD_TSWITCH16
    timeout: 20s          # optional; overrides defaults.timeout for this controller (-t overrides both)

  shelly-dgx2:
    type: shelly
    address: 192.168.1.41
    generation: auto       # auto | 1 | 2 ; auto probes /shelly
    username_env: SHELLY_DGX2_USER
    password_env: SHELLY_DGX2_PASSWORD

  pro4pm-rack:
    type: shelly
    address: 192.168.1.42

  sonoff-bench:
    type: tasmota
    address: 192.168.1.50

things:
  xt5i:
    description: "BrightSign XT5 on the bench"
    controller: tswitch1
    channel: 2                 # PoE port
    aliases: [xt5, bench-xt]

  hd225:
    controller: tswitch1
    channel: 3

  ls445:
    controller: tswitch16
    channel: 11

  dgx2:
    description: "DGX2 server, hard power via Shelly"
    controller: shelly-dgx2
    channel: 0
    protect: confirm           # off/cycle: prompt on a TTY; scripts need --force

  rack-fan:
    controller: pro4pm-rack
    channel: 2

  bench-strip:
    controller: sonoff-bench
    channel: 1                 # Tasmota Power1

  desk-lamp:
    type: kauf                 # inline controller
    address: 192.168.1.60
    channel: kauf_bulb         # optional ESPHome light entity; found via /events when omitted
    default_on:                # optional: state applied by a bare "on"
      level: half
      color: warm

  shelf-light:
    type: tasmota              # inline controller: a Tasmota bulb
    address: 192.168.1.61
    capabilities: [power, brightness, color, ct]   # Tasmota: declared, default [power]

colors:
  red:          { rgb: "#ff0000" }
  green:        { rgb: "#00ff00" }
  blue:         { rgb: "#0000ff" }
  brand-purple: { rgb: "#6b2c91" }
  warm:         { kelvin: 2700 }
  neutral:      { kelvin: 4000 }
  daylight:     { kelvin: 6500 }

levels:
  off-ish: 1
  dim:     10
  half:    50
  full:    100
```

### 5.4 Naming rules

- Thing, group and alias names share one namespace across both files and must be unique. Groups may only be defined in the groups file. A `groups:` key in the main config is a config error. A name may not collide with a reserved CLI command (`list`, `status`, `groups`, `colors`, `levels`, `config`, `probe`, `help`, `version`, `completion`).
- Group action names may not collide with built-in actions (`on`, `off`, `toggle`, `cycle`, `status`, `brightness`, `color`), named colors or named levels. This keeps `pctl <group> <word>` unambiguous.
- Names are case-insensitive, `[a-z0-9][a-z0-9._-]*`.
- Color and level names may not parse as raw values. For example, a color named `#fff` or a level named `40%` is rejected.

### 5.5 Credentials

Credentials are **always** read from environment variables, and the config file names which variables to read. There is no other source.

- Per controller, `password_env` names the variable that holds the password, and `username_env` names the one that holds the username (for devices that need one).
- Secret values never appear in the config or groups file. A literal `password:` or `username:` key is a config error. There is no `password_command`, keyring lookup or interactive prompt.
- There is no implicit fallback either. go-netgear's own `NETGEAR_PASSWORD_<host>` and `NETGEAR_SWITCHES` lookup is turned off, and a variable is only read when the config names it. To reuse an existing variable, name it: `password_env: NETGEAR_PASSWORD_192_168_1_10`.
- A controller with no `password_env` uses no authentication. For example, a Tasmota or ESPHome device with web auth turned off.
- Variables are read lazily, when a controller is first used, so `pctl desk-lamp on` does not need the Netgear variables to be set. If a named variable is unset or empty when it is needed, that target fails with an error naming the variable. `pctl config validate` reports every named variable that is currently unset.
- Device-specific defaults: Shelly Gen2+ always uses username `admin`, so `username_env` is not needed for it.

go-netgear already exposes a `PasswordManager` interface and a `WithPasswordManager` option. `powerctl` supplies its own implementation, which reads only the variable named in config, and does not use go-netgear's built-in variable-based password manager. go-netgear's token cache is reused, so repeated `pctl` invocations do not log in to the switch every time. The cache moves to `$XDG_CACHE_HOME/pctl/netgear/`.

### 5.6 Groups file

The groups file holds only groups. It never contains controllers, credentials or things, so it is safe to share, keep in a project repo, or switch per bench with `--groups`. It refers to things and aliases by name from the main config.

```yaml
version: 1

groups:
  # Short form: membership only. Actions come from the command line.
  lab-players: [xt5i, hd225, ls445]

  # Long form: membership plus named actions.
  bench:
    description: "Everything on the BrightSign test bench"
    members: [lab-players, bench-strip, desk-lamp]
    actions:
      startup:
        - { target: bench-strip, action: on, stop_on_error: true }   # nothing else can start without the strip
        - { target: lab-players, action: on, delay: 2s }   # wait 2s after the previous step
        - { target: desk-lamp,   action: "30% warm" }
      shutdown:
        - { target: lab-players, action: off }
        - { target: desk-lamp,   action: off }
        - { target: bench-strip, action: off, delay: 5s }
      reboot-players:
        - { target: lab-players, action: "cycle 10s" }

  ai-rack:
    members: [dgx2, rack-fan]
    actions:
      up:
        - { target: rack-fan, action: on }
        - { target: dgx2,     action: on, delay: 3s }
      down:
        - { target: dgx2,     action: off, stop_on_error: true }  # never cut the fan if dgx2 is still on
        - { target: rack-fan, action: off, delay: 60s }
```

Rules:

- **Members** are things, aliases or other groups. The groups file is the only place groups are defined, and there is exactly one groups file in use per invocation (no `groups.d/` merging). Use `--groups` to switch between per-project or per-bench sets.
- **Built-in actions on a group** (`pctl bench off`, `pctl lab-players cycle`) apply the same action to every flattened member concurrently, as described in Section 7.4.
- **Named group actions** (`pctl bench startup`) run their steps **in order**. A step does not start until the previous step finishes. Within one step, a group target fans out concurrently.
- Each step names a `target` and an `action`. `action` uses the same grammar as the command line: `on`, `off`, `toggle`, `cycle [duration]`, levels, colors, or a level plus a color. `delay` is an optional wait before the step starts.
- A step's target must be a member of the group, either directly or through a nested group. This keeps an action's effects within the group it belongs to.
- A step may not call another group action. Sequences stay flat and easy to read.
- **Failure handling:** by default, a failed step is reported and the sequence continues with the next step. A step that later steps depend on sets `stop_on_error: true`. If that step fails, the sequence stops and the remaining steps are skipped. Use it for ordered power-up and power-down, for example to never cut the rack fan while `dgx2` may still be running. The result lists each step as succeeded, failed or skipped, and any failure gives exit code 2.
- **Protection:** a protected thing inside a group action follows its protect mode exactly as it would on the command line (Section 6.6). Before running any step, `pctl` checks the whole sequence. If any step needs confirmation, it asks once, up front, listing every protected step. If that is not possible (no TTY, or a `force` thing without `--force`), it refuses the whole sequence (exit 3). A sequence never stops half-way because of protection.
- **Capabilities:** each step's action is checked against its target's capabilities when the config loads. `{ target: lab-players, action: warm }` is a config error, not a runtime surprise.

## 6. CLI Design

### 6.1 Grammar

```
pctl [global flags] <target> [action] [value...]
pctl [global flags] <command> [args...]
```

`<target>` is a thing, alias or group. Commands are the reserved words in Section 6.3.

### 6.2 Target actions

| Action | Meaning | Applies to |
|---|---|---|
| `on` | Power on. If the thing has `default_on`, apply that brightness/color as well | all |
| `off` | Power off | all |
| `toggle` | Invert the current state. For a group, the whole group moves to one state: if any member is on, all turn off; if all are off, all turn on | all |
| `cycle [duration]` | Off, wait, on. Default wait 5s. Uses native cycle where one exists (Netgear PoE cycle, Shelly `toggle_after`) | all |
| `status` (or no action) | Show state, plus brightness/color/power draw where available | all |
| `brightness <level>` / `<level>` | Set brightness and turn on. Accepts a named level, `40`, `40%`, `+10`, `-10` | dimmable |
| `color <color>` / `<color>` | Set color and turn on. Accepts a named color, `#rrggbb`, `rgb(r,g,b)`, `hsb(h,s,b)`, `2700K` | color / color-temp capable |
| `<level> <color>` | Both at once, in either order: `pctl desk-lamp 30% warm` | dimmable + color |

For a group target, a word after the target can also be one of the group's **named actions** (Section 5.6), for example `pctl bench startup` or `pctl ai-rack down`.

Shorthand resolution: if the word after the target is not a built-in action, `pctl` tries it as a group action (group targets only), then as a level, then as a color. Validation guarantees these names never collide (Section 5.4). If nothing matches, it errors with suggestions (nearest names by edit distance).

### 6.3 Commands

| Command | Purpose |
|---|---|
| `pctl list` | List things, groups, aliases, controller, channel and capabilities |
| `pctl status [target...]` | Query state concurrently. With no targets, query everything |
| `pctl groups [group]` | List groups, their flattened members and named actions. With a group name, show each action's steps |
| `pctl colors` / `pctl levels` | Show the named vocabulary |
| `pctl config init` | Write a commented starter config and a starter groups file |
| `pctl config validate` | Strict validation of the main config and the groups file together, with no network access. Non-zero exit on error |
| `pctl config check` | Validate, then reach every controller and confirm auth and channel existence. Example: port 11 exists on a 16-port switch |
| `pctl config path` | Print the resolved config and groups file paths |
| `pctl probe <address>` | Identify an unknown device (Shelly gen, Tasmota, ESPHome/KAUF, Netgear model) and print a config snippet |
| `pctl completion bash\|zsh\|fish` | Shell completion, including thing, group, color and level names from config |
| `pctl version` | Version info |

### 6.4 Global flags

| Flag | Meaning |
|---|---|
| `--config <path>` | Config file override |
| `--groups <path>` | Groups file override |
| `-o, --output text\|json` | Output format. `json` is for scripts |
| `-f, --force` | Allow off/cycle on protected things (`confirm` or `force` mode) without a prompt |
| `-n, --dry-run` | Resolve targets and print the device operations that would run, without touching the network |
| `-t, --timeout <dur>` | Per-operation timeout |
| `-v, --verbose` | Log requests (credentials redacted) |
| `-q, --quiet` | Print nothing on success. Only the exit code matters |

### 6.5 Output and exit codes

Text output is short and human-readable:

```
$ pctl lab-players off
xt5i    off   tswitch1:2
hd225   off   tswitch1:3
ls445   off   tswitch16:11
```

```
$ pctl status desk-lamp
desk-lamp  on  50%  2700K  kauf@192.168.1.60/kauf_bulb
```

A named group action reports results step by step:

```
$ pctl bench startup
step 1  bench-strip   on    ok
step 2  xt5i          on    ok   (after 2s)
        hd225         on    ok
        ls445         on    ok
step 3  desk-lamp     30% 2700K  ok
```

JSON output is one stable schema across all backends, so it can be used from scripts and by other tools.

Exit codes:

| Code | Meaning |
|---|---|
| 0 | Every target succeeded |
| 1 | Usage or config error. Nothing was attempted |
| 2 | At least one target failed. For a built-in action on a group, every member is still attempted and each failure is reported. For a named group action, later steps still run unless the failed step sets `stop_on_error` |
| 3 | Refused. A protected thing needed `--force` |

### 6.6 Protected things

Each thing has a `protect` mode. A thing that does not set one uses `defaults.protect`, which defaults to `never`.

| Mode | `off`, `cycle`, or a `toggle` that would turn it off |
|---|---|
| `never` | Runs normally |
| `confirm` | Interactive TTY: `pctl` asks for confirmation. No TTY: refused (exit 3) unless `--force` |
| `force` | Always needs `--force`. There is no prompt, even on a TTY |

- `on`, `status`, brightness and color are never restricted.
- When a built-in action on a group hits protected members, `pctl` asks once for all `confirm` members on a TTY. Members that are refused are reported, and the rest of the group still runs. The exit code is 3 if anything was refused and nothing failed, otherwise 2.

## 7. Library Architecture

### 7.1 Package layout

```
powerctl/
├── Makefile
├── go.mod
├── VISION.md
├── cmd/
│   └── pctl/                 # CLI: stdlib flag + hand-written target/command router, output formatting
├── pkg/
│   └── powerctl/
│       ├── powerctl.go       # Manager: resolve target -> execute -> results
│       ├── capability.go     # small capability interfaces
│       ├── state.go          # State, Color, Level value types
│       ├── color.go          # parsing + conversion (rgb/hsb/kelvin)
│       ├── registry.go       # driver registry (type -> factory)
│       ├── config/           # load, merge, resolve, validate config + groups file
│       ├── sequence.go       # named group actions: ordered steps, delays, stop_on_error
│       ├── credentials/      # resolve username_env / password_env variables
│       └── driver/
│           ├── netgear/      # wraps github.com/gherlein/go-netgear
│           ├── shelly/       # gen1 + gen2 RPC
│           ├── tasmota/
│           └── kauf/         # ESPHome web_server REST
└── examples/
```

### 7.2 Capability interfaces

The interfaces are kept small and composable. A driver implements only what its device can actually do, and callers discover capabilities with type assertions, in the same style as `io.Reader` and `io.Writer`.

```go
type Switcher interface {
    SetPower(ctx context.Context, on bool) error
    State(ctx context.Context) (State, error)
}

type Cycler interface {
    Cycle(ctx context.Context, offFor time.Duration) error
}

type Dimmer interface {
    SetBrightness(ctx context.Context, percent int) error
}

type Colorer interface {
    SetColor(ctx context.Context, color RGB) error
}

type ColorTemperer interface {
    SetColorTemperature(ctx context.Context, kelvin int) error
}
```

`State` carries `On bool`, plus optional brightness, color, color temperature and power draw (watts). Each optional field is a pointer so that "unknown" is distinct from zero.

If a driver does not implement `Cycler`, the `Manager` builds cycle from `Switcher` (off, sleep, on). Drivers with native cycle implement it themselves so that timing and atomicity are correct.

### 7.3 Driver model

```mermaid
flowchart LR
    CLI[cmd/pctl] --> M[powerctl.Manager]
    M --> CFG[config: resolve name/alias/group]
    M --> REG[driver registry]
    REG --> NG[netgear driver]
    REG --> SH[shelly driver]
    REG --> TA[tasmota driver]
    REG --> KA[kauf driver]
    NG --> GN[go-netgear Client<br/>one per switch, shared]
    SH --> HTTP1[HTTP]
    TA --> HTTP2[HTTP]
    KA --> HTTP3[HTTP]
    GN --> SW[(Netgear switch)]
    HTTP1 --> SD[(Shelly)]
    HTTP2 --> TD[(Tasmota)]
    HTTP3 --> KD[(KAUF bulb)]
```

- A **controller factory** is registered per `type`. It builds one controller instance per config entry, and the Manager instantiates controllers lazily and caches them.
- A controller hands out **endpoints** per channel (`controller.Endpoint(channel)`), and each endpoint implements the capability interfaces.
- Third-party code can register more drivers, for example WLED, Kasa or a generic HTTP driver, without changing core code.

### 7.4 Execution flow

```mermaid
sequenceDiagram
    participant U as user
    participant C as pctl
    participant M as Manager
    participant D as driver endpoint(s)
    U->>C: pctl lab-players off
    C->>M: Do(ctx, "lab-players", Off)
    M->>M: resolve group -> [xt5i, hd225, ls445]
    M->>M: check capabilities + protection
    par concurrent per thing
        M->>D: xt5i SetPower(false)
        M->>D: hd225 SetPower(false)
        M->>D: ls445 SetPower(false)
    end
    D-->>M: per-target result/error
    M-->>C: []Result
    C-->>U: table / json, exit code
```

- Group operations run concurrently, with a bounded worker pool. Operations against the same controller are serialized: Netgear sessions and some ESP devices do not handle concurrent requests well. Operations on different controllers run in parallel.
- **Batching:** when several things share a Netgear switch, the netgear driver combines them into a single `UpdatePort(...)` call where possible. go-netgear already accepts multiple port updates in one request.
- Every operation takes a `context.Context`, and timeouts and cancellation (Ctrl-C) propagate. Cancelling during a named group action stops it before the next step and reports the remaining steps as skipped.

A named group action is a list of the same operations, run one step at a time:

```mermaid
flowchart TD
    A[pctl bench startup] --> V{pre-check: targets,<br/>capabilities, protection}
    V -->|"protected: no TTY and no --force"| R[refuse, exit 3]
    V -- confirm on TTY --> P{ask once}
    P -- no --> R
    P -- yes --> S1
    V -- ok --> S1[step 1: bench-strip on]
    S1 -- ok --> D[wait 2s]
    D --> S2[step 2: lab-players on<br/>fan-out concurrently]
    S2 -- ok --> S3[step 3: desk-lamp 30% warm]
    S1 -->|"error, stop_on_error set"| F[stop, remaining steps skipped, exit 2]
    S2 -- error --> N[record failure, continue]
    N --> S3
    S3 --> E{any step failed?}
    E -- no --> OK[exit 0]
    E -- yes --> X[exit 2]
```

### 7.5 Public library API (sketch)

```go
cfg, err := config.Load(config.Paths{   // or config.LoadDefault()
    Config: configPath,
    Groups: groupsPath,                  // optional
})
manager, err := powerctl.New(cfg)

results, err := manager.Do(ctx, "xt5i", powerctl.Off())
results, err := manager.Do(ctx, "desk-lamp", powerctl.Set(
    powerctl.WithLevel("half"),
    powerctl.WithColor("warm"),
))
states, err := manager.Status(ctx, "bench")
report, err := manager.RunGroupAction(ctx, "bench", "startup")   // per-step results

thing, err := manager.Thing("dgx2")      // typed access for advanced use
if dimmer, ok := thing.Endpoint().(powerctl.Dimmer); ok { ... }
```

The library can also be used without a config file. The program builds controllers and endpoints directly, for example `shelly.New("192.168.1.41", ...).Endpoint(0)`, so test harnesses can construct targets in code.

## 8. Backend Details

### 8.1 Netgear PoE switches

- Implemented on top of `github.com/gherlein/go-netgear` (`pkg/netgear`): `POE().EnablePort`, `DisablePort`, `CyclePower`, `GetPortStatus`, `UpdatePort`. If the driver needs something go-netgear does not expose (for example a public cache-dir option or exported batch helpers), the change is made upstream in go-netgear and powerctl bumps its dependency. No forks and no workarounds inside powerctl.
- Channel = PoE port number (1-based). `config check` checks it against the detected model's port count.
- Capabilities: `Switcher`, `Cycler` (native), and `State` with power draw in watts from `POEPortStatus`.
- Login uses the token cache. On an expired token, the driver re-authenticates once and retries, as `netgearcli`'s `poe-management` does today.
- "Off" means PoE disabled on the port. The data link stays up. Changing the port's link state is out of scope.

### 8.2 Shelly

- Generation detection: `GET /shelly`. Gen2+ responses include `gen`. The result is cached per controller, or pinned with `generation:`.
- Gen1: `GET /relay/<ch>?turn=on|off|toggle`, and `timer=` for cycle. Basic auth.
- Gen2+ (Plus, Pro, Gen3, Gen4): `Switch.Set` (`id`, `on`, `toggle_after` for native cycle), `Switch.Toggle`, `Switch.GetStatus` (includes `apower`). Digest auth.
- Capabilities: `Switcher`, `Cycler` (native via timer/`toggle_after`), power draw where the device meters it.
- Shelly dimmers and RGBW devices (Dimmer 2, RGBW2, Plus RGBW PM) are deferred past v1. They fit the same capability model when added.

### 8.3 Tasmota

- `GET /cm?cmnd=<command>`, with `user=`/`password=` query parameters when web auth is enabled.
- Power: `Power<ch> On|Off|Toggle`. State: `Power<ch>`, plus `Status 8`/`Status 10` for energy sensors.
- Bulbs: `Dimmer <0-100>`, `Color <rrggbb>` (or `HSBColor`), `CT <153-500>` (mireds; the driver converts from Kelvin and clamps to the device range).
- Capabilities depend on the device and are **declared in config**: `capabilities: [power, brightness, color, ct]`, defaulting to `[power]`. Plugs and relays implement `Switcher`. Bulbs also implement `Dimmer`, `Colorer` and `ColorTemperer` as declared. Loading the config never makes network calls. `pctl probe` reads `Status` and module info and suggests a `capabilities` line to paste in.
- Cycle: built from Switcher by the Manager. Tasmota `PulseTime` changes persistent settings and is not used.

### 8.4 KAUF bulbs (ESPHome)

- KAUF BLF10/BLF12 ship with ESPHome and its `web_server` component. The driver uses the ESPHome REST API:
  - `POST /light/<id>/turn_on?brightness=0-255&r=&g=&b=&color_temp=<mireds>&transition=<s>`
  - `POST /light/<id>/turn_off`, `POST /light/<id>/toggle`
  - `GET /light/<id>` for state (JSON)
- The channel identifies the light entity (object id or name, per `url_scheme`) and is optional. Without it the driver discovers the entity on first use: it reads the ESPHome Server-Sent Events stream (`GET /events`, bounded, never read to the end) and picks the first `state` event whose id is `light-kauf_bulb` or starts with `light-kauf_bulb_`. Current KAUF firmware names the light after the bulb (`kauf_bulb_595cba`) and also exposes auxiliary lights ("Warm RGB", "Cold RGB") that discovery skips; old firmware uses plain `kauf_bulb`. The result is cached per controller and used with the object-id URL scheme. A failed discovery is retried on the next call, and the error says to set `channel` explicitly. Set `channel` for bulbs with custom ESPHome configs; an explicit channel does no discovery. `pctl probe` recognizes a bulb by the same discovery.
- **URL scheme.** ESPHome has addressed web_server REST entities in two ways: by object id (`/light/kauf_bulb_595cba/...`, as used by stock KAUF firmware) and, in newer releases, by entity name. Both are supported. A per-thing `url_scheme: object_id | name` selects one, defaulting to the scheme the stock KAUF firmware uses. With `name`, `channel` is required, holds the entity name and is URL-encoded, because discovery yields an object id.
- Optional HTTP basic auth if `web_server` has auth configured, read from `username_env` / `password_env`.
- Capabilities: `Switcher`, `Dimmer`, `Colorer`, `ColorTemperer`, and transitions.
- The ESPHome native API (protobuf over TCP) is deliberately not used in v1. REST needs no API keys or encryption setup and is enough for this job.

## 9. Color and Brightness Model

- **Internal representation:** brightness as an integer percent, 0–100. Color as either RGB or color temperature in Kelvin, never both at once.
- **Parsing:** named color, then `#rgb`/`#rrggbb`, `rgb(r,g,b)`, `hsb(h,s,b)`, `<n>K`. Levels: named level, `<n>`, `<n>%`, and relative `+n`/`-n` (relative needs a state read first).
- **Per-backend conversion** happens in the driver:

| | Brightness | RGB | Color temp |
|---|---|---|---|
| Tasmota | `Dimmer 0-100` | `Color rrggbb` | `CT` mireds 153–500 |
| KAUF / ESPHome | `brightness 0-255` | `r,g,b 0-255` | `color_temp` mireds |
| Shelly (relay) | n/a | n/a | n/a |
| Netgear | n/a | n/a | n/a |

- A thing given a color it cannot show (for example an RGB value on a CT-only bulb) is a hard error. There is no approximation.

## 10. Testing Strategy

- **Unit tests** for config parsing and validation, name/alias/group resolution (cycles, collisions), color/level parsing and conversion, and credential resolution.
- **Groups file tests**: path resolution order, an explicit path that is missing, a `groups:` key in the main config being rejected, name collisions across files, step targets outside the group, capability checks per step, and the protection pre-check.
- **Sequence tests** with fake endpoints and a fake clock: step order, delays, continue-by-default, `stop_on_error`, cancellation part-way through, and how steps are reported.
- **Driver tests** against `httptest.Server` fakes that record and verify requests for each backend: Shelly Gen1 and Gen2 (including digest auth), Tasmota, ESPHome REST, and a Netgear fake (go-netgear's existing test fixtures can be reused).
- **Manager tests** with in-memory fake endpoints. They cover concurrency, per-controller serialization, partial failure and exit codes, each protect mode (`never`, `confirm` with and without a TTY, `force`), and dry-run.
- **Hardware integration tests** behind a build tag, run against a real bench config (`make test-hardware`). They are never run by default.
- All building and testing goes through the `Makefile` (`make build`, `make test`, `make run-tests`, `make check`).

## 11. Milestones

```mermaid
flowchart LR
    M1[M1: core + config<br/>Manager, capabilities,<br/>config load/validate,<br/>credentials] --> M2[M2: power drivers<br/>netgear, shelly gen1/gen2,<br/>tasmota power]
    M2 --> M3[M3: pctl CLI<br/>on/off/toggle/cycle/status,<br/>groups file, named group actions,<br/>protect, json, dry-run]
    M3 --> M4[M4: lighting<br/>kauf, tasmota bulbs,<br/>colors, levels, default_on]
    M4 --> M5[M5: polish<br/>probe, config check,<br/>completion, config init]
```

1. **M1: core.** Capability interfaces, value types, config schema with strict validation, credential resolution, Manager with resolution and fan-out.
2. **M2: power drivers.** Netgear (via go-netgear), Shelly Gen1 and Gen2+, Tasmota power.
3. **M3: CLI.** Full target grammar for power, the groups file, named group actions (ordered steps, delays, `stop_on_error`), protected things, output formats, exit codes, dry-run.
4. **M4: lighting.** KAUF and Tasmota bulb drivers, brightness and color grammar, named vocabulary, `default_on`.
5. **M5: operations polish.** `probe`, `config check`, `config init`, shell completion, packaging and release: GoReleaser builds for Linux amd64, arm64 and armv7 and macOS amd64 and arm64, published to GitHub Releases and the `gherlein/homebrew-tap` formula.

## 12. Possible Future Work

- **Cross-group scenes**: named group actions already cover most scene needs inside one group. A top-level `scenes:` section in the groups file could later allow sequences that span unrelated groups.
- **MQTT transport** for Tasmota and Shelly, for devices on isolated networks.
- More drivers: WLED, Kasa/Tapo, Shelly RGBW/dimmers, generic HTTP, USB relay boards.
- **Parallel steps inside a sequence**, for example two independent steps that start together, beyond the fan-out within a single group step.
- A small HTTP/gRPC daemon wrapping the library for web UIs or remote control.
- Integration with BrightSign bench automation, such as power-cycling a player as a test step.

## 13. Decisions

| # | Topic | Decision |
|---|---|---|
| 1 | Module path | `github.com/emergingrobotics/powerctl` |
| 2 | Config format | YAML for both the main config and the groups file |
| 3 | Netgear "off" | PoE disable only. The port link stays up |
| 4 | Unsupported color | Hard error, no approximation |
| 5 | Built-in action on a group | Attempt every member, report each failure, exit 2 |
| 6 | Protection | Per-thing `protect: never \| confirm \| force`. `confirm` with no TTY is refused (exit 3) unless `--force` |
| 7 | go-netgear | Small upstream changes are acceptable when the driver needs them |
| 8 | Shelly lighting devices | Deferred past v1 |
| 9 | Where groups live | Groups file only. `groups:` in the main config is an error |
| 10 | Number of groups files | Exactly one per invocation. No `groups.d/` |
| 11 | Step targets | Members of the group only (directly or through nested groups) |
| 12 | Composing group actions | Not in v1 |
| 13 | Sequence step failure | Continue by default. A step can set `stop_on_error: true` |
| 14 | Confirming a group action | Ask once, before step 1, listing every protected step. A "no" runs nothing |
| 15 | Mixed group result exit code | Any failure gives 2. 3 only if something was refused and nothing failed |
| 16 | `toggle` on a group | Unified: if any member is on, all turn off; otherwise all turn on |
| 17 | CLI parsing | stdlib `flag` plus a hand-written router. No CLI framework dependency |
| 18 | Tasmota capabilities | Declared in config, default `[power]`. `probe` suggests a value |
| 19 | ESPHome / KAUF URLs | Both object-id and name-based URLs, per-thing `url_scheme`, defaulting to stock KAUF firmware |
| 20 | Platforms and release | Linux amd64, arm64, armv7 and macOS amd64, arm64. GoReleaser, GitHub Releases, `gherlein/homebrew-tap` |
| 21 | Credentials | Environment variables only, named in config (`password_env`, `username_env`). No literals, commands, prompts or implicit fallbacks |
