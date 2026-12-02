# PrintBridge

An iOS app and a small self-hosted server to use a Bambu Lab H2D in LAN-only / Developer Mode, at home and away, without the Bambu cloud account that the official app needs. The app shows up on the phone as **BB-Printer**.

This is an independent hobby project. It is not made, endorsed or supported by Bambu Lab, and it contains none of their code, icons or images. "Bambu Lab", "H2D", "AMS" and "MakerWorld" are names of their respective owners.

## How it works

```
iPhone / iPad                Cloudflare                     NAS (Docker)                  Printer
+-----------+   HTTPS   +------------------+  tunnel  +----------------------+   LAN   +---------+
| BB-Printer| --------> | Access + Tunnel  | <------- | cloudflared          |         |         |
+-----------+           +------------------+          |   -> bridge          | ------> | MQTT,   |
                                                      |   -> go2rtc (camera) |         | files,  |
                                                      |   -> slicer (files)  |         | camera  |
                                                      +----------------------+         +---------+
```

- **Bridge** (`bridge/`, Go): the only thing that talks to the printer. It keeps the MQTT connection, moves files, relays the camera and offers an HTTP API to the app.
- **App** (`ios/`, SwiftUI): talks only to the bridge. You enter the printer's access code once; the bridge keeps it and never sends it back.
- **go2rtc**: turns the printer's camera stream into one the phone can show. Only the bridge can reach it.
- **Slicer** (`slicer/`, optional): a container with Bambu Studio and OrcaSlicer that slices models on the NAS. It has no network and exchanges files only.
- **cloudflared**: an outgoing tunnel, so no port is open on your router or NAS.

The bridge itself makes two kinds of outgoing connections besides the printer: it downloads the texts for printer alerts from Bambu Lab, and it talks to MakerWorld when you use the Models tab. If you set up ntfy, it also sends notifications to your ntfy server.

## What it can do

| Area | Features |
|---|---|
| Status | Progress, layers, time left, temperatures, alerts with explanation and actions |
| Control | Pause, resume, stop, speed, light, temperatures, fans, moving the axes, skipping objects |
| Camera | Live view, camera settings, timelapses |
| AMS | Spools, colours, humidity, load and unload, slot settings, drying |
| Files | Browse, upload 3MF files from the phone, print from internal storage or USB |
| Printing | Choose plate, spools and options; a check before the print really starts |
| Slicing | Slice an STL or 3MF model on the NAS and print the result |
| MakerWorld | Search and browse models, favourites, import and print |
| History | Prints with picture, result and filament |
| Notifications | ntfy push messages; Live Activity on the lock screen |
| Settings | Printer connection, safety options, print options, accounts, trusted devices |

The app is available in English and Dutch.

### Limits

- Built for and tested on one H2D. Other models are untested.
- One printer per bridge.
- Uploads are limited to 95 MB, because Cloudflare limits a request to about 100 MB.
- Slicing: 0.4 and 0.8 mm nozzles, a fixed list of presets (`slicer/flatten/allow.py`), at most two filaments. AMS HT is not supported for printing.
- The printer does not let the bridge list or delete files on its internal storage. The bridge only knows the files it uploaded itself.
- Calibration is off unless you switch it on, because it has not been tested on a real printer.
- Not every control has been confirmed on a real printer.

## Requirements

- A Bambu Lab H2D with **LAN-only mode** and **Developer Mode** on, reachable from the server.
- An always-on machine with Docker and Compose (the project runs on an UnRaid NAS, x86-64). The slicer image is about 1.8 GB.
- For access away from home: a domain on Cloudflare with Zero Trust (Tunnel and Access), or a VPN; see [Without Cloudflare](#without-cloudflare).
- To build the app: a Mac with Xcode, [XcodeGen](https://github.com/yonaskolb/XcodeGen) and an Apple account.

## Installation

Run the commands in `bridge/` unless stated otherwise.

### 1. Cloudflare

Skip this step if you go [without Cloudflare](#without-cloudflare).

1. Create a tunnel and let its public hostname point to `http://bridge:8080`.
2. Create a **service token** in Zero Trust.
3. Create a self-hosted **Access application** for that hostname, with one policy of type *Service Auth* that allows only that service token.

Put the tunnel token in `.env`:

```
TUNNEL_TOKEN=<tunnel token>
```

Put the service token in `cf-access.json`:

```json
{"client_id": "<id>", "client_secret": "<secret>"}
```

Both files are ignored by git. Make them readable only for yourself:

```bash
chmod 600 .env cf-access.json
```

### 2. Start the bridge

The bridge runs as user 65532 and keeps its data in `data/`:

```bash
mkdir -p data && sudo chown 65532:65532 data && sudo chmod 700 data
```

```bash
docker compose up -d --build bridge go2rtc cloudflared
```

The next two commands can also be done on [the management page](#the-management-page).

Create an account for controlling the printer (asks for a password of at least 12 characters):

```bash
docker compose exec -it bridge /bridge user add <name>
```

Create the pairing code for the app:

```bash
docker compose exec -T bridge /bridge pair https://<bridge-hostname> - < cf-access.json
```

> **Warning:** the pairing code contains the bridge token and the Cloudflare service token. Treat it like a password.

### 3. Build and install the app

Create `ios/Local.xcconfig` (ignored by git):

```
APP_BUNDLE_IDENTIFIER = com.yourname.printbridge
DEVELOPMENT_TEAM = ABCDE12345
```

Then, in `ios/`:

```bash
xcodegen generate
```

Open `PrintBridge.xcodeproj` in Xcode, choose your iPhone and run. The Xcode project is generated and not committed; run `xcodegen generate` again after adding files.

### 4. Pair

1. Open the app and paste the pairing code.
2. Sign in with the account from step 2. Without signing in you can watch, but not control.
3. Go to **Settings > Printer connection** and enter the IP address, serial number and access code of the printer (shown on the printer's own screen). The app shows the fingerprint of the printer's certificate; from then on the bridge accepts only that certificate.

Optional, in the same settings: ntfy notifications and a MakerWorld token.

### 5. Allow printing (optional)

Starting prints is off by default. Create `docker-compose.override.yml` next to the compose file (ignored by git), so that updates do not overwrite it:

```yaml
services:
  bridge:
    environment:
      BRIDGE_PRINT_START: "1"
```

```bash
docker compose up -d bridge
```

### 6. Slicing (optional)

In the root of the repository:

```bash
mkdir -p slicer-jobs && sudo chown 65532:10001 slicer-jobs && sudo chmod 3770 slicer-jobs
```

Add `BRIDGE_SLICER_DIR: /slicer-jobs` to the `environment` in the override file. Then, in `bridge/`:

```bash
docker compose up -d --build slicer
```

```bash
docker compose up -d bridge
```

When updating, always start the slicer before the bridge. On UnRaid, put `slicer-jobs` directly on a pool and not on `/mnt/user`, which ignores the group setting. Test the image with `slicer/smoke.sh`, run from the root of the repository.

## Without Cloudflare

Cloudflare is only the road to the bridge. The app also works with any `https://` address, and with plain `http://` on a local address. This follows from the code; the project itself runs behind Cloudflare, so this setup has not been tested.

| Way | Away from home | Needs |
|---|---|---|
| Reverse proxy with HTTPS (Caddy, HAProxy, ...) | with a VPN | a certificate the phone trusts |
| VPN (WireGuard, Tailscale) | yes | the VPN on server and phone, preferably with HTTPS too |
| Plain HTTP at home | no | a published port |

1. Publish the port of the bridge in `docker-compose.override.yml`. With a reverse proxy on the same machine, publish it only there:

   ```yaml
   services:
     bridge:
       ports:
         - "127.0.0.1:8080:8080"
   ```

   Without a proxy, use the LAN address of the server instead of `127.0.0.1`.

2. Start without cloudflared:

   ```bash
   docker compose up -d --build bridge go2rtc
   ```

3. Make the pairing code without the `-`, with your own address:

   ```bash
   docker compose exec -T bridge /bridge pair https://<your-address>
   ```

The rest of the installation stays the same. A proxy must allow request bodies of 95 MB and must not buffer responses, because the status and the camera are streams.

The app accepts `http://` only for `localhost`, names ending in `.local` and the private ranges 10.x, 127.x, 172.16-31.x and 192.168.x. Tailscale addresses (100.x) are not among them; use HTTPS there. Signing in through SSO needs Cloudflare Access; a local account works.

> **Warning:** without Cloudflare Access, only the bridge token protects viewing. Over plain HTTP the bridge token, your password and the device credential cross the network unencrypted, so HTTPS is strongly recommended. Never expose the port of the bridge directly to the internet.

## The management page

The bridge has its own web page for accounts, devices, the pairing code and the operator switches, so that daily management needs no SSH. It is off by default and meant for the home network only. Turn it on in `docker-compose.override.yml`, with the LAN address of the server:

```yaml
services:
  bridge:
    environment:
      BRIDGE_ADMIN_LISTEN: ":8443"
    ports:
      - "<server-lan-ip>:8443:8443"
```

```bash
docker compose up -d bridge
```

1. Read the fingerprint of the certificate in the log:

   ```bash
   docker compose logs bridge | grep "admin page"
   ```

2. Open `https://<server-lan-ip>:8443`. The browser warns about the certificate, because the bridge made it itself. Compare the SHA-256 fingerprint with the one in the log before you continue.
3. Choose a password for this page. It is separate from the accounts of the app.

> **Warning:** until there is a password, anyone on your home network can open the page and choose it. Do this right after starting the bridge, also after `admin reset`.

Switches set on this page win over `BRIDGE_PRINT_START`, `BRIDGE_CALIBRATION` and `BRIDGE_SLICER_DIR` while the page is on, and apply after a restart of the bridge. The page refuses a restart while a print is running.

Five wrong passwords lock the page for 15 minutes, up to an hour when it goes on; anyone on your network can cause that. The commands below clear it.

Forgot the password:

```bash
docker compose exec -it bridge /bridge admin reset
```

```bash
docker compose restart bridge
```

> **Warning:** never point a tunnel, a proxy or a router port at this page. It refuses requests that carry Cloudflare headers or come from a public address, but behind Docker the sender's address is not always visible, so the published port must stay on the LAN. From outside, use a VPN.

## Updating

Get the new version from git and build it. Do this when no print is running, because the bridge restarts. In `bridge/`:

```bash
git pull
```

```bash
docker compose up -d --build bridge
```

If you use the slicer, build and start it before the bridge: `docker compose up -d --build slicer`. Your settings in `data/`, `.env` and `docker-compose.override.yml` stay as they are.

## Bridge commands

Run as `docker compose exec -it bridge /bridge <command>`.

| Command | What it does |
|---|---|
| `serve` | Runs the bridge (default) |
| `token` | Shows the API token |
| `pair <url> [-]` | Makes a pairing code; `-` reads `cf-access.json` from stdin |
| `probe` | Tests the connection to the configured printer |
| `user add\|passwd <name>`, `user list` | Manages accounts |
| `device list`, `device revoke <id>` | Manages signed-in devices |
| `admin reset` | Forgets the password of the management page |

## Configuration

Printer, notification and MakerWorld settings are made in the app and stored by the bridge in `data/`, readable only for the bridge. Secrets can be written but are never sent back to the app. Environment variables are only for the infrastructure:

| Variable | Default | Meaning |
|---|---|---|
| `BRIDGE_LISTEN` | `:8080` | Address of the API |
| `BRIDGE_DATA_DIR` | `/data` | Data directory |
| `BRIDGE_TOKEN` | generated | API token, at least 32 characters |
| `BRIDGE_GO2RTC_URL` | empty = no camera | Address of go2rtc |
| `BRIDGE_CAMERA_RELAY_LISTEN` | `:8554` | Where the camera relay listens |
| `BRIDGE_CAMERA_RELAY_ADDR` | `bridge:8554` | How go2rtc reaches the relay |
| `BRIDGE_PRINT_START` | off | `1` allows starting prints |
| `BRIDGE_CALIBRATION` | off | `1` allows calibration (untested) |
| `BRIDGE_SLICER_DIR` | empty = off | Job directory shared with the slicer |
| `BRIDGE_ADMIN_LISTEN` | empty = off | Address of the management page |
| `BRIDGE_SSO_*` | off | Sign in through Cloudflare Access; see `bridge/docker-compose.yml` |
| `BRIDGE_TRUSTED_PROXIES` | empty | Proxies whose client address is believed |

## Security

- **Two layers to watch:** the Cloudflare service token and the bridge token (without Cloudflare only the bridge token). **A third to control:** every device signs in once with an account (or SSO) and gets its own credential, which you can revoke. New devices and lockouts can be reported through ntfy.
- The app can only do what is on a fixed list of actions. It cannot send raw G-code.
- Starting a print needs a confirmation that is valid once and for a short time, and a statement that the plate is empty.
- Pause and stop are never rate limited.
- The printer's certificate is pinned for every connection, the camera included.
- No published ports by default. The bridge, go2rtc, cloudflared and slicer containers are read-only, without capabilities; the slicer also has no network.
- Passwords are stored as PBKDF2 hashes. On the phone the keys are kept in the Keychain.

A remote control can start heaters and motors. Do not start a print without knowing that the plate is empty and the printer is safe to run.

## Development

| Directory | Content |
|---|---|
| `bridge/cmd/bridge` | The bridge and its commands |
| `bridge/cmd/slicerd` | Watcher that runs inside the slicer container |
| `bridge/internal` | Packages: `api`, `auth`, `printer`, `files`, `camera`, `printjob`, `slicejob`, `makerworld`, `hms`, `ntfy` and more |
| `ios/PrintBridge` | The app, one directory per feature |
| `ios/PrintBridgeWidgets` | Live Activity |
| `slicer/` | Slicer image |

Needs Go 1.27 and Xcode. Run all checks:

```bash
scripts/check.sh
```

Only the bridge, in `bridge/`:

```bash
go vet ./... && go test -race ./...
```

Comments in the code refer to files in `notes/`. Those notes are private and not part of this repository.

Never commit addresses, serial numbers, access codes or tokens. Keep personal values in `private/`, `ios/Local.xcconfig`, `.env` or `data/`, which git ignores.

## Licence

This project is licensed under the GNU Affero General Public License, version 3 only (AGPL-3.0-only). The full text is in [LICENSE](LICENSE). It comes without any warranty.

Bambu Studio and OrcaSlicer are also AGPL-3.0; they are not part of this repository. The slicer image downloads them unmodified when you build it and runs them as separate programs.
