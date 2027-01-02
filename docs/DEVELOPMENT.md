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
- **Settings**: the PPA, the appearance, forwarding of plain HTTP (off by default), start at login (macOS: a
  LaunchAgent with `-background`), new versions (off by default); then *Set up again...*, *Access...*,
  *Advanced...* (the configuration, read-only, and *Erase...*: the key deleted from the PPA, then the program as
  new) and *Show log*.
- **Access** (`gui/access.go`): everyone or only the listed addresses, and the blocked ones. It opens with the copy in
  the configuration; the first time, and with *Reload*, it asks the gateway. *Save* reads the gateway's lists, and
  offers *Load theirs* or *Save mine* when they changed meanwhile. The login is kept while the page is open.
- **Logging in** (`gui/login.go`): a paired phone is asked, in a modal with the time left, *Use password* and
  *Cancel*; without one the password, in a modal.
- **New versions** (`gui/update.go`, `version/latest.go`): when turned on, 10 seconds after the start and then once a
  day, a `HEAD` of the project's `releases/latest` on GitHub, whose redirect names the newest published release; drafts
  and pre-releases do not count. A newer one is said at the tray icon every day until it is installed, and is a link on
  Status and in About. The setting is the window's own, not in the configuration file. Only a number `x.y.z` is taken:
  it goes into a notification, which on Windows is a PowerShell script.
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
[ci.yml](../.github/workflows/ci.yml), no display.

## Packages

| Script | Runs on | Makes |
|---|---|---|
| `packaging/build.sh` | the system it builds for | both programs in `dist/bin/<os>-<arch>/` |
| `gui/macos/build.sh` | macOS, Apple silicon | the same, `dist/Encedo Bridge.app` and the `.dmg` |
| `packaging/package.sh <os-arch>...` | Linux or macOS (Windows for its own) | `.deb`, `.rpm`, Windows `setup.exe` (needs `makensis`), command-line archives |
| `packaging/licences.sh` | any | `THIRD_PARTY_LICENSES.txt`; run it after a change of dependencies |

All packages end up in `dist/packages/`. The [CI workflow](../.github/workflows/ci.yml) does this on every push
and every pull request: tests and builds on all five targets, makes the packages, installs each on its system, asks
for the version and uninstalls it. The run keeps them for 30 days, each name followed by `-<version>-<commit>`:
`encedo-bridge-gui`, `encedo-bridge-cli`, and `encedo-bridge-programs`, which a release signs.

The disk image's window is made by hand once and copied by `gui/macos/dmg.sh`: `dmg-background.svg` is the picture
(rendered at 660x430 and 1320x860, joined by `tiffutil -cathidpicheck` into `dmg-background.tiff`), and
`dmg-layout.py` writes the icons' places into `dmg-layout.DS_Store`.

The services (`packaging/linux/encedo-bridge.service`, `packaging/macos/com.encedo.bridge.cli.plist`) run
`encedo-bridge run` for one person. No package turns them on, and they do not restart by themselves, because each
start asks for a login.

Linux programs are built on Ubuntu 22.04, so they need glibc 2.35 or later.

## Releases

A tag builds nothing. The [Release workflow](../.github/workflows/release.yml) takes the packages CI made of the same
commit, signs them and puts them in a draft: what goes out is what was tested.

1. Set the version in `version/version.go` and write [release-notes.md](../packaging/release-notes.md), which becomes
   the text of the release; a test fails while its file names carry another version. Push both to `main` and wait for
   a green CI.
2. Tag that commit `v<version>` and push the tag. The run stops at once when the tag does not name the version, or
   when CI has no green run of the commit: wait for CI, then run it again. After 30 days CI's packages are gone; run
   CI for the commit again first.
3. Approve the signing when the run waits for it, for Windows and for macOS. The twelve packages and `SHA256SUMS` are
   then put into a **draft** release.
4. Try the packages from the draft, then publish it. CI installed them before they were signed; the signing checks
   the signatures and that the programs start.

### Signing

To try it without a release: **Actions > Release > Run workflow**. It signs the packages of the branch's last commit
and keeps them as artifacts. Each system is signed only when its first variable below is set; otherwise its packages
go out as built. A signing that fails stops the run, so nothing unsigned goes out by mistake. The setup is that of
hem-ssh-agent; in Azure the bridge has an application of its own, on the same signing account.

In the repository's settings on GitHub, an **environment** named `release` with a required reviewer, and the values
below. The variables belong to the repository or the organisation, not to the environment: they decide whether the
job starts at all. The secrets can be in either.

| | Windows: Azure Artifact Signing | macOS: Developer ID, notarised |
|---|---|---|
| Variables | `AZURE_CLIENT_ID`, `AZURE_TENANT_ID`, `AZURE_SUBSCRIPTION_ID`, `TRUSTED_SIGNING_ENDPOINT`, `TRUSTED_SIGNING_ACCOUNT`, `TRUSTED_SIGNING_PROFILE` | `APPLE_SIGNING_IDENTITY` (`Developer ID Application: <company> (<team>)`), `APPLE_API_KEY` (the App Store Connect key's id), `APPLE_API_ISSUER` |
| Secrets | none | `APPLE_CERTIFICATE` (the `.p12`, base64 on one line), `APPLE_CERTIFICATE_PASSWORD`, `APPLE_API_KEY_P8` (the text of the `.p8`) |
| Elsewhere | in Azure, on the application that signs: a federated credential with the subject `repo:encedo@7176084/encedo-bridge@1504549606:environment:release`; the numbers are GitHub's ids of the owner and the repository, and without them Azure refuses the job (AADSTS700213) | |

Signed are the programs, the Windows installers and the macOS disk image; not the Windows uninstaller, which the
installer writes on the person's computer, nor the Linux packages.
