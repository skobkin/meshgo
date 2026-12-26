# MeshGo

[![build status](https://ci.skobk.in/api/badges/5/status.svg?events=push%2Ctag)](https://ci.skobk.in/repos/5)
[![latest release](https://git.skobk.in/skobkin/meshgo/badges/release.svg)](https://git.skobk.in/skobkin/meshgo/releases)

![logo](docs/logo_text.svg)

MeshGo is a desktop client for Meshtastic networks.

It focuses on a practical GUI for connecting to nodes, browsing network data, and interacting with messages.

[![Download latest release](docs/button_download.svg)](https://git.skobk.in/skobkin/meshgo/releases)

Check [Releases](https://git.skobk.in/skobkin/meshgo/releases) section for latest downloads available.

Linux builds support both X11 and Wayland. `libwayland-client` is required to start, even on X11. Wayland sessions
also use `libwayland-cursor`, `libwayland-egl` and `libxkbcommon`. Desktop distributions normally include all of them.

> [!NOTE]
> Releases are hosted on my private [Forgejo](https://en.wikipedia.org/wiki/Forgejo) instance,
> Github is used only to mirror the source code for better availability.

## Bluetooth

Bluetooth works on Linux only and needs BlueZ, which desktop distributions normally include.

1. Turn on Bluetooth on the node and in the system. Disconnect the node from the phone, as it accepts one connection.
2. In **App** > **Connection** set **Transport** to **Bluetooth LE**, press **Choose node...** and pick the node.
3. Press **Save**. If the node uses a PIN, MeshGo asks for it once.

Do not pair a node that uses a PIN in the system settings: such a pairing may skip the PIN, and the node then refuses
to work. If MeshGo finds one, it offers to forget it and to pair again.

## Updates

Release builds check [Releases](https://git.skobk.in/skobkin/meshgo/releases) for a new version at start and every
12 hours. When there is one, a button appears in the sidebar, with the version in its tooltip, and opens a dialog with
the release notes.

**Update** in that dialog downloads the archive for your platform, verifies it against the release's `checksums.txt`
(SHA-256) and replaces the program file. **Restart** then starts the new version. Nothing is installed unless you ask.

- The program's directory must be writable by your user, otherwise **Update** is disabled.
- The previous version is kept next to the program as `<program>.go4updates.old` until the next successful start.
- Version 0.22.1 and older cannot update themselves. Install the newer release by hand once.

Packagers: build with `-tags no_selfupdate` to remove the self-update code; the dialog still shows new versions
(set `internal/app.Version` through `-ldflags -X`, as `.goreleaser.yml` does, because `dev` builds do not check).

## Screenshots

![chat view](docs/screenshot_chat.webp)

<details>
<summary>Chat view</summary>

![hop tooltip](docs/screenshot_chat_hop_tooltip.webp)

![delivery indicator](docs/screenshot_chat_delivery_indicator.webp)

</details>

<details>
<summary>Node list</summary>

![nodes view](docs/screenshot_nodes.webp)

![node overview](docs/screenshot_node_overview.webp)

![nodes traceroute](docs/screenshot_traceroute.webp)

</details>
<details>
<summary>Map view</summary>

![map view](docs/screenshot_map.webp)

![map tile loading status](docs/screenshot_map_loading_indicator.webp)

</details>
<details>
<summary>Node settings</summary>

![node user settings](docs/screenshot_node_settings_device.webp)

![channel settings](docs/screenshot_node_settings_channels.webp)

![channel settings](docs/screenshot_node_settings_channels_edit.webp)

</details>
<details>
<summary>App settings</summary>

![app settings](docs/screenshot_app_settings.webp)

</details>
<details>
<summary>Update dialog</summary>

![update dialog](docs/screenshot_update_dialog.webp)

</details>

## License

MeshGo's original source code is licensed under MIT unless otherwise noted.

The generated Meshtastic protobuf bindings in `internal/radio/meshtasticpb/`
are generated from Meshtastic protobuf schemas from
[`meshtastic/protobufs`](https://github.com/meshtastic/protobufs), which
are licensed under GPL-3.0. These generated files are kept separate from
MeshGo's original code. See [`THIRD_PARTY_NOTICES.md`](THIRD_PARTY_NOTICES.md)
for details and the upstream license reference.
