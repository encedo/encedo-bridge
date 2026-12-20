# Encedo Bridge

Reach the Encedo PPA you left plugged in at home from anywhere on the internet.

```
browser ── https://<name>.go.ence.do ──> Encedo gateway ══ WireGuard ══> Encedo Bridge ── USB ──> PPA
```

The bridge runs on the computer the PPA is plugged into. It keeps a WireGuard tunnel to the Encedo
gateway and passes the connections that arrive through it on to the PPA. TLS ends in the PPA, so the
gateway and the bridge see ciphertext only. Stop the bridge and the PPA is off the internet.

WireGuard runs inside the program: no driver, no network interface, no administrator rights.

## What you need

- A PPA with firmware 1.4.0 or later, personalised with a name of your own under `ence.do` and
  **Bridge mode** on. Its certificate then also covers `<name>.go.ence.do`.
- A computer that stays on, with the PPA plugged in.

## Use

**With a window** (`encedo-bridge-gui`): start it and open **Settings**.

1. Enter the PPA's own address (`https://<name>.ence.do`) and press **Protect the key with the PPA**.
   You log in to the PPA once; the bridge's key is then stored sealed to that module.
2. The bridge registers itself at the gateway with the module's attestation and gets its tunnel address.
3. Press **Connect** and log in to the PPA. The program stays in the tray; **Disconnect** or **Quit**
   takes the PPA off the internet.

**Without a desktop** (`encedo-bridge`, for a server or a small router):

```
encedo-bridge setup -module https://<name>.ence.do   # binds the bridge to the PPA and registers it at the gateway
encedo-bridge run                                     # asks for the PPA's password, runs until interrupted
```

## How the key is kept

The bridge's WireGuard key is not on the disk in the clear. It is sealed (HPKE, ML-KEM-768) to a key
that is made in the PPA and never leaves it, together with the bridge's identifier, its name and the
module's identity. So the configuration file works only with that PPA, for that name, after a login to
the module; change any of them and the key does not open.

While it runs, the bridge reads the module's status every 5 seconds. If the PPA is unplugged or
restarts, the bridge stops and forgets the key; plug it back and log in again.

A configuration written by hand with the key in the file (`encedo-bridge genkey`,
`bridge.example.json`) still works: it needs no login and comes back by itself when the PPA returns,
but anyone who can read the file has the bridge's key.

## Registration

The gateway takes a bridge on the word of the module, not of the computer: the module signs an
attestation that says it is a genuine PPA, what its name is, that bridge mode is on, which certificate
it serves, and which WireGuard key its logged-in owner asked to register - in answer to a one-time
challenge bound to that key, so the attestation cannot be prepared in advance or used twice. The
challenge comes from attest.encedo.com, which then also checks that the module holds the key that
seals the bridge's key; when that service gives none, the gateway makes its own. The gateway opens a
tunnel address for that key, and turns the name on once it has seen that certificate through the tunnel
- about a minute after the first Connect. A bridge that is not used for 90 days is forgotten; register
again with `encedo-bridge register`.

## Status

Early. Next: login with the phone.

## Build

```
go test ./... && CGO_ENABLED=0 go build -o dist/encedo-bridge .   # command line, any GOOS / GOARCH
cd gui && go test . && go build -o ../dist/encedo-bridge-gui .    # the window
```

The window needs a C compiler and, on Linux, the OpenGL and X11 headers; it is built on the system it is
for. On Windows add `-ldflags -H=windowsgui`. More for developers: [docs/DEVELOPMENT.md](docs/DEVELOPMENT.md).
