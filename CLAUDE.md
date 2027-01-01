# Working on Encedo Bridge

For contributors and AI agents. What the program does, its architecture, its flows and its configuration file are
in [README.md](README.md); the window, tests, packages and releases in
[docs/DEVELOPMENT.md](docs/DEVELOPMENT.md). Read the README's *Architecture* and *Flows* first.

## Commands

```
go vet ./... && go test ./...                     # core and command line
cd gui && go vet . && go test .                   # the window (cgo; its own Go module)
cd gui && BRIDGE_SNAPSHOTS=<dir> go test .        # also writes a picture of every page
go run . help                                     # the command line
cd gui && README_SHOTS=../docs/screenshots go test -run TestReadmeShots .   # the README's pictures
cd gui && go run . -config <scratch file>         # the window, away from the real configuration
packaging/build.sh                                # both programs for this system
gui/macos/build.sh                                # the Mac app and disk image
packaging/licences.sh                             # THIRD_PARTY_LICENSES.txt, after a change of dependencies
```

The root and `gui/` are separate modules: run the tests in both.

## Where things are

| Path | |
|---|---|
| `bridge/bridge.go` | `Config` (the file, its defaults, `Validate`, `Save`), `ConfigPath`, `Run` (tunnel and forwarding) |
| `ppa/ppa.go` | `Setup`, `Register`, `Unlock`, `Probe`, `DeleteBridgeKey`; the PPA through `hem-sdk-go` |
| `ppa/access.go` | who can reach the PPA: the gateway's lists and their copy in the configuration |
| `ppa/ppatest/` | a stand-in PPA and the gateway's lists for the tests of both programs |
| `main.go`, `login.go` | the command line and its logins |
| `gui/main.go` | the window's state and actions; `gui/pages.go` the pages; `gui/access.go` the Access page; `gui/login.go` the dialogs |
| `version/` | the version; the newest one on GitHub (`latest.go`), shown by `gui/update.go` |

A change of behaviour belongs in `bridge/` or `ppa/`, so that both programs get it.

## Rules that must hold

1. **The private key is never on the disk in the clear** for a bridge bound to a PPA. `Save` drops it; it lives in
   memory from `Unlock` until the bridge stops. Never log it, or a password or token.
2. **The sealed key's binding is a format.** `Config.Binding`, `KeyInfo` and `KeyDescr` decide whether existing
   files open. Changing any of them breaks every bridge that is set up.
3. **A bridge does not outlive its PPA.** Unplugged or restarted, it ends and asks for a new login.
4. **One address is built in**, `bridge.DefaultGatewayAPI`. Everything else is entered, looked up, or comes from
   the attestation or the registration's answer. Do not add another constant. The project's page on GitHub
   (`version.Project`) is for links and, only when the person turned it on or asked, for the newest version.
5. **The configuration file says what is this bridge's own.** Defaults are not written, and there is no file before
   the setup. Files that exist have to keep working.
6. **The gateway is not trusted with content.** The bridge copies bytes and never ends TLS.
7. **A key in the PPA is deleted only after a clear yes.** It may belong to a bridge on another computer.
8. **The command line stays free of cgo** and builds for every system from any other.

## Conventions

- Keep it simple: the smallest change that does it, no option without a need. Few dependencies.
- Comments say why, in plain English. Everything in the repository is in English.
- Messages to the user are in words, without error codes; the log has the error itself.
- A paired phone is always offered before the password.
- Every fix and feature comes with a test. Tests do not need a PPA, a gateway or the internet.
- The window is changed on Fyne's own goroutine only (`fyne.Do`). Look at the snapshots after a visual change.
- Documentation changes with the code: README for users, `docs/DEVELOPMENT.md` for developers.

## Take care

- **Tests on a real PPA** change it: a setup makes a key, a registration replaces the bridge the gateway knows.
  Ask the PPA's owner first, and use `-config` with a scratch file.
- **The repository is public.** No real configuration files, device identities, names of private modules, passwords
  or tokens in commits, tests or issues.
- **Windows:** the tunnel uses WireGuard's portable UDP layer on purpose (`conn.NewStdNetBind`); the default one
  did not bring the tunnel back after it had been taken down.
- **CI is the only check on Windows and Linux** for a change made on a Mac. Wait for it.
