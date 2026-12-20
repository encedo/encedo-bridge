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

**With a window** (`encedo-bridge-gui`): start it, open **Settings**, give the public key shown there to
the gateway, enter the tunnel address the gateway assigns, and press **Connect**. The program stays in
the tray; **Disconnect** or **Quit** takes the PPA off the internet.

**Without a desktop** (`encedo-bridge`, for a server or a small router):

```
encedo-bridge genkey                    # a key pair; the public key goes to the gateway
encedo-bridge run -config bridge.json   # runs until interrupted
```

`bridge.example.json` shows the configuration file. It holds the private key: keep it readable by its
owner only.

While it runs, the bridge checks every 5 seconds that the PPA answers. Unplug the PPA and the tunnel
goes down; plug it back and it comes up again by itself.

## Status

Early. It works end to end, but the gateway side is still set up by hand. Next: registration with the
module's attestation, and a bridge key that only the PPA can unlock.

## Build

```
go test ./... && CGO_ENABLED=0 go build -o dist/encedo-bridge .   # command line, any GOOS / GOARCH
cd gui && go test . && go build -o ../dist/encedo-bridge-gui .    # the window
```

The window needs a C compiler and, on Linux, the OpenGL and X11 headers; it is built on the system it is
for. On Windows add `-ldflags -H=windowsgui`. More for developers: [docs/DEVELOPMENT.md](docs/DEVELOPMENT.md).
