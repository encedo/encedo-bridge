# Encedo Bridge: notes for developers

The architecture, the flows and the configuration file are described in the [README](../README.md). This is what
a developer needs beyond that. The rules a change has to keep are in [CLAUDE.md](../CLAUDE.md).

## The window

```
encedo-bridge-gui [-config file] [-connect] [-background] [-theme auto|dark|light] [-version]
```

The model is hem-ssh-agent's: one small window of a fixed size that shows one page at a time (`gui/pages.go`),
and a tray menu with the state, the one action it calls for, Open window and Quit.

- **Status**: the state, the public address with a Copy button, the PPA, the connections; below it About,
  Settings, Close and the one action: *Set up...*, *Register*, *Connect* or *Disconnect*. What went wrong is said
  here in words; the log has the error itself.
- **Set up**: the PPA's address and the gateway's (Encedo's unless changed), then a login. A PPA that has a
  bridge's key already leads to a page that says so, before anything is made (*Replace* or *Cancel*).
- **Settings**: the PPA, the appearance, forwarding of plain HTTP (off by default), start at login (macOS: a LaunchAgent with `-background`), *Set up
  again...*, *Access...*, *Advanced...* (the configuration, read-only, and *Erase...*: the key deleted from the PPA, then the
  program as new) and *Show log*.
- **Access** (`gui/access.go`): everyone or only the listed addresses, and the blocked ones. It opens with the copy in
  the configuration; the first time, and with *Reload*, it asks the gateway. *Save* reads the gateway's lists, and
  offers *Load theirs* or *Save mine* when they changed meanwhile. The login is kept while the page is open.
- **Logging in** (`gui/login.go`): a paired phone is asked, in a modal with the time left, *Use password* and
  *Cancel*; without one the password, in a modal.
- **About** (`gui/about.go`): the version, the commit (a link to the project on GitHub) and the maker.
- Closing the window keeps the bridge working in the tray where the desktop has one. On a desktop without a
  tray, closing the window ends the program (it asks first while the bridge works). When the bridge ends by
  itself (the PPA unplugged) it says so at the tray icon.
- A second start shows the window that is already there. `-connect` connects at start.

The look (palette, one window per user, the tray check on Linux) comes from encedo-wg-hsm.

## Behaviour of the bridge

- A bridge bound to a PPA reads the module's status every 5 seconds. Two misses in a row, or a restart of the
  module, end the bridge.
- A bridge with its key in the file checks only that the PPA takes a TCP connection. Its tunnel goes down
  with the PPA and comes up again by itself.
- The gateway's name is looked up each time the tunnel comes up.
- A configuration file of a version before 0.9.0, kept by the window under `com.encedo.bridge` in the system's
  application data, is moved to the present place at the first start.

## The gateway's interface

Calls to `gateway_api`, JSON over HTTPS (`prove` and `Register` in `ppa/ppa.go`, `ppa/access.go`):

| Call | Sent | Answer |
|---|---|---|
| `POST /bridge/challenge` | the bridge's public key; the PPA's sealing key | a one-time challenge |
| `POST /bridge/register` | the public key, the module's attestation (blocks `host`, `device`, `key`) | the tunnel address; the gateway's key, endpoint and tunnel address |
| `POST /bridge/acl/challenge` | the same as for a registration, and `action`: `get`, or `set` with `allow` and `deny` | a one-time challenge for just that |
| `POST /bridge/acl` | the same action and lists, the module's attestation | the name and its lists, as the gateway keeps them |

An empty `allow` lets everyone in, so a list that cannot be read is an error and never an empty list. A list holds up
to 256 IPv4 addresses or subnets. The gateway takes 10 requests a minute from one address.

A registration waits for the first tunnel: the gateway turns the name on after it has seen the attested certificate
through it, and drops a registration that stays unused for an hour. An active one is dropped after 90 days without a
handshake. There is no call to unregister.

## Tests

```
go test ./...                               # a real tunnel between a stand-in gateway and PPA
cd gui && go test .                         # the window against a running bridge
cd gui && BRIDGE_SNAPSHOTS=<dir> go test .  # also writes pictures of the window in each state
```

They need no PPA, gateway or internet. On Linux the window's tests need the build headers named in
[build.yml](../.github/workflows/build.yml), no display.

## Packages

| Script | Runs on | Makes |
|---|---|---|
| `packaging/build.sh` | the system it builds for | both programs in `dist/bin/<os>-<arch>/` |
| `gui/macos/build.sh` | macOS, Apple silicon | the same, `dist/Encedo Bridge.app` and the `.dmg` |
| `packaging/package.sh <os-arch>...` | Linux or macOS | `.deb`, `.rpm`, Windows `setup.exe` (needs `makensis`), command-line archives |
| `packaging/licences.sh` | any | `THIRD_PARTY_LICENSES.txt`; run it after a change of dependencies |

All packages end up in `dist/packages/`. The [Build workflow](../.github/workflows/build.yml) does this on every push
to `main` and every pull request: tests and builds on all five targets, makes the packages, installs each on its
system, asks for the version and uninstalls it. The result is the run's artifact `packages`.

Linux programs are built on Ubuntu 22.04, so they need glibc 2.35 or later.

## Releases

1. Set the version in `version/version.go`; it is written nowhere else. Merge it and wait for a green build.
2. Tag that commit `v<version>` and push the tag. The workflow checks that the tag names the version and puts the
   packages with `SHA256SUMS` into a **draft** release.
3. Try the packages from the draft, then publish it.

The packages are not signed yet. Signing (Developer ID and notarisation for macOS, Azure Artifact Signing for
Windows) is to follow the setup of hem-ssh-agent.
