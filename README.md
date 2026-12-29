# medic

See what fills your disk and memory, clean what is safe to delete, and uninstall apps with everything they left behind.
For macOS and Windows.

![How medic works: your disk is full, medic examines it and labels everything SAFE, CAUTION or REVIEW, then you pick and medic cleans, also inside Docker and Podman VMs, while your own files stay. With many AI agents, medic shows which are working and which are idle and safe to close](docs/how-medic-works.svg)

- **Cleans inside your Docker, Podman and Colima VMs, never your data behind your back.** Unused images, build cache and system logs go when you pick them.
  A volume that may hold a database is only reported, or deleted together with its long-stopped container when you choose that container.
- **Read-only by default.** Nothing is deleted unless you run a cleanup or an uninstall, review what it found, and confirm.
- **One small program, no dependencies.** For macOS (Apple silicon and Intel) and Windows (x64 and ARM).
- **A menu bar app for Mac.** CPU and memory at a glance, next to the battery, from a DMG you drag to Applications.

Formerly `storage-doctor`.

![Example output of medic on a Mac](docs/screenshot-macos.svg)

<details>
<summary>Windows example</summary>

![Example output of medic on Windows](docs/screenshot-windows.svg)

</details>

<sub>Example output with sample data.</sub>

## Download

| System | Download | What it is |
| --- | --- | --- |
| Mac | [Medic.dmg](https://github.com/f-bahesna/medic/releases/latest/download/Medic.dmg) | The [menu bar app](#menu-bar-app-mac), with the `medic` command inside |
| Mac | [Apple silicon](https://github.com/f-bahesna/medic/releases/latest/download/medic_macos_arm64.tar.gz), [Intel](https://github.com/f-bahesna/medic/releases/latest/download/medic_macos_amd64.tar.gz) | The `medic` command only |
| Windows | [x64](https://github.com/f-bahesna/medic/releases/latest/download/medic_windows_amd64.zip), [ARM](https://github.com/f-bahesna/medic/releases/latest/download/medic_windows_arm64.zip) | The `medic` command, `medic.exe`, which runs in PowerShell or Command Prompt |

The links always point to the latest release; older versions are on the [releases page](https://github.com/f-bahesna/medic/releases).
For the command, the install commands below are easier: they put `medic` on your PATH and keep macOS from stopping it.

## Install

**Mac** (macOS 11 or newer), in Terminal:

```sh
curl -fsSL https://github.com/f-bahesna/medic/releases/latest/download/install.sh | bash
```

**Windows** (10 or 11), in PowerShell:

```powershell
irm https://github.com/f-bahesna/medic/releases/latest/download/install.ps1 | iex
```

Open a new terminal window and run `medic`.

The installer:

- verifies the download against the release's `SHA256SUMS`,
- installs for your user only, without `sudo` or administrator rights,
- adds medic to your PATH (Mac: `~/.local/bin`, Windows: `%LOCALAPPDATA%\Programs\medic\bin`).

| To | Mac | Windows |
| --- | --- | --- |
| Update | `medic update` (0.7.0 and older: run the install command again) | `medic update` (0.7.0 and older: run the install command again) |
| Install a specific version | `... \| bash -s -- --version v0.5.0` | `& ([scriptblock]::Create((irm .../install.ps1))) -Version v0.5.0` |
| Uninstall | `... \| bash -s -- --uninstall` | `& ([scriptblock]::Create((irm .../install.ps1))) -Uninstall` |
| Run without installing | Download `medic_macos_arm64.tar.gz` (or `amd64` for Intel) from the [latest release](https://github.com/f-bahesna/medic/releases/latest), unpack it, run `xattr -d com.apple.quarantine medic` once, then `./medic` | Download `medic_windows_amd64.zip` (or `arm64`), unpack it, run `.\medic.exe` |

A `medic` downloaded with a browser is stopped by macOS (`zsh: killed ./medic`), because it is not notarized by Apple.
The install command above does not have this problem, and the `xattr` line fixes a browser download.

### Menu bar app (Mac)

Medic.app shows CPU and RAM use in the menu bar, like the battery percentage: `CPU 23%  RAM 71%`.
Click it for CPU, memory pressure, swap, free disk space, and the apps using the most memory and CPU.

To install it:

1. Download [Medic.dmg](https://github.com/f-bahesna/medic/releases/latest/download/Medic.dmg) and open it.
2. Drag Medic to Applications, then open Medic from Applications.
3. The first time, macOS says it cannot verify Medic, because it is not notarized by Apple.
   Click **Done**, open **System Settings > Privacy & Security**, scroll down and click **Open Anyway** next to Medic.
   You only do this once.

![The Medic.dmg window: drag Medic to Applications](docs/screenshot-dmg.png)

Medic then shows `CPU 23%  RAM 71%` at the top right of the screen, with no Dock icon.
Click it to open its menu:

![Medic's menu, with the Show in Menu Bar choices open](docs/screenshot-menubar.png)

From its menu you can:

- open the full report or a cleanup in Terminal, or Activity Monitor,
- install the `medic` command, which is built in, so you do not need the install command above,
- choose what the menu bar shows in **Show in Menu Bar**: CPU and RAM, CPU only or RAM only,
- open Medic at login (macOS 13 or newer).

The RAM figure turns orange or red when macOS is short on memory, not when "used" is high: high use is normal on a Mac.
Medic.app needs macOS 11 or newer, and runs natively on Apple silicon and Intel.
To remove it, quit it from its menu and move it from Applications to the Trash.

## Usage

The same commands work on Mac and Windows.

| Command | What it does |
| --- | --- |
| `medic` | Full report |
| `medic disk` | The storage part of the report: space hogs, dev folders, large files |
| `medic memory` | Memory only: usage, pressure, top apps |
| `medic clean` | Pick SAFE and CAUTION items to clean |
| `medic purge` | Pick `node_modules`, venvs and build folders of projects untouched for 30 days |
| `medic check` | Exit 1 when free space is under 10% or memory pressure is critical |
| `medic apps` | Installed apps, biggest first, with when they were last used |
| `medic startup` | What starts by itself at login or boot, and the memory it uses now |
| `medic update` | Replace medic, and Medic.app on a Mac, with the latest release |
| `medic uninstall Slack` | Review an app and everything it left behind, then remove what you pick |
| `medic --help` | Show all options |

`clean` and `purge` list what they found with numbers.
Answer `1,3`, `2-5`, `all` or `safe`, then confirm once.

| Option | Works with | What it does |
| --- | --- | --- |
| `--dry-run` | clean, purge, uninstall | Show what would happen, change nothing |
| `--yes` | clean, purge | Do not ask. Without `--only`, `clean` takes SAFE items only |
| `--only safe,npm` | clean | Limit to these levels or item ids |
| `--older-than 90` | purge | Project age in days, `0` for all projects |
| `--min-free 20G` | check, clean | Free space needed, as a size or a percentage. `clean` does nothing when that much is free |
| `--json` | report, disk, memory, purge, check, apps, startup | Machine-readable output, sizes in bytes |
| `--quick` | report, disk | Skip the slow scans |
| `--dev-dir ~/work` | report, disk, purge | Also scan this project folder |
| `--large 2000` | report, disk | List files bigger than 2000 MB |

PowerShell-style options from older versions still work: `-DryRun`, `-Yes`, `-Only safe`, `-Json`.

Exit codes: `0` ok, `1` error or failed check, `2` wrong usage.

### Automation

```sh
medic check --min-free 20G || echo "Disk almost full"   # in cron or CI
medic clean --yes --only safe                             # clean SAFE items without asking
medic report --json | jq '.summary'                       # use the numbers elsewhere
```

### Startup items

`medic startup` lists what starts by itself, biggest memory first, and only reads: it never turns anything off.

- **Mac**: the launch agents (start at login) and launch daemons (start at boot) that apps installed, in `~/Library/LaunchAgents`, `/Library/LaunchAgents` and `/Library/LaunchDaemons`.
  Apple's own items and Login Items are not listed.
- **Windows**: the Run registry keys, the Startup folders and the services set to start automatically.
  Microsoft's own services and Task Scheduler are not listed.

An item that starts only when something asks for it shows as `on demand`.
Memory and CPU are shown only for items that run now.

Two things are flagged:

- `program missing`: the file it starts is gone, usually because the app was uninstalled.
- `duplicate`: the same name appears twice, like a Homebrew service installed as both an agent and a daemon.

For these, medic prints the command that stops the item from starting, like `launchctl disable gui/501/com.adobe.ccxprocess`, for you to run.
`--json` has that command for every item.

### Updating

`medic update` replaces medic with the latest release, and on a Mac Medic.app too, wherever of the two is older.
It shows the versions, like `0.7.0 -> 0.8.0`, and asks before it changes anything.
A running Medic.app is quit, replaced and started again.

- `medic update --check` only looks, and exits with `1` when there is an update.
- `medic update --yes` does not ask.

A `medic` that Homebrew or winget installed is not replaced: medic shows the command to run instead, like `brew upgrade medic`, and exits with `1`.

Every download is checked against the release's `SHA256SUMS` and run once before the installed version is replaced.
This is the only command that goes online, and medic never updates by itself.

### Uninstalling apps

`medic uninstall NAME` never removes anything before you have seen it.
It lists the app and every file or folder it left behind, with its size and how it was found:

- **bundle id** (Mac): named after the app's id, like `~/Library/Containers/com.tinyspeck.slackmacgap`.
- **same name**: a folder with the app's exact name, like `~/Library/Application Support/Zed`.
  Check these: another app could use the same name.
- **install folder** (Windows): where the app was installed.

You pick what to remove, confirm once, and it moves to the Trash or Recycle Bin, so you can put it back.
On a Mac, quit the app first; apps from the App Store ask for your password.
On Windows, the app's own uninstaller runs first, then you review what it left behind.
Apple's own apps, Windows system components and Microsoft Store apps are not listed.

## What it reports

- **Disk**: capacity, used and free space.
- **Memory**: RAM in use, swap or page file, memory pressure, top apps by memory.
- **AI sessions**: the Claude Code sessions that run now, with their folder, memory, whether each works, sits idle or left commands running, and which may be stuck.
  Medic never stops a session, and reads only its status, not your conversations.
- **Space hogs**: known cache and data locations, with size, safety level and a one-line explanation.
- **Container volumes**: Podman and Docker volumes, what uses them and since when that stopped, while Podman or Docker runs.
- **Container virtual machines**: unused images, build cache and system logs you can clean in Podman, Docker Desktop and Colima, and in `medic memory` how much memory each uses now.
- **Breakdown**: the biggest folders in `~/Library` (Mac) or `AppData` (Windows).
- **Dev dependencies**: `node_modules` and Python venvs in your project folders (`~/dev`, `~/Projects`, `~/code` and similar).
- **Delete commands**: the exact command to clean each SAFE and CAUTION item by hand.
- **Large files**: the biggest files in your home folder.
- **Managed by the system**: Time Machine snapshots, `pagefile.sys`, `WinSxS`, and how to reduce them safely.

## Safety levels

| Level | Meaning | Cleaned by medic? |
| --- | --- | --- |
| `SAFE` | Regenerated automatically: caches, logs, temp files, build output | Yes, after you confirm |
| `CAUTION` | You lose more than a cache: stopped containers, unused images, local Maven artifacts | Yes, after you confirm |
| `REVIEW` | May contain your data: Downloads, phone backups, Photos, virtual machines, container volumes | Never |

How `clean` and `purge` stay safe:

- A tool's own cleanup command is used when it has one (`npm cache clean`, `go clean -modcache`, `docker builder prune`).
- Otherwise only the contents of folders on a fixed allowlist are deleted.
- `purge` only deletes a folder when the file that proves what it is sits next to it (`package.json`, `Cargo.toml`, `pom.xml`, `build.gradle`) or inside it (`pyvenv.cfg`).
- Of the container volumes, only a `docker buildx` build cache whose builder is stopped is `SAFE`.
- A container that stopped 7 or more days ago is `CAUTION` together with its unnamed volume, which can hold a database.
  `--yes` skips it unless you name it: `--only stopped_container`.
- Any other volume can hold a database, even one no container uses, so medic shows the command and leaves it to you.
- After cleaning inside a Podman or Colima machine, medic runs `fstrim` in it, so your Mac gets the space back at once.
- Symlinks and junctions are never followed.
- Installers in Downloads go to the Trash or Recycle Bin, so you can restore them.

## Notes

- **Mac permissions:** grant Terminal Full Disk Access (System Settings > Privacy & Security) to include Trash and Mail.
  Do not use `sudo`, medic refuses it.
- **Windows administrator:** run `medic` in **Terminal (Admin)** to also include system caches (Windows Update, crash dumps, `Windows.old`).
  These items are marked `[admin]`.
- **Sizes** use the same units as Finder (decimal) and Explorer (binary).
  Finder may show more free space, because it counts purgeable space.

## Contributing

See [CONTRIBUTING.md](CONTRIBUTING.md).

## License

[MIT](LICENSE)
