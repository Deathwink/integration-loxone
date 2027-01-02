![Remote Two and 3](https://img.shields.io/badge/Remote-Two%20%7C%203-blue) ![Loxone Miniserver](https://img.shields.io/badge/Loxone-Miniserver-69B329) ![Control over local LAN](https://img.shields.io/badge/Control-Local%20LAN-success) [![Latest release](https://img.shields.io/github/v/release/Deathwink/integration-loxone)](https://github.com/Deathwink/integration-loxone/releases/latest) [![Total downloads](https://img.shields.io/github/downloads/Deathwink/integration-loxone/total)](https://github.com/Deathwink/integration-loxone/releases) [![Buy Me a Coffee](https://img.shields.io/badge/Buy_Me_a_Coffee-FFDD00?logo=buymeacoffee&logoColor=white&labelColor=grey)](https://buymeacoffee.com/deathwink) [![PayPal](https://img.shields.io/badge/PayPal-003087?logo=paypal&logoColor=white&labelColor=grey)](https://www.paypal.com/paypalme/enricomazzoli)

# Loxone for Remote 2/3

Control your Loxone home from an Unfolded Circle Remote Two or Remote 3. The integration runs directly on the remote and connects to your Miniserver over the local network as a **Managed Tablet**. No Home Assistant instance, computer or additional server is required.

**[Download loxone.tar.gz](https://github.com/Deathwink/integration-loxone/releases/latest/download/loxone.tar.gz)** · [Installation](#installation) · [Release notes](https://github.com/Deathwink/integration-loxone/releases) · [Report an issue](https://github.com/Deathwink/integration-loxone/issues)

## What you can control

| Feature | On the remote |
| --- | --- |
| Lights and scenes | Switch or dim each circuit from one tile. Adjust color and white temperature on compatible lights. Pick a scene by name. |
| Blinds and shutters | Open, close, stop or set the position. |
| Climate | Read the room temperature, adjust the target and select automatic, heating or cooling mode where supported. |
| Audio | Control playback and volume by zone. Browse favorites, the queue, local music, Spotify, Radio, Loxone Radio and Soundsuit on compatible servers. |
| Intercom | Check the last ring or open a live MJPEG or JPEG preview. Dismiss a ring, mute the bell or send a saved reply on supported blocks. |
| Sensors | Check temperature, humidity, motion, presence, door and window states, battery levels and electrical measurements. |
| Switches and buttons | Toggle switches and trigger Loxone pushbuttons from a page or activity. |
| Integration status | Check the active Miniserver connection, TLS version and firmware. Compare driver versions and read release notes. |
| Energy | Follow live power flows, open nested meter groups and review production and grid imports. Add individual sensors to your pages. |

The driver discovers controls and subcontrols automatically, groups them by room and keeps the names you set in Loxone. It skips locked and secured controls. The tablet user’s permissions determine which rooms and blocks the Miniserver shares.

## Installation

You need a remote with **Install custom** in the Web Configurator, a Miniserver on the same trusted LAN and access to Loxone Config.

> [!IMPORTANT]
> This is an experimental integration. Loxone documents [Managed Tablets](https://www.loxone.com/enen/kb/managed-tablet/) for Android and iPadOS. Create a dedicated tablet for the remote. Reusing an existing tablet’s setup file can replace its pairing.

1. In **Loxone Config → Managed Tablets**, create a tablet for the remote. Give its user access to the rooms and controls you want.
2. Generate a one-time setup file and save the project to the Miniserver.
3. Download [loxone.tar.gz](https://github.com/Deathwink/integration-loxone/releases/latest/download/loxone.tar.gz). Leave the archive intact.
4. In the remote’s Web Configurator, open **Integrations → Add new → Install custom** and upload the archive.
5. Start Loxone setup. Open the setup file locally and paste **the entire JSON document** into the protected field. If you have a QR code, use a local scanner and paste the decoded JSON. Leave the optional Remote API key blank for the first connection.
6. Choose the [connection settings](#connection-settings) for your Miniserver, then complete setup.
7. Select your entities. Add **Integration status** to a profile page to check the active protocol. Try a light from the remote and the Loxone app to confirm that changes appear on both.

### Connection settings

In v0.3.2 and later, use the two checkboxes in the setup form as follows. You can leave a bare local IP in `localUrl`.

| Miniserver | Require HTTPS / WSS | Keep HTTP on trusted LAN | Expected connection |
| --- | --- | --- | --- |
| Gen 1 (HTTP only) | Off | Off | HTTP / WS |
| Gen 2 or Compact with a valid, trusted certificate | On | Off | HTTPS / WSS |
| Legacy HTTP setup where the HTTPS check reports an untrusted certificate | Off | On only if you accept unencrypted traffic | HTTP / WS if certificate verification fails |

**Gen 1** has [no HTTPS or WSS support](https://www.loxone.com/enen/wp-content/uploads/sites/3/2026/04/1700_Communicating-with-the-Miniserver.pdf#page=9). With both boxes off, the driver tries HTTPS first and automatically uses HTTP when the HTTPS endpoint is unreachable. Use HTTP only on a trusted LAN.

**Keep HTTP on trusted LAN** is an exception for certificate errors. Check the hostname, certificate and remote clock first. This option cannot override **Require HTTPS / WSS** or an explicit or previously saved `https://` address. See [Network and credentials](#network-and-credentials) for details.

### Updating

Choose **Update existing driver** and upload the latest package. Reopen entity selection to discover additional controls. Your saved pairing remains valid. If an imported entity still shows its old features, refresh its configuration before removing it from any activities.

### Check for updates on the remote

<p align="center">
  <img src="docs/screenshots/updates.png" width="31%" alt="Miniserver connected over HTTPS and WSS with TLS 1.3">
  <img src="docs/screenshots/status-http.png" width="31%" alt="Miniserver connected over HTTP and WS with TLS disabled">
  <img src="docs/screenshots/update-available.png" width="31%" alt="Available driver update with version comparison, installation instructions and release notes">
</p>

*Integration status at 420 × 720 with simulated data. From left to right, a secure connection, a connection without TLS and an available driver update.*

Add the **Integration status** Web View from **Loxone** to a profile page. If you already added **Software updates**, the same tile now includes connection details. Refresh its entity configuration if the old name is still visible.

**Check the Miniserver connection**

The top card refreshes every ten seconds while visible. It shows the active protocol, Managed Tablet authentication and Miniserver firmware when available. When disconnected, the card hides the previous session details.

- **HTTPS / WSS** shows the negotiated TLS version in green. With a Loxone CloudDNS certificate, you can leave the local IP in the setup file.
- **HTTP / WS** shows **TLS disabled** in orange. This is expected on Gen 1. To require encryption on a compatible Miniserver, enable **Require HTTPS / WSS** in [Connection settings](#connection-settings).

These details apply only to the Miniserver. Audio and camera streams use separate connections.

**Check the driver version**

1. Scroll to **Software updates** and compare **Installed** with **Latest release**. The timestamp shows the last successful GitHub check.
2. Tap **Check for updates** to refresh. **Up to date** means the versions match. **Ahead of latest release** means the installed build is newer than the published release.
3. When **Update available** appears, scroll down to read the release notes. [Download loxone.tar.gz](https://github.com/Deathwink/integration-loxone/releases/latest/download/loxone.tar.gz) and follow the [Web Configurator update steps](#updating).

**Version sensors**

You can also add these three sensors directly to a page without Web View.

| Sensor | What it shows |
| --- | --- |
| Installed version | The version running on the remote. Works offline. |
| Latest version | The latest stable release on GitHub. |
| Update available | **Yes** when the published version is newer, otherwise **No**. |

While the driver is connected and the remote subscribes to either online sensor or the Web View, it checks GitHub every 24 hours. Opening the page also checks if due. Failed checks retry after an hour. Repeated taps within ten seconds reuse the last check. If GitHub is unreachable, the online sensors become unavailable and the page marks any saved result as cached.

The check uses public HTTPS requests to `api.github.com` without a token or tablet credentials. Local home control works without internet access. Updates are installed manually through the [Web Configurator](#updating). The driver never downloads or installs a package automatically.

## Using the integration

### Energy dashboard

<p align="center">
  <img src="docs/screenshots/energy-flow.png" width="31%" alt="Live power flow between solar panels, home, battery and grid">
  <img src="docs/screenshots/power-charts.png" width="31%" alt="Daily solar production and household consumption by source">
  <img src="docs/screenshots/grid-storage.png" width="31%" alt="Grid import and export, battery charge, discharge and level">
</p>

<p align="center">
  <img src="docs/screenshots/energy-no-storage.png" width="31%" alt="Energy monitor without storage">
  <img src="docs/screenshots/energy-detail.png" width="31%" alt="House total and individual loads">
</p>

*Screenshots of the built-in dashboard at 420 × 720 with simulated meter readings.*

Open **Web View** on a remote with [Web View support](https://github.com/unfoldedcircle/core-api/blob/main/doc/entities/entity_webview.md) (firmware 2.14.0 or later). Add the monitor to a profile page for full-screen viewing or use it as an activity widget. Individual energy sensors also work without Web View.

- **Power** refreshes every three seconds while visible. The diagram follows the order, labels and nested groups in Loxone Config. The overview places up to six nodes clockwise around a hub. Larger configurations use a scrollable list. Tap a double ring to see the parent total and the readings underneath it. Tap the back arrow to return one level. In the diagram, a single ring links to the corresponding whole-system chart when available. A system without storage has no battery node. **Energy produced** and **Grid import** show today’s production and gross imports. They refresh every minute using accumulated meter statistics. A dash means no data is available.
- **Day, Week, Month and Year** show recorded energy. Use the arrows to change periods, tap the date to return to the current period and tap a chart heading to expand it.
- **History** shows whole-system readings by category and requires accessible Statistics V2 groups on the linked meters. Without them, the power view can still plot live samples while the page is open.

Metered parents include their children only once. Groups without a meter use the signed sum of available child readings when all children report. The dashboard hides the calculated **Other** row at every level. The parent total still includes unmetered consumption, so it may exceed the sum of the visible loads. The driver chooses local icons from meter metadata and names. The diagram uses the configuration read when the driver connects. Reconnect after saving structural changes in Loxone Config.

The driver recognizes `EFM`, `EnergyManager2` and `EnergyFlowMonitor`. If no monitor is visible, it tries to identify individual meters by name and type. The dashboard estimates the energy mix from simultaneous readings. Positive grid power means import. Positive battery power means discharge in the chart and charge in the native storage sensor.

### Audio and artwork

Open **Browse** on a compatible zone to select a favorite, queue item or local library track. The driver discovers the audio server and player ID from the Miniserver. It checks subscribed zones for track details and cover art every ten seconds while connected.

Audio browsing is experimental. The remote must be able to reach the audio server on the LAN, and the server must accept the requested HTTP operations. The driver sends no tablet credentials to the audio server. Without a linked server, favorites may still be available through the Miniserver.

In the native player, open **Browse**, select a folder and tap a playable item.

- Each **Spotify** account appears under its AudioServer display name, for example **Spotify - Youtube**. Select the account to open My playlists, Liked songs, Albums, Artists, Podcasts, Featured, New releases and Categories. Empty sections depend on your account and the server.
- **Loxone Radio** opens the station directory. If the server returns an empty list, the driver checks the first 100 room favorites for saved Loxone Radio stations. **Radio** opens the directories advertised by the server, including TuneIn where available, presets and custom streams.
- **Soundsuit** appears when configured and offers Stations and Schedules.

The default account for the zone appears first. Browse and playback use the account you select. Available sections, playlists and stations depend on the server. The driver uses the [AudioServer service folder protocol](https://github.com/sonn-audio/core/blob/b7e0e96/docs/loxone-client-map.md). No separate Sonn installation is required.

The [native search API](https://github.com/unfoldedcircle/core-api/blob/main/doc/entities/entity_media_player.md#media-searching) is available to API clients. The Remote player has no text search box yet. If you added the old Music search Web View, remove its tile and use the media player instead.

<img src="docs/screenshots/playback-guide.png" width="160" alt="Fallback artwork showing previous, play and next touch areas">

When artwork is missing, the playback guide marks the remote’s touch areas. Tap left for previous, center for play or pause and right for next. On zones with absolute volume feedback, unmute restores the volume saved during the current session.

### Intercom

<p align="center">
  <img src="docs/screenshots/intercom-ready.png" width="31%" alt="Front door ready with live view and mute controls">
  <img src="docs/screenshots/intercom.png" width="31%" alt="Incoming ring with dismiss button and saved replies">
  <img src="docs/screenshots/intercom-muted.png" width="31%" alt="Muted doorbell with the option to unmute">
</p>

*IntercomV2 at 420 × 720 with simulated Ready, Ringing and Muted states. Third-party SIP door stations show the controls exposed by their Loxone block.*

The driver looks for **Intercom** and **IntercomV2** blocks with a bell state in Loxone Config, including third-party SIP stations exposed through those blocks. Add the binary sensor to see ringing and the **Dismiss ring** button to silence the current ring. Dismissing a ring affects the Loxone block for everyone.

Add the **Intercom** Web View to see the status while the panel is open. If the Miniserver provides a bell timestamp and a recorded JPEG, the panel shows the most recent snapshot. Both the snapshot and live view fill the card width at the original aspect ratio. **Dismiss ring** appears only while ringing. The classic Intercom block does not expose a mute switch. On V2 blocks, use **Mute** to mute future rings until unmuted, or tap a saved reply while ringing to speak it through the intercom. These controls appear only when their states are available.

Tap **Live view** to request the local camera URL from the Miniserver. The driver reads multipart MJPEG at up to four frames per second or refreshes a JPEG about once per second. It stops when hidden or after two minutes. The last ring image remains separate. Live preview is experimental and requires an accessible LAN URL in the [Intercom video settings](https://www.loxone.com/enen/wp-content/uploads/sites/3/2026/04/1700_Structure-File.pdf#page=82). Some blocks, including IntercomV2, may omit this URL. Third-party SIP door stations can use HTTP Basic or Digest authentication. Configure the local JPEG or MJPEG URL in Loxone Config. Remote Connect and RTSP are unsupported. Camera credentials stay out of the page. Use a trusted network because HTTP cameras may transmit credentials without encryption.

For a two-way conversation, use the Loxone app or a SIP client. The driver does not register a SIP extension, store SIP credentials or answer calls. The [Remote Web View](https://github.com/unfoldedcircle/core-api/blob/main/doc/entities/entity_webview.md#not-supported) lacks microphone access, WebRTC and media playback.

### Climate and sensors

Room controllers with a measured temperature and a target or operating mode appear as thermostats. Measurement-only controls remain sensors. Temperatures are rounded to one decimal place. The remote chooses the decimal separator and whether to show trailing zeros.

In automatic mode, a target change requests a temporary Comfort adjustment. Loxone determines when it expires. In manual mode, the driver sets the manual target. **Heat** and **Cool** preserve the automatic or manual setting. **Auto** returns to automatic heating and cooling.

### Optional battery reporting

The remote can report battery level and power status to Loxone on connection and every minute. This requires an administrative Remote Core API key. Other features work without it.

On macOS, download [create-api-key.command](https://github.com/Deathwink/integration-loxone/blob/main/create-api-key.command) and run it on a trusted LAN. Enter the remote’s private IPv4 address and your Web Configurator PIN when prompted. The script uses HTTP and copies the new key to your clipboard. Approve the request on the remote if prompted.

Reconfigure the integration with the setup JSON blank and paste the key into the optional field. Clear the clipboard afterward. To remove a locally saved key, reconfigure with both text fields blank. Revoke unused keys on the remote.

On firmware supporting [external tokens](https://github.com/unfoldedcircle/core-api/blob/main/core-api/rest/UCR-core-openapi.yaml), administrators can provision a generic `TOKEN` for system `loxone` with token ID `core-api` and the battery API key as its value. Leave the local key field blank to use it. A different locally configured key takes priority. Remove the external token too if you want to disable reporting. The driver does not create tokens or move keys into the system automatically.

## Troubleshooting

| Symptom | What to check |
| --- | --- |
| Rooms or devices are missing | Check the tablet user’s permissions. Save changes to the Miniserver and reconnect. In **Settings → Development → Logs**, look for `Loxone catalog:` to see room counts and reasons for skipped controls. |
| Pairing succeeded but discovery failed | Retry with the JSON field blank to reuse the saved pairing. If no credentials were saved and the code was used, generate a new file and save the project again. |
| The tablet appears offline in standby | The driver closes its WebSocket in standby and reconnects on wake. Some entities remain unavailable until their first reading arrives. |
| Browse or artwork is missing | Refresh entity selection and check that the audio server is reachable from the remote. Some zones provide only playback and volume. |
| Live view shows Camera unavailable | Check that the block exposes a local JPEG or MJPEG URL and that the remote can reach the camera. A saved snapshot can still work without a live URL. |
| The energy history is empty | Check that the meters linked to the monitor record Statistics V2 data for the selected period. |

## Network and credentials

Use a trusted LAN. The driver uses `localUrl` and ignores `remoteUrl`. Select **Require HTTPS / WSS** to prevent plaintext connections, even when the setup file contains only a local IP. This setting takes priority over the HTTP compatibility option.

For a local IP and a 12-digit hexadecimal serial, the driver builds the [Loxone CloudDNS certificate name](https://www.loxone.com/enen/wp-content/uploads/sites/3/2026/04/1700_Communicating-with-the-Miniserver.pdf#page=10) from the address and serial number. It connects directly to the LAN IP and uses the name for TLS verification and the HTTP Host header. No public DNS lookup or cloud relay is needed for this connection. The Miniserver must have a valid certificate trusted by the remote. For custom certificates use a local hostname listed in the certificate.

For an HTTP address or one without a scheme, the driver first requests the public key over HTTPS without credentials. It tries port 443 for default HTTP or port 80, otherwise it retains the specified port. If the endpoint is unreachable and TLS is optional, the original HTTP/WS connection may still be used. Specify `https://` to require TLS from the start. After a successful HTTPS/WSS login the driver saves the HTTPS address and requires TLS on reconnect.

An untrusted certificate blocks the connection by default. Check the hostname, certificate chain and remote clock. For a legacy HTTP address only, **Keep HTTP on trusted LAN** allows the original HTTP/WS transport if the HTTPS probe encounters an untrusted certificate. Leave this option off whenever possible. HTTP/WS lacks transport encryption and can expose credentials. The option never bypasses TLS verification or overrides an HTTPS address. If the saved Miniserver public key changes, verify the device before pairing again.

The driver discards the original setup JSON. It stores the managed token or, when required, the managed password in plaintext in `$UC_CONFIG_HOME/tablet.json` with permissions `0600`. After a successful login it removes redundant passwords and duplicate battery keys from existing configurations. A manually entered battery key remains in that file unless the same key is available in `$UC_TOKENS_HOME/core-api`. The Remote supplies external tokens as plaintext files. Keep the integration WebSocket private. Never include setup files, tokens, PINs or unredacted debug logs in an issue.

## Development

With Go 1.22 or later, Make and tar installed, run the following from the repository root.

```sh
make test
make package
```

The tests use simulated devices on localhost. The build produces `dist/loxone.tar.gz` with the Linux ARM64 executable, driver metadata and licenses.

Protocol references include the [Loxone structure file](https://www.loxone.com/enen/wp-content/uploads/sites/3/2026/04/1700_Structure-File.pdf), [loxli](https://github.com/discostu105/loxli/tree/420e91e), [AudioServer operations](https://github.com/mr-manuel/Loxone_api_documentation/blob/main/openapi.yaml) and [Unfolded Circle Core API](https://github.com/unfoldedcircle/core-api).
