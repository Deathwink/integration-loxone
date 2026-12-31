# Loxone for Remote Two · 0.2.8

Developed by **Enrico Mazzoli**. Fixes and minor changes increment the patch number only (0.2.0 → 0.2.1 → 0.2.2).

This experimental driver runs directly on Remote Two in **Managed Tablet** mode. It requires no Home Assistant instance or intermediary service. Loxone documents support for [Android tablets and iPads](https://www.loxone.com/enen/kb/managed-tablet/). The driver identifies itself as Remote Two running Linux. Compatibility depends on your Miniserver and remote firmware.

Version 0.2.8 uses English for setup, driver labels, error messages, logs and the macOS API key script. Room, device and scene names retain the spelling and language configured in Loxone.

## First-time setup

1. In Loxone Config, create **a new dedicated tablet** under Managed Tablets. Give it a name such as Living Room Remote Two. Grant the generated user only the permissions needed for the rooms and controls you want to use.
2. Generate a one-time setup file and save the project to the Miniserver. Avoid using an existing tablet’s file. Pairing can replace the selected device’s registration.
3. In the remote’s Web Configurator, open **Integrations → Add new → Install custom**. Upload [loxone.tar.gz](https://github.com/Deathwink/integration-loxone/releases/download/v0.2.8/loxone.tar.gz) without extracting it. If you have driver version 0.1.0, use **Update existing driver** where available (firmware 2.9.3 or later), then reconfigure. The driver ignores legacy credentials and leaves the old file in place.
4. Start Loxone setup. Open the file locally in a text editor and paste **the entire JSON document** into the protected field. For a QR code, use a local scanner and paste the decoded JSON text. Avoid online decoders. The field cannot accept an image, a file path or a numeric PIN.
5. For the first test, leave the Remote API key blank. Once connected, select your entities. Try controlling a light from both the remote and the Loxone app. Check that entity states return after standby.
6. To report battery level and power status, create a Remote Core API key and paste it into the optional field. The key grants administrative privileges. The driver uses it only on localhost to read `/api/system/power/battery`. To change the key after pairing, reconfigure with the JSON field blank. Leave both fields blank to disable battery reporting.

## Updating the driver

Use **Update existing driver** with [loxone.tar.gz](https://github.com/Deathwink/integration-loxone/releases/download/v0.2.8/loxone.tar.gz), then reopen the entity selection screen. Your existing pairing remains valid. When upgrading from a version before 0.2.7, add and test the new lights before removing the old buttons from your pages. The driver still accepts the old button commands. The remote may retain the name and type of a previously imported entity.

## Entity catalog introduced in 0.2.7

The catalog sorts entities by room, type, device class and name. The driver checks the Loxone display format, unit, name, icon and category to classify sensors. Temperature and humidity are separate measurements. A percentage alone stays generic. For temperatures, the driver interprets a bare degree symbol as °C unless another unit is specified.

Each lighting circuit has one light entity. Dimmers expose brightness. ColorPicker controls depend on `pickerType`. The white temperature range defaults to 6500–2700 K. Each lighting controller has one scene selector. When `moodList` is unavailable, the selector offers **Previous scene**, **Next scene** and **Turn off**. It displays the current scene only when exactly one recognized scene is active.

Discovery includes subcontrols and uses the parent room when a subcontrol has no room of its own. A malformed control does not prevent other controls from loading. Supported blocks include LightController, LightControllerV2, CentralLightController, CentralJalousie, PresenceDetector and MotionSensor. IRoomController and IRoomControllerV2 expose the current temperature as a read-only measurement.

The reference for commands, text states and sensor formats is [loxli at revision 420e91e](https://github.com/discostu105/loxli/tree/420e91e). The driver runs independently.

### Missing rooms or entities

In **Settings → Development → Logs**, find the line beginning with `Loxone catalog:`. It shows counts without names or credentials.

| Field | Meaning |
| --- | --- |
| `rooms` | Rooms declared by the Miniserver |
| `control_rooms` | Rooms with controls received by the driver |
| `exported_rooms` | Rooms with published entities |
| `skipped` | Counts by reason for excluding controls |

If `control_rooms` is 1, check the tablet user’s permissions for the other rooms and controls in Loxone Config. Save changes to the Miniserver and reconnect the driver to refresh the catalog.

## Optional battery API key on macOS

Open [create-api-key.command](create-api-key.command) on your Mac. Enter the private IPv4 address of the **Remote Two**, then enter your Web Configurator PIN at the password prompt. Use a trusted network because the script connects to the remote over HTTP.

The script creates an administrative key named **Loxone Remote Two** and copies it to the clipboard. The key is available only at creation time. Approve the request on the remote if prompted. Paste the key into the battery API key field, then copy something else to clear it from the clipboard. If a key with that name already exists, revoke the old key before creating a replacement. Keep your PIN, API key and pairing file private.

## What the driver synchronizes

- The driver restores the saved pairing, opens a local WebSocket connection and receives binary entity updates. It closes the session during standby and reconnects on wake. The device may appear offline during standby.
- The driver reports its version and reports user interaction after successful commands. With a Core API key, it also reports power status and battery level on connection and every minute. It cannot observe every screen tap and does not control screen brightness.
- Additional supported controls include Switch, Dimmer, EIBDimmer, Jalousie (including position), Pushbutton, InfoOnlyAnalog and InfoOnlyDigital. The driver skips secured or locked controls. Entities may appear unavailable until the first value arrives.

## Network and credentials

Use a trusted local network and setup files from a verified source. The driver uses `localUrl`, ignores `remoteUrl` and accepts private, link-local or loopback addresses. HTTPS and WSS require a trusted certificate. If the URL omits the scheme, the driver uses HTTP and WS. In that case, login encryption covers only part of the traffic and the pairing response may contain plaintext credentials. The driver checks the Miniserver public key against the key recorded on the first connection.

The driver stores the credentials returned by the Miniserver and the optional Core API key in plaintext in `$UC_CONFIG_HOME/tablet.json` with file permissions `0600`. It discards the one-time setup JSON. Keep the saved file, tokens and pairing code private. The integration WebSocket is internal and unauthenticated. Keep it off the network.

If pairing succeeds but entity discovery fails, retry with the JSON field blank to reuse the saved credentials. If the code has already been used and there are no local credentials, generate a new code and save the project again in Loxone Config. If the public key changes, verify the Miniserver’s identity before proceeding. To revoke access, manage the tablet in Loxone Config and revoke any associated API key on the remote.

## Development and verification

You need Go 1.22 or later, Make and tar. Run `make test` and `make package`. The archive contains `driver.json`, a statically linked Linux ARM64 executable and the licenses.

Localhost tests simulate both devices, including pairing messages and binary states. The simulator reads encrypted requests using test keys and checks commands against an independently calculated reference value. These tests cannot guarantee that a physical Miniserver will accept the login, pairing command or Linux platform. The driver does not automatically renew expired tokens.