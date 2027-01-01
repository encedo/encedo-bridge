# Encedo Bridge

Reach the Encedo PPA you left plugged in at home from anywhere on the internet.

The Encedo PPA is a hardware security module on USB: it keeps cryptographic keys and uses them inside the device.
More at [rkv.pl](https://rkv.pl).

Encedo Bridge runs on the computer the PPA is plugged into. It keeps a WireGuard tunnel to the Encedo
gateway and passes the connections that arrive through it on to the PPA, which then answers at
`https://<name>.go.ence.do`. TLS ends in the PPA, so the gateway and the bridge carry ciphertext only.

<p align="center">
  <img src="docs/screenshots/status.png" width="32%" alt="Connected: the PPA's public address, its address on this computer and the connections">
  <img src="docs/screenshots/phone.png" width="32%" alt="The login is approved on the paired phone">
  <img src="docs/screenshots/access.png" width="32%" alt="Only the listed addresses can reach the PPA">
</p>

- **Nothing to configure on the network.** WireGuard runs inside the program: no driver, no network
  interface, no administrator rights, no open port on the router.
- **The bridge's key belongs to the PPA.** On the disk it is sealed to a key that never leaves the module,
  and only a login to that module opens it.
- **You decide when the PPA is online.** Disconnect, quit or unplug the PPA, and it is off the internet.

Contents: [Requirements](#requirements) · [Installation](#installation) · [Getting started](#getting-started) ·
[Command line](#command-line) · [Architecture](#architecture) · [Flows](#flows) ·
[Configuration file](#configuration-file) · [Security](#security) · [Building](#building) · [Licence](#licence)

## Requirements

- An Encedo PPA with firmware 1.4.0 or later, personalised with a name of its own under `ence.do`, with
  **Bridge mode** on. Its certificate then also covers `<name>.go.ence.do`.
- A computer that stays on, with the PPA plugged in, and outgoing internet access: UDP 51821 for the tunnel
  and TCP 8080 for the registration.

## Installation

| System | Package | Notes |
|---|---|---|
| macOS 12 or later, Apple silicon | `encedo-bridge-<version>-macos-arm64.dmg` | drag the app to Applications |
| Windows, x64 or ARM | `encedo-bridge-<version>-windows-<amd64\|arm64>-setup.exe` | installs for the current user, no administrator rights |
| Debian, Ubuntu | `encedo-bridge-<version>-linux-<amd64\|arm64>.deb` | `sudo apt install ./<file>` |
| Fedora and relatives | `encedo-bridge-<version>-linux-<amd64\|arm64>.rpm` | `sudo dnf install ./<file>` |
| Command line only | `encedo-bridge-cli-<version>-<system>-<arch>.tar.gz` or `.zip` | one file, no dependencies |

The Windows and Linux packages install the window (`encedo-bridge-gui`) and the command line
(`encedo-bridge`).

From 0.10.0 the Windows and macOS packages are signed, and those for macOS are notarised by Apple. Windows
SmartScreen can still warn about a new release until enough people have run it. The Linux packages are not signed:
compare them with `SHA256SUMS`.

**New versions.** From 0.11.1, turn on **Settings > New versions** and the window asks GitHub once a day; a newer
version is then said at the tray icon and in the window, with a link to it. It is off at first, because GitHub sees
your IP address when it is asked. Nothing is downloaded or installed by itself.

Uninstalling leaves the configuration in place. To remove the bridge completely, use
**Settings > Advanced > Erase...** first.

## Getting started

1. Start Encedo Bridge and press **Set up...**.
2. Enter the PPA's own address, `<name>.ence.do`. The gateway is filled in already. Press **Continue** and log
   in to the PPA. The bridge makes its key and registers at the gateway.
3. Press **Connect**. Shortly after the setup this needs no new login; later it does. The first time, allow about
   a minute before `https://<name>.go.ence.do` answers.

The program stays in the system tray (the menu bar on a Mac) when its window is closed.

**Logging in.** When a phone is paired with the PPA, the login is approved in the Encedo authenticator;
**Use password** takes the password instead. Without a paired phone the password is asked for at once.

**Who can reach the PPA.** Everyone, until you say otherwise: **Settings > Access...** limits it to the IPv4
addresses and subnets you list, and blocks the ones you never want. A blocked address stays out even when it is
allowed as well. See [Who can reach the PPA](#who-can-reach-the-ppa).

**One bridge for a PPA.** The PPA's name leads to one tunnel, so do not run the same configuration on two
computers at once.

| Situation | What to do |
|---|---|
| Another computer | Copy the [configuration file](#configuration-file). It works with the same PPA and a login. |
| The file is lost | Set the bridge up again. The old key cannot be recovered; the name stays, because it comes from the PPA. |
| Start over | **Settings > Advanced > Erase...** deletes the bridge's key from the PPA, after a login, and the configuration. Copies of the file stop working too. |
| Not used for 90 days | The gateway forgets the bridge: press **Register**, or run `encedo-bridge register`. |

## Command line

For a server or a small router, without a desktop:

```
encedo-bridge
```

The first time it asks for the PPA's address, sets the bridge up, registers it and connects. After that it only
logs in and connects, until interrupted (Ctrl+C). It uses the same configuration as the window.

| Command | |
|---|---|
| `encedo-bridge` | connect; set up first what is missing |
| `encedo-bridge setup` | bind the bridge to the PPA (a new key) and register it |
| `encedo-bridge register` | register again |
| `encedo-bridge run` | connect with a bridge that is set up; never sets one up |
| `encedo-bridge access` | show who can reach the PPA, or change it: `-allow 203.0.113.7,198.51.100.0/24`, `-deny 192.0.2.15`; `-allow everyone` and `-deny none` empty a list |
| `encedo-bridge genkey` | a key pair for a [configuration written by hand](#a-configuration-written-by-hand) |
| `encedo-bridge version` | the version and the commit it was built from; with `-check` also whether GitHub has a newer one |

`encedo-bridge help` lists the options.

A paired phone is asked first and has 90 seconds; press Enter to use the password instead. `-phone` and
`-password` allow only the one or the other. Without a terminal the password is read from the standard input, or
taken from `ENCEDO_BRIDGE_PASSWORD`; when that is set, the phone is not asked.

### As a service

From 0.11.1 the packages carry a service for systemd and for launchd. It is **off until you turn it on**, runs as
you, without root, and uses your configuration. Set the bridge up first (`encedo-bridge setup`), and do not run
the service and the window with the same configuration at once.

Every start needs a login, so have a phone paired with the PPA: it is asked when the service starts. For the same
reason the service does not start again by itself when nobody approves, or after the PPA was unplugged.

**Linux.** The `.deb` and `.rpm` install it. From the command-line archive, copy `encedo-bridge` to
`/usr/local/bin` and `encedo-bridge.service` to `~/.config/systemd/user/`, then run
`systemctl --user daemon-reload`.

```
systemctl --user start encedo-bridge       # now; stop ends it
systemctl --user enable encedo-bridge      # at every login; disable takes it back
sudo loginctl enable-linger "$USER"        # with enable: when the computer starts, and after you log out
journalctl --user -u encedo-bridge -f      # what it says
```

**macOS.** From the command-line archive, in its directory:

```
sudo mkdir -p /usr/local/bin && sudo cp encedo-bridge /usr/local/bin/
mkdir -p ~/Library/LaunchAgents && cp com.encedo.bridge.cli.plist ~/Library/LaunchAgents/
launchctl bootstrap gui/$(id -u) ~/Library/LaunchAgents/com.encedo.bridge.cli.plist    # now, and at every login
launchctl bootout gui/$(id -u)/com.encedo.bridge.cli                                   # stop, until the next login
tail -f ~/Library/Logs/encedo-bridge.log                                               # what it says
```

To turn it off for good, stop it and delete the file from `~/Library/LaunchAgents`.

**With nobody to approve.** On Linux, `systemctl --user edit encedo-bridge` can give the service the password:

```
[Unit]
StartLimitIntervalSec=1h
StartLimitBurst=5

[Service]
Environment="ENCEDO_BRIDGE_PASSWORD=<password>"
Restart=on-failure
RestartSec=60
```

The password is then on the disk in the clear: whoever can read that file, and reach the PPA, can log in to it.
Make the file readable for you only (`chmod 600 ~/.config/systemd/user/encedo-bridge.service.d/override.conf`).

## Architecture

```mermaid
flowchart LR
    B["Browser or app<br/>anywhere"]
    G["Encedo gateway<br/>wg2.ence.do"]
    subgraph home["Your computer"]
        E["Encedo Bridge<br/>WireGuard in user space"]
    end
    P["Encedo PPA<br/>USB network"]
    B -- "TLS<br/>&lt;name&gt;.go.ence.do:443" --> G
    G == "WireGuard, UDP 51821<br/>carries the same TLS" ==> E
    E -- "TCP over USB<br/>the same TLS" --> P
```

| Part | What it does | What it can see |
|---|---|---|
| **Gateway** (`wg2.ence.do`) | Registers bridges, points `<name>.go.ence.do` at the right tunnel by the server name in the TLS handshake | names, addresses and amounts of traffic; HTTPS stays encrypted |
| **Encedo Bridge** | Holds the tunnel, passes each connection on to the PPA, watches that the PPA is there | the same |
| **PPA** | Ends TLS with its own certificate, authenticates the user, holds the key that opens the bridge's key | everything addressed to it |

Inside the bridge there is no network interface and no routing, and nothing for the system to set up:

```mermaid
flowchart LR
    U["UDP from<br/>the gateway"] --> W["wireguard-go<br/>decrypts"]
    W -- "IP packets" --> N["gVisor netstack<br/>TCP/IP in memory"]
    N -- "TCP connection" --> F["the bridge<br/>copies the bytes"]
    F -- "TCP over USB" --> P["PPA"]
```

WireGuard delivers IP packets, not connections. Normally the system's kernel turns the one into the other, which
takes a network interface and administrator rights. Here the TCP/IP stack of [gVisor](https://gvisor.dev) does it
in the program's own memory. The bridge's tunnel address exists only there; the bridge listens on it, opens an
ordinary connection to the same port of the PPA for each one that arrives, and copies the bytes both ways.

Only HTTPS (port 443) is passed on. Plain HTTP (port 80) is not encrypted on the way to the gateway, so it is off
until you turn it on: **Settings > Forward HTTP**, or `"ports": [80, 443]` in the configuration file.

There are two programs with one core. Each holds the bridge itself; nothing runs in the
background unless you turn on [the service](#as-a-service).

| Directory | Contents |
|---|---|
| `bridge/` | the core: configuration file, tunnel, forwarding |
| `ppa/` | everything asked of the PPA: setup, registration, login, unlocking, the watch; who can reach it |
| `main.go`, `login.go` | `encedo-bridge`, the command line |
| `gui/` | `encedo-bridge-gui`, the window and the tray icon; a Go module of its own, because it needs cgo |
| `version/` | the version, the one place it is written, and the look for a newer one |
| `packaging/`, `gui/macos/` | the installers |

## Flows

### Set up and register

The gateway takes a bridge on the word of the module, not of the computer. The module signs an attestation
that says that it is a genuine PPA, what its name is and which certificate it serves, in answer to a one-time
challenge that is bound to the bridge's key. It cannot be prepared in advance, used twice or used for another key.

```mermaid
sequenceDiagram
    actor U as Owner
    participant E as Encedo Bridge
    participant P as PPA
    participant G as Gateway
    U->>E: the PPA's address, a login
    E->>P: make a key (ML-KEM-768)
    Note over P: the private half never leaves the module
    E->>E: make a WireGuard key pair
    E->>P: seal the WireGuard private key
    P-->>E: sealed key
    E->>G: challenge for this public key?
    G-->>E: one-time challenge
    E->>P: attest, with the challenge
    P-->>E: signed attestation: name, certificate, key
    E->>G: register: public key, attestation
    G->>G: check the attestation
    G-->>E: tunnel address, gateway's key and endpoint
    E->>E: write bridge.json
```

The name is turned on after the first Connect, once the gateway has seen the attested certificate through the
tunnel. Registering the same PPA again replaces its bridge's key and keeps its tunnel address.

The challenge normally comes from Encedo's attestation service, `attest.encedo.com`, through the gateway. The
service then also checks that the module holds the key the bridge's key is sealed to. When it gives none, the
gateway makes the challenge itself.

### Connect and disconnect

```mermaid
sequenceDiagram
    actor U as Owner
    participant E as Encedo Bridge
    participant P as PPA
    participant G as Gateway
    U->>E: Connect
    E->>P: log in (phone or password), for this one key
    E->>P: open the sealed WireGuard key
    P-->>E: WireGuard key, kept in memory only
    E->>G: WireGuard handshake
    Note over E,G: the tunnel is up
    loop every 5 seconds
        E->>P: status
    end
    alt Disconnect or Quit
        U->>E: Disconnect
    else the PPA is unplugged or restarts
        P--xE: no answer
    end
    E->>E: close the tunnel, forget the key
```

The login of a setup or a registration also does for the first Connect after it, while it is valid. After that every
Connect takes a new login. The gateway is not told about the end; a browser that tries the
address afterwards waits up to 10 seconds before it fails.

### Who can reach the PPA

The gateway keeps two lists for the PPA's name, allowed and blocked, and enforces them: it is the only part that sees
a visitor's address. It takes a change from the owner of the PPA only, with an attestation as at the registration,
bound to the very lists that are sent. The lists stay when the bridge is registered again.

The bridge keeps a copy in its configuration file, so looking at the lists takes no login and no request. The
gateway's administrator can change them too. **Reload** (`-reload`) asks the gateway, and saving in the window reads
its lists first: when they are not the ones you started from, you choose which to keep.

### A connection from the internet

1. The browser opens `https://<name>.go.ence.do`, which leads to the gateway.
2. The gateway reads the server name from the TLS handshake, without decrypting, and opens a connection
   through the tunnel to the bridge's address.
3. The bridge takes it in its own network stack and opens a connection to the PPA on the USB network. Bytes are
   copied both ways, unchanged.
4. The PPA completes the TLS handshake with its own certificate.

## Configuration file

| System | Location |
|---|---|
| macOS, Linux | `~/.config/encedo-bridge/bridge.json` (`$XDG_CONFIG_HOME` is followed) |
| Windows | `%AppData%\com.encedo.bridge\bridge.json` |

The setup writes the file; there is normally no reason to edit it. Before the setup there is no file. The window
and the command line share it, and `-config <file>` names another one.

```json
{
  "name": "myppa.go.ence.do",
  "public_key": "rT0m…Wk8=",
  "module": {
    "url": "https://myppa.ence.do",
    "device": "9b1f…e07c",
    "kid": "51ac…d3f2",
    "enc": "kq3V…9A==",
    "ct": "Zp7e…Q0=="
  },
  "address": "10.255.0.17",
  "gateway_public_key": "aMWp…UEU=",
  "gateway_endpoint": "wg2.ence.do:51821",
  "gateway_address": "10.255.0.1",
  "target": "192.168.7.1"
}
```

| Field | What it is for | Where it comes from |
|---|---|---|
| `name` | the name the PPA answers at | the PPA's attestation |
| `public_key` | the bridge's WireGuard public key; the gateway knows the bridge by it | made at the setup |
| `module.url` | where the PPA answers on this computer | entered at the setup |
| `module.device` | which PPA this is: the fingerprint of the key it signs attestations with (40 hex digits; not its `eid`). Another PPA at the same address is refused | the PPA's attestation |
| `module.kid` | the key in the PPA that opens the bridge's key | the PPA |
| `module.ct` | the bridge's WireGuard private key, encrypted | the PPA, at the setup |
| `module.enc` | what the PPA needs, with the key `kid`, to work out the secret that decrypts `ct` (the HPKE encapsulated key, ML-KEM-768) | the PPA, at the setup |
| `address` | the bridge's address in the tunnel | the gateway, at the registration |
| `gateway_public_key`, `gateway_endpoint` | the gateway's WireGuard key and its `host:port` | the gateway, at the registration |
| `gateway_address` | the gateway's address in the tunnel, the only one let in | the gateway, at the registration |
| `target` | the PPA's IP address on the USB network | DNS, at the setup |
| `access` | a copy of [who can reach the PPA](#who-can-reach-the-ppa), and when it was read (`as_of`); written once it has been looked at. Changing it here changes nothing at the gateway | the gateway |

These are written only when they differ from the default:

| Field | Default | What it is for |
|---|---|---|
| `gateway_api` | `https://wg2.ence.do:8080` | where the bridge registers; the only address built into the program |
| `ports` | `[443]` | the TCP ports passed on; `[80, 443]` adds plain HTTP |
| `keepalive` | `25` | seconds between keepalives, which hold the router's NAT mapping open; `0` turns them off |
| `module.insecure_tls` | `false` | does not verify the PPA's certificate on the USB network; for a test module only |

The file holds no usable secret: without the PPA and a login to it, the sealed key does not open. `name` and
`module.device` are bound to the sealed key, so a file in which one of them was changed does not open either. An unknown field is an error, so a
version before 0.10.0 does not take a file with `access`.
Files made before 0.9.0 also have an `id`; they keep working, and it has to stay in them.

### A configuration written by hand

A bridge can also run with its key in the file, for a gateway that is set up by hand. `encedo-bridge genkey`
makes the key pair, and [bridge.example.json](bridge.example.json) shows the fields: `private_key` instead of
`public_key` and `module`. Such a bridge needs no login and comes back by itself when the PPA returns, but
**anyone who can read the file has the bridge's key**.

## Security

- **The bridge's key** is sealed with HPKE (ML-KEM-768) to a key made in the PPA. It is in the clear only in
  memory, while the bridge is connected.
- **Logins** are asked for one purpose at a time: to make a key, to use that one key, or to delete it. The password
  is not stored. A login is kept in memory only, until the bridge is connected or, while it is, until the Access
  page is closed.
- **The gateway** passes HTTPS on without decrypting it; the TLS key is in the PPA. It is also the only place
  that sees a visitor's IP address: to the bridge every connection comes from the gateway.
- **The tunnel** lets in one address, the gateway's, and only on the ports passed on. Nothing else on the
  computer or its network can be reached through it.
- **Being online** exposes the PPA's own login to the internet. Use a strong password, and disconnect when
  you do not need the access.

Please report a vulnerability privately: [SECURITY.md](SECURITY.md) says how.

## Building

Go as named in [go.mod](go.mod). The command line needs nothing else:

```
CGO_ENABLED=0 go build -o dist/encedo-bridge .
```

The window needs a C compiler and, on Linux, the OpenGL, X11 and Wayland headers, and is built on the system
it is for:

```
packaging/build.sh        # both programs into dist/bin/
gui/macos/build.sh        # on a Mac: the app and the disk image
```

Tests, packages and releases are described in [docs/DEVELOPMENT.md](docs/DEVELOPMENT.md); contributors, and the
AI agents that work with them, start with [CLAUDE.md](CLAUDE.md).

## Licence

[MIT](LICENSE), © 2026 Krzysztof Rutecki. Published by [RKV sp. z o.o.](https://rkv.pl)

### Acknowledgements

The tunnel is [wireguard-go](https://git.zx2c4.com/wireguard-go/about/), the WireGuard implementation in Go by
WireGuard LLC (MIT), with the user-space network stack of [gVisor](https://gvisor.dev) (Apache 2.0). The window
is made with [Fyne](https://fyne.io) (BSD 3-Clause). The licences of everything the programs are built from are in
[THIRD_PARTY_LICENSES.txt](THIRD_PARTY_LICENSES.txt).

WireGuard is a registered trademark of Jason A. Donenfeld. Encedo Bridge is an independent project: it is not
affiliated with, sponsored or endorsed by the WireGuard project.
