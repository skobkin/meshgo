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

## Experimental features

A 🛠️ next to a setting or a button marks a feature which is experimental: it may not work as expected. Hover the mark,
or reach it with Tab, to read about it.

Please report problems with a debug log. In **App** > **Maintenance** set **Log Level** to **debug**, turn on
**Log to file**, press **Save** and repeat what failed. The log is `app.log` in the `meshgo` folder of
the system's configuration directory. To report, open the **Source** link in **App** > **About**.

The log can hold personal data, such as the Bluetooth address of your node, so check it before you post it.

## Wi-Fi

In **App** > **Connection** set **Transport** to **IP** and press **Find...** next to **IP Host** to search the local network for nodes.

A firewall on the computer can hide the nodes' replies, which come to a random UDP port. Then enter the address by hand or allow the replies.

## Bluetooth

MeshGo supports Bluetooth on Linux and Windows. Linux needs BlueZ, which desktop distributions normally include.
Bluetooth on Windows hasn't been tested with real hardware yet. macOS is not supported yet.
Bluetooth on Windows needs Windows 10 version 1709 (build 16299) or later.

1. Turn on Bluetooth on the node and in the system. Disconnect the node from the phone, as it accepts one connection.
2. In **App** > **Connection** set **Transport** to **Bluetooth LE**, press **Choose node...** and pick the node.
3. Press **Save**. If the node uses a PIN, MeshGo asks for it once. You don't need to pair it in the system settings.

If the node was reset and the old pairing no longer works, MeshGo offers **Forget and pair again**. On Windows, if the
node still doesn't connect, remove it in the Windows Bluetooth settings.

On Linux, do not pair a node that uses a PIN in the system settings: such a pairing may skip the PIN, and the node then
refuses to work. If MeshGo finds one, it offers to forget it and to pair again.

## MQTT proxy

A node without its own network can use MQTT through MeshGo. It works while MeshGo is running and connected to that node.

1. In **Node** > **Module configuration** > **MQTT** turn on **MQTT enabled** and **Proxy to client enabled**.
2. In **Node** > **Radio configuration** > **Channels** turn on **Uplink** (mesh to MQTT) and **Downlink** (MQTT to mesh)
   for the channels you want to share.

The state of the connection is shown in **App** > **MQTT**. To keep MeshGo from relaying, turn off
**Allow proxying MQTT for the node** there.

Private brokers work with and without TLS. MeshGo checks the broker's certificate, so this computer has to trust a
self-signed one. The public server `mqtt.meshtastic.org` is always used with TLS.

Downlink from a busy public topic can overload a node and its mesh.

## Map layers

The **Layers** button on the map switches three things, and MeshGo remembers what you picked.

**Connections** are lines between nodes which heard each other over the radio: **Off**, the **Selected node** (if none
is selected, the one under the pointer) or **All** (the newest 500). The color and width show the weaker of the known
signals, as the legend explains. A line stays for 72 hours after it was last heard of.

- MeshGo learns them from what your node hears directly, from traceroutes and from neighbor reports.
- Neighbor reports of other nodes arrive only if the **Neighbor Info** module of your own node is on, in **Node** >
  **Module configuration**.
- Hops over MQTT or the local network are left out where MeshGo can tell. It can't always: an earlier hop over the local
  network, or a traceroute request which crossed MQTT and was answered purely by radio, can add a line which isn't a
  radio link.

**Waypoints** shows the places which were shared in the mesh. Right-click the map to add one and send it to a channel.
Click a waypoint to change or delete it. One which its author has locked can only be removed from your own map.

**Packet activity** blinks a node when a packet from it arrives and shows an envelope for a message. A dashed line shows
which gateway a packet came through. Only MeshGo as the [MQTT proxy](#mqtt-proxy) learns this: the node doesn't keep it.

## Application icon

Choose the icon in **App** > **General**. On Windows, notifications keep the previous icon until MeshGo restarts.

## Linux menu entry

A release build started from `~/app`, `~/apps`, `~/Applications`, `~/opt`, `~/.local/opt`, `~/bin` or `~/.local/bin`
(subfolders included) adds itself to the application menu. It writes two files below `$XDG_DATA_HOME`, which is
`~/.local/share` by default:

- `applications/meshgo.desktop`
- `icons/hicolor/scalable/apps/meshgo.svg`, with the icon chosen in **App** > **General**

No files are written by development and `no_selfupdate` builds, under Flatpak, Snap, AppImage or root, from download,
cache, temporary and build folders, or when a system package already has a `meshgo.desktop`.

- To remove the entry, delete both files. MeshGo doesn't do it when you delete the program, so do it then, and also
  before switching to a distribution package: the files would hide its entry.
- As long as you use such a build, the files come back at its next start. To keep it out of the menu, add `Hidden=true`
  to the entry instead: MeshGo leaves an edited entry and its icon alone.
- With several copies, the entry belongs to the one which created it, for as long as that program exists. An icon
  chosen in another copy shows in the menu when the menu's own copy starts next.
- The desktop may show a new icon late; KDE is told about it at once.
- On Wayland, windows get their icon from this entry, not from the program.

Packagers: see [`packaging/linux`](packaging/linux) for a sample desktop entry and icon.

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

The map moves and zooms smoothly. Pin colors show how long ago a node was heard. Click a pin to see the node and message
it. The picture also has connections, waypoints and packet activity, see [Map layers](#map-layers).

![map view](docs/screenshot_map.webp)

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

MeshGo's original source code is licensed under MIT (see [`LICENSE`](LICENSE))
unless otherwise noted.

The release binaries as a whole are distributed under GPL-3.0 (see
[`LICENSES/GPL-3.0.txt`](LICENSES/GPL-3.0.txt)), because they include the
generated Meshtastic protobuf bindings in `internal/radio/meshtasticpb/`. These
are generated from the schemas of
[`meshtastic/protobufs`](https://github.com/meshtastic/protobufs), which are
licensed under GPL-3.0, and are kept separate from MeshGo's original code.

The corresponding source of a release binary is
[this repository](https://git.skobk.in/skobkin/meshgo) at the release's tag.
See [`THIRD_PARTY_NOTICES.md`](THIRD_PARTY_NOTICES.md) for details and the
upstream license reference.
