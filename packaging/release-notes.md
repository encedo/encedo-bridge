**Reach the Encedo PPA you left plugged in at home from anywhere on the internet.**

This is the first stable release. Install it on the computer the PPA is plugged into, press **Set up...**, log in, and the PPA answers at `https://<name>.go.ence.do`. There is nothing to configure on your network, and the traffic is encrypted all the way to the PPA.

### Which file do I need?

| System | File |
|---|---|
| macOS 12 or later, Apple silicon | `encedo-bridge-1.0.0-macos-arm64.dmg` |
| Windows, most computers | `encedo-bridge-1.0.0-windows-amd64-setup.exe` |
| Windows on ARM | `encedo-bridge-1.0.0-windows-arm64-setup.exe` |
| Debian, Ubuntu | `encedo-bridge-1.0.0-linux-<amd64 or arm64>.deb` |
| Fedora and relatives | `encedo-bridge-1.0.0-linux-<amd64 or arm64>.rpm` |
| Command line only | `encedo-bridge-cli-1.0.0-...` |

You need an Encedo PPA with firmware 1.4.0 or later and **Bridge mode** on.

### New since 0.12.1

- A simpler icon. On Windows and Linux the tray icon is now struck through while the PPA is offline, as it already was on macOS.

**Updating:** install over the old version. Your configuration stays.

The Windows and macOS packages are signed. For Linux, compare the file with `SHA256SUMS`.

[Getting started](https://github.com/encedo/encedo-bridge#getting-started) · [Security](https://github.com/encedo/encedo-bridge/blob/main/SECURITY.md)
