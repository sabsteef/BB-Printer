# BB-Printer

An iOS app and a small self-hosted server to use a Bambu Lab H2D in LAN-only / Developer Mode, at home and away, without the Bambu cloud account that the official app needs. The app shows up on the phone as **BB-Printer**.

This is an independent hobby project. It is not made, endorsed or supported by Bambu Lab, and it contains none of their code, icons or images. "Bambu Lab", "H2D", "AMS" and "MakerWorld" are names of their respective owners.

| Printer | Filament | AMS | Models |
|---|---|---|---|
| <img src="docs/screenshots/printer.png" alt="Printer screen with nozzle, bed and chamber temperatures and the last print" width="200"> | <img src="docs/screenshots/filament.png" alt="Device controls and both AMS units with their spools" width="200"> | <img src="docs/screenshots/ams.png" alt="AMS screen with the selected spool, its filament, nozzle range and flow calibration" width="200"> | <img src="docs/screenshots/models.png" alt="Models tab with trending MakerWorld models" width="200"> |

## How it works

```
iPhone / iPad                Cloudflare                     NAS (Docker)                  Printer
+-----------+   HTTPS   +------------------+  tunnel  +----------------------+   LAN   +---------+
| BB-Printer| --------> | Tunnel           | <------- | cloudflared          |         |         |
+-----------+           +------------------+          |   -> bridge          | ------> | MQTT,   |
                                                      |   -> go2rtc (camera) |         | files,  |
                                                      |   -> slicer (files)  |         | camera  |
                                                      +----------------------+         +---------+
```

- **Bridge** (`bridge/`, Go): the only thing that talks to the printer. It keeps the MQTT connection, moves files, relays the camera and offers an HTTP API to the app.
- **App** (`ios/`, SwiftUI): talks only to the bridge. The printer's access code is entered once, on the management page or in the app; the bridge keeps it and never sends it back.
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
- For access away from home: a domain on Cloudflare (a free account is enough for the tunnel), or a VPN; see [Without Cloudflare](#without-cloudflare).
- To build the app: a Mac with Xcode, [XcodeGen](https://github.com/yonaskolb/XcodeGen) and an Apple account.

## Installation

Three parts, in this order:

1. **[The bridge](#1-the-bridge)** on your server, set up completely on its management page. Home network only.
2. **[Cloudflare](#2-cloudflare)**, the road from outside to the bridge.
3. **[The app](#3-the-app)**, which walks you through pairing with a wizard.

### 1. The bridge

#### Get the code

```bash
git clone https://github.com/sabsteef/BB-Printer.git
```

```bash
cd BB-Printer/bridge
```

Run the commands below in `bridge/`, unless stated otherwise.

#### Data directory

The bridge runs as user 65532 and keeps all its settings in `data/`:

```bash
mkdir -p data && sudo chown 65532:65532 data && sudo chmod 700 data
```

Optional: name the Compose project, so the containers get the same names wherever the code lives:

```bash
echo COMPOSE_PROJECT_NAME=bbprinter > .env && chmod 600 .env
```

#### Turn on the management page

Create `docker-compose.override.yml` next to the compose file. Git ignores it, so updates never overwrite it. Use the LAN address of your server:

```yaml
services:
  bridge:
    environment:
      BRIDGE_ADMIN_LISTEN: ":8443"
    ports:
      - "<server-lan-ip>:8443:8443"
```

If port 8443 is taken on your server, change only the first number, for example `"<server-lan-ip>:8445:8443"`.

#### Slicing on the server (optional)

Skip this if you slice on your computer. In the root of the repository:

```bash
mkdir -p slicer-jobs && sudo chown 65532:10001 slicer-jobs && sudo chmod 3770 slicer-jobs
```

Add to the `bridge` part of the override file:

```yaml
    environment:
      BRIDGE_SLICER_DIR: /slicer-jobs
```

On UnRaid, put `slicer-jobs` directly on a pool (for example `/mnt/<pool>/appdata/...`) and not on `/mnt/user`, which ignores the group setting. Then mount that path in the override file for both services:

```yaml
services:
  bridge:
    volumes:
      - /mnt/<pool>/appdata/BB-Printer/slicer-jobs:/slicer-jobs
  slicer:
    volumes:
      - /mnt/<pool>/appdata/BB-Printer/slicer-jobs:/jobs
```

Build and start the slicer before the bridge:

```bash
docker compose up -d --build slicer
```

Test the image with `slicer/smoke.sh`, run from the root of the repository.

#### Start

```bash
docker compose up -d --build bridge go2rtc
```

Read the fingerprint of the management page's certificate:

```bash
docker compose logs bridge | grep "admin page"
```

#### Set up on the management page

Open `https://<server-lan-ip>:8443`. The browser warns about the certificate, because the bridge made it itself. Compare the SHA-256 fingerprint with the one in the log before you continue.

> **Warning:** until there is a password, anyone on your home network can open the page and choose it. Do this right after starting the bridge.

1. **Choose the password of the page.** It is separate from the accounts of the app.
2. **Accounts:** add an account. You sign in with it in the app to control the printer.
3. **Printer:** enter the IP address, serial number and access code. All three are on the printer's own screen. Click **Check**: the bridge reads only the printer's certificate and shows its fingerprint. Compare it with Bambu Studio if you can, enter the page password and click **Trust and save**. Only then does the access code go to the printer, and from then on the bridge accepts only that certificate.
4. **Functions:** switch on what you want, for example starting prints and slicing, and restart the bridge with the button. Starting prints is off by default.

The bridge now talks to the printer. Check it in the log:

```bash
docker compose logs bridge | grep "printer connected"
```

The page offers English and Dutch (top right); English is the default.

### 2. Cloudflare

Skip this part if you go [without Cloudflare](#without-cloudflare).

The tunnel is an outgoing connection from your server, so no port is opened on your router. Cloudflare provides HTTPS. Who may use the bridge is decided by the bridge itself: the bridge token in the pairing code for viewing, plus an account for control.

1. In Cloudflare Zero Trust, create a **tunnel** (Networks, Tunnels) and copy its token.
2. Add a **public hostname** to the tunnel, for example `printer.example.com`, pointing to `http://bridge:8080`.

Put the tunnel token in `.env`:

```
TUNNEL_TOKEN=<tunnel token>
```

The bridge limits sign-in attempts per visitor. Behind the tunnel every visitor seems to come from cloudflared, so give cloudflared a fixed address and let the bridge believe the visitor address that Cloudflare passes on. Add to the override file:

```yaml
services:
  bridge:
    environment:
      BRIDGE_TRUSTED_PROXIES: 172.30.250.10
  cloudflared:
    networks:
      default:
        ipv4_address: 172.30.250.10
networks:
  default:
    ipam:
      config:
        - subnet: 172.30.250.0/24
```

If that subnet is in use on your server, choose another one and change all three addresses. Then restart everything, so the network is made again:

```bash
docker compose down
```

```bash
docker compose up -d slicer
```

```bash
docker compose up -d bridge go2rtc cloudflared
```

Leave out the slicer if you do not use it. Check that the bridge answers from outside: `https://printer.example.com/api/v1/state` must give `unauthorized`.

On the management page, under **Pair a device, Address and Cloudflare**, enter `https://printer.example.com` and save. Leave the Client ID and secret empty.

> **Warning:** the bridge is now reachable from the internet, protected by the bridge token and the accounts. Anyone with the pairing code can see the printer, the camera, files and history from anywhere; control needs an account as well. Treat the pairing code like a password. If it leaks, replace the bridge token on the management page (Security).

Want an extra lock in front? Add a Cloudflare Access application for the hostname with one policy of type *Service Auth* that allows only a service token, and enter that token's ID and secret on the management page. It is then part of the pairing code and the app sends it along.

### 3. The app

#### Install a ready-made version

Every [release](../../releases) has an unsigned `BB-Printer-<version>.ipa`. iOS only runs signed apps, so you sign it with your own Apple account while installing, using one of these tools:

| Tool | Runs on |
|---|---|
| [Sideloadly](https://sideloadly.io) | Windows, macOS |
| [AltStore](https://altstore.io) | Windows, macOS |
| [xtool](https://github.com/xtool-org/xtool) (`xtool install BB-Printer-<version>.ipa`) | Linux, WSL, macOS |

With a free Apple account the app works for 7 days and must then be installed again; with a paid developer account for a year. Check the SHA-256 of the file against the one in the release notes before installing.

#### Build and install yourself

On a Mac, in the checkout of this repository, create `ios/Local.xcconfig` (ignored by git):

```
APP_BUNDLE_IDENTIFIER = com.yourname.bbprinter
DEVELOPMENT_TEAM = ABCDE12345
```

Then, in `ios/`:

```bash
xcodegen generate
```

Open `BBPrinter.xcodeproj` in Xcode, choose your iPhone and run. The first time, trust your developer profile on the iPhone: Settings, General, VPN & Device Management. The Xcode project is generated and not committed; run `xcodegen generate` again after adding files.

#### The wizard

The app opens with a wizard. Choose the language (English is the default), then:

1. **Pair.** On the management page, under **Pair a device**, click **Show the pairing code** and copy it. Paste it in the app. The app checks the code with the bridge straight away.
2. **Sign in** with the account from part 1, or skip it to only watch.
3. **Printer.** The app shows whether the bridge reaches the printer.
4. **Extras**, both optional: ntfy notifications (server, topic and, if your server needs it, an access token), and your MakerWorld account (e-mail and password; the bridge keeps the sign-in).

Everything can be changed later in the app's Settings. After **Unpair this app** the wizard comes back.

The Keychain of the iPhone outlives a deleted app. If the app finds an earlier pairing, the wizard asks whether to continue with it or to pair with a new code.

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

   Without a proxy, use the LAN address of the server instead of `127.0.0.1`. Behind a proxy, set `BRIDGE_TRUSTED_PROXIES` to its address so sign-in limits apply per visitor.

2. Start without cloudflared:

   ```bash
   docker compose up -d --build bridge go2rtc
   ```

3. On the management page, enter your own address under **Address and Cloudflare**.

The rest of the installation stays the same. A proxy must allow request bodies of 95 MB and must not buffer responses, because the status and the camera are streams.

The app accepts `http://` only for `localhost`, names ending in `.local` and the private ranges 10.x, 127.x, 172.16-31.x and 192.168.x. Tailscale addresses (100.x) are not among them; use HTTPS there. Signing in through SSO needs Cloudflare Access; a local account works.

> **Warning:** over plain HTTP the bridge token, your password and the device credential cross the network unencrypted, so HTTPS is strongly recommended. Never expose the port of the bridge directly to the internet.

## The management page

The bridge has its own web page for the printer, accounts, devices, the pairing code and the operator switches, so that daily management needs no SSH. It is off by default and meant for the home network only. Turn it on as in [part 1](#turn-on-the-management-page).

Switches set on this page win over `BRIDGE_PRINT_START`, `BRIDGE_CALIBRATION` and `BRIDGE_SLICER_DIR` while the page is on, and apply after a restart of the bridge. The page refuses a restart, a new printer and a new bridge token while a print is running.

Five wrong passwords lock the page for 15 minutes, up to an hour when it goes on; anyone on your network can cause that. The commands below clear it.

Forgot the password:

```bash
docker compose exec -it bridge /bridge admin reset
```

```bash
docker compose restart bridge
```

Choose a new password right away.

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

The printer, accounts and switches are set on the management page; notification and MakerWorld settings in the app. The bridge stores everything in `data/`, readable only for the bridge. Secrets can be written but are never sent back to the app. Environment variables are only for the infrastructure:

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

- **To watch:** the bridge token, which is in the pairing code (plus the Cloudflare service token if you put Access in front). **To control as well:** every device signs in once with an account (or SSO) and gets its own credential, which you can revoke. Sign-in attempts are limited per visitor. New devices and lockouts can be reported through ntfy.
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
| `ios/BBPrinter` | The app, one directory per feature |
| `ios/BBPrinterWidgets` | Live Activity |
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

This project is licensed under the [PolyForm Noncommercial License 1.0.0](https://polyformproject.org/licenses/noncommercial/1.0.0). The full text is in [LICENSE](LICENSE).

- **Allowed:** using, changing and sharing it for any noncommercial purpose, such as personal use, hobby projects, research, and use by charities, schools and other noncommercial organisations.
- **Not allowed:** any commercial use, for example selling it, offering it as a paid service, or using it in a business. Ask for written permission first.
- If you share it, include the licence and the `Required Notice` line from [LICENSE](LICENSE).
- It comes without any warranty.

Bambu Studio and OrcaSlicer are licensed under AGPL-3.0 and are not part of this repository. The slicer image downloads them unmodified when you build it and runs them as separate programs.
