# Encedo Bridge: notes for developers

Makes an Encedo PPA that is plugged into an always-on computer reachable from the internet, the way an
EPA is.

```
browser ── https://<name>.go.ence.do ──> gateway (wg2.ence.do) ══ WireGuard ══> encedo-bridge ── USB network ──> PPA
```

The bridge keeps a WireGuard tunnel to the gateway and passes the TCP connections that arrive through
it (ports 80 and 443) on to the PPA at its USB network address. TLS ends in the PPA, so the gateway and
the bridge see ciphertext only.

WireGuard runs in user space (wireguard-go with its built-in network stack): no driver, no network
interface, no administrator rights. Stop the program and the PPA is off the internet.

## Status

Proof of concept, checked end to end on 2026-12-20: a PPA with firmware 1.4.0 and bridge mode on answered
from the internet at its `<name>.go.ence.do` through the gateway and this program, and stopped answering
when the bridge was stopped.

The gateway side is still set up by hand (the public key goes to the gateway, which assigns the tunnel
address). Registration with the module's attestation and a key that only the PPA can unlock come later.

## Two programs, one bridge

| | For | Needs |
|---|---|---|
| `encedo-bridge-gui` (in `gui/`) | a desktop: a window and a tray icon with Connect / Disconnect | a display |
| `encedo-bridge` | a computer without a desktop (a server, a small router) | nothing; no cgo |

Both hold the bridge themselves (package `bridge`): one program, one process. Quit or Disconnect and the
PPA is off the internet.

## The window

```
encedo-bridge-gui [-config file] [-connect] [-theme auto|dark|light] [-version]
```

- The first start makes a key and a configuration (in the user's configuration directory, readable by its
  owner only) and says what is missing: Settings shows the public key for the gateway and takes the tunnel
  address the gateway assigns, and the name the PPA answers at.
- Connect starts the bridge, Disconnect stops it. The window shows the state (connected, waiting for the
  PPA, disconnected), the connections passed on and a log.
- Closing the window keeps the bridge working in the tray where the desktop has one; Quit in the tray menu
  ends it. On a desktop without a tray, closing the window ends the program (it asks first while the bridge
  works).
- A second start shows the window that is already there. `-connect` connects at start.

The look (palette, one window per user, the tray check on Linux) comes from encedo-wg-hsm.

## The command-line program

```
encedo-bridge genkey                    # a key pair; the public key goes to the gateway
encedo-bridge run -config bridge.json   # runs until interrupted (Ctrl+C)
```

## Configuration

`bridge.json` (see `bridge.example.json`):

| Field | Meaning |
|---|---|
| `name` | the name the PPA answers at through the bridge; shown in the window only (optional) |
| `private_key` | this bridge's WireGuard key (base64) |
| `address` | this bridge's address in the tunnel, given by the gateway |
| `gateway_public_key`, `gateway_endpoint` | the gateway's key and `host:port` (UDP) |
| `gateway_address` | the gateway's address in the tunnel; nothing else is let in (default `10.255.0.1`) |
| `keepalive` | seconds between keepalives, keeps the NAT mapping open (default 25) |
| `target` | the PPA's address on its USB network (default `192.168.7.1`) |
| `ports` | TCP ports passed on (default 80 and 443) |

The file holds the private key: keep it readable by its owner only.

## Behaviour

- Every 5 seconds the bridge checks that the PPA takes a TCP connection (port 443 when it is passed on).
- The tunnel is up only while the PPA answers. Unplug the PPA and the tunnel goes down; plug it back and
  it comes up again by itself.
- The gateway's name is looked up each time the tunnel comes up.

## Build and test

```
go test ./...                                   # the bridge: a real tunnel between a stand-in gateway and PPA
CGO_ENABLED=0 go build -o dist/encedo-bridge .  # command line; cross-builds with GOOS / GOARCH

cd gui
go test .                                       # the window against a running bridge
go build -o ../dist/encedo-bridge-gui .         # needs a C compiler and, on Linux, the OpenGL / X11 headers
```

On Windows add `-ldflags -H=windowsgui` to the window's build, so that no console opens behind it. The
window is built on the system it is for (cgo); `.github/workflows/build.yml` does that for each one.

`BRIDGE_SNAPSHOTS=<dir> go test .` in `gui/` also writes pictures of the window in each state.
