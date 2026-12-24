# Echo VR Server on Docker

Run Echo VR dedicated servers with [Echo-RS](https://github.com/echo-vrce/Echo-RS) on any Linux host with Docker (x86-64 or ARM64).
Echo-RS is a game server of its own: no Echo VR files and no Wine are needed.
`evr-docker` installs and manages them: a guided setup, a live dashboard in the terminal, and a command
for everything the dashboard does.

> Looking for Pterodactyl or Pelican? See [pterodactyl_Echo_Server](https://github.com/marshmallow-mia/pterodactyl_Echo_Server).
> It uses the same image and runtime handling.

## Quick start

On a Debian/Ubuntu host:

```sh
curl -fsSL https://raw.githubusercontent.com/marshmallow-mia/Echo-VR-Server-on-Docker/main/install.sh | sudo sh
```

The installer downloads a checksum-verified `evr-docker` binary of the newest release to `/usr/local/bin` (a
pre-release while there is no stable one; `EVR_VERSION=v2.0.0` picks one), offers to install Docker if it is missing,
and opens the setup wizard. The wizard asks for:

- how many servers to run and their first UDP port (default 6792);
- the address to publish them on, and their regions.

It then downloads and verifies Echo-RS and starts the servers. **Each server shows a link the first time it starts**: open it,
sign in with your EchoVRCE host account and approve the server. It stays signed in. The dashboard and
`evr-docker account status` show the links; one runs out after five minutes and a new one follows.

You can use your Discord ID and **EchoVRCE password** (the one of your EchoVRCE account, not Discord's) for all servers instead:
`c`, then `p` in the dashboard, or `evr-docker account set`. They are stored in `/etc/evr-docker/secrets.env`, which only root can read.

Run `evr-docker` again at any time to open the dashboard.

Updates of `evr-docker` itself and Echo-RS are under `U` in the dashboard (see
[Updates](#updates)). Each `evr-docker` version uses the image released with it
(`ghcr.io/marshmallow-mia/echovr-server:<version>`); after an update the servers move to it, each one after its current
match. Set `image:` in `config.yaml` to pin a different one.

Unattended:

```sh
sudo evr-docker init --servers 2 --regions euw --start
sudo evr-docker account status      # the links to approve
# with a password instead of links:
echo "$PASSWORD" | sudo evr-docker init --discord-id 1234 --password-stdin --servers 2 --regions euw --start
# or: sudo evr-docker init --answers answers.yaml   (values may be ${ENV} references)
```

## Coming from 2.x (nEVR)

`sudo evr-docker update apply self` moves a host to 3.x. Your servers keep their names, ports, regions and guilds; each one
moves to Echo-RS after its current match.

- **Sign-in:** if 2.x used your Discord ID and EchoVRCE password, there is nothing to do. Servers that signed in by a link
  try the sign-in they have; if EchoVRCE no longer takes it, they show a new link to approve (`c` in the dashboard, or
  `sudo evr-docker account status`).
- **Tick rate:** Echo-RS runs at 10 to 240 frames a second. Higher values become 240.
- **Versions:** channels, pins and versions were nEVR's, so every server starts on Echo-RS's `stable` channel.
- **Gone:** the empty-server timeout, the publisher lock, `server api`, `server telemetry`, and the live positions and
  player stats in the match files.
- **Left alone:** the game files (`/srv/echovr/game`), nEVR (`/srv/echovr/nevr`) and the old Wine prefixes are no longer used.
  Nothing deletes them; remove them yourself once you are happy with 3.x.
- **Firewall:** only the UDP ports are used now.

## How it works

```
/srv/echovr/
  echo-rs/v0.8.4/          one Echo-RS release, checksum-verified
  echo-rs/current → v0.8.4 switched by updates; servers follow once nobody plays on them
  instances/<name>/        each server's own files: status.json, its sign-in, matches
/etc/evr-docker/config.yaml  settings (edit by hand or with evr-docker)
/etc/evr-docker/secrets.env  EchoVRCE account and webhook (mode 0600)
```

- **`evr-supervisor`** runs inside each container. It signs the server in, starts Echo-RS, follows its log and status,
  and restarts it when it ends. When another version is wanted, the server takes no new match and switches once it is empty.
- **Each server has its own sign-in** (`account.json`, readable by its user only), which Echo-RS renews. Never copy it to a
  second server. A stored password is given to the servers in their environment, so it is in no process list and no log.
- **Ports are published 1:1**, and the game port must also be forwarded 1:1 (UDP, same number outside and inside). The
  backend registers a server at the address it connects from and the port it uses; a forwarded port with a
  different number would point players at the wrong place.

## Dashboard

`sudo evr-docker` opens the dashboard: every server with its state, the address it registered as, its Echo-RS version,
and how many matches and restarts it has had.

| Key | Action |
|---|---|
| `enter` | live console (`f` follow, `a` show every line, `/` filter) |
| `s` / `x` | start / stop |
| `r` / `R` | restart only the server process (fast) / restart the container |
| `a` / `e` / `d` | add servers / edit one (port, regions, guilds, tick rate, version, on/off) / delete |
| `A` | apply the configuration (after editing `config.yaml` by hand) |
| `U` | updates of evr-docker and Echo-RS: install, pick a version, settings |
| `u` | Echo-RS versions: install (`enter`), roll back (`b`), delete (`x`), check for and roll out an update (`u`), update settings (`c`) |
| `c` | the EchoVRCE sign-ins and the links to approve; `p` uses a password for all servers |
| `D` | doctor: checks of Docker, disk, Echo-RS, the account, ports, public IP, with the key that fixes each |
| `m` | more: alerts and the background service, number of servers, show or edit the configuration, a compose file, moving a v1 installation |

## Commands

Everything in the dashboard is also a command, and every command is also in the dashboard. Add `--json` for scripts and
`-y` to skip confirmations.

```
evr-docker init                       guided setup (or --answers / flags for unattended)
evr-docker doctor                     check everything and print fixes
evr-docker server ls|status NAME      state of the servers
evr-docker server create -n 2 [--regions euw]
evr-docker server edit NAME --tick-rate 90 --regions euw,default [--disable|--enable] [--port N]
evr-docker server start|stop|restart [--soft] NAME|--all
evr-docker server logs NAME [-f]
evr-docker server scale N             keep exactly N servers (removes idle ones from the end)
evr-docker server apply [--force]     make containers match config.yaml
evr-docker server rm NAME [--purge]
evr-docker server match NAME          the current or last match 
evr-docker runtime ls|install [TAG] [--use]|use TAG|rollback|remove TAG|unmark TAG
evr-docker runtime use TAG            keep the servers on a version (also: rollback, install TAG --use)
evr-docker runtime channel stable|beta|pinned TAG   the Echo-RS channel to follow
evr-docker account status             which servers are signed in, and the links to approve
evr-docker account sign-out NAME      forget a server's sign-in, so it asks again
evr-docker account set --discord-id ID   use a password for all servers (asks for it, or reads it from stdin)
evr-docker account forget             remove the password; servers use links again
evr-docker agent install|uninstall|run|webhook URL   metrics, Discord alerts, automatic updates
evr-docker update [check|ls|apply|settings]   evr-docker itself and Echo-RS
evr-docker migrate detect|run         take over a v1 (bash run.sh) installation
evr-docker export compose             a docker-compose.yml of the same setup
evr-docker config show|edit
```

Changes to a server that is hosting a match are applied after the match (or now with `--force`).

## Match stats

While a server is in a match, its supervisor keeps two files in the server's directory:

| File | What | Updated |
|---|---|---|
| `match.json` | mode, map, score, clock, teams and players | every 2 s |
| `match-history.json` | finished matches (social lobbies are left out) | at each match's end |

## Updates

`U` in the dashboard lists every part with the installed and the available version. `enter` updates one (you can pick
the version), `c` checks again, `s` sets how each part is updated:

| Part | What an update does | Default |
|---|---|---|
| `evr-docker` | downloads the new release, checks it against `checksums.txt`, replaces the binary (the old one stays as `evr-docker.prev`) and restarts; servers move to the new image after their current match | notify |
| Echo-RS | installs the newest release of the channel and tries it on one idle server first; only if that server registers do the others switch, once nobody plays on them. A version that fails is skipped (`evr-docker runtime unmark TAG` allows it again) | auto |

Each part is `off`, `notify` (checked; shown in the dashboard and sent as a Discord alert) or `auto` (installed by the
background service), optionally only inside a time window such as `04:00-06:00`. The same with commands:

```
evr-docker update                       check everything
evr-docker update ls self|runtime  versions to choose from
evr-docker update apply self|runtime [--version V]
evr-docker update settings --self auto --runtime auto --window 04:00-06:00 --check-hours 6
```

The channels are `stable` (Echo-RS's newest full release) and `beta` (its newest of any kind). `evr-docker runtime use TAG`,
Enter on the Echo-RS screen or a rollback keeps the servers on one version until you pick a channel again.

## Alerts and metrics

A small background service on the host (dashboard: `m` → Discord alerts and the background service, or
`sudo evr-docker agent install`) runs the update checks above, and:

- **Discord alerts.** Enter a webhook URL in the same dashboard form (or `evr-docker agent webhook https://discord.com/api/webhooks/…`)
  and a test message is sent. You then get
  alerts when a server stops on an error, keeps restarting, stays down or recovers, and when
  an update is rolled out or rolled back.
- **Prometheus metrics** on `127.0.0.1:9469/metrics`: `evr_server_up`, `evr_server_state`, `evr_server_sessions_total`,
  `evr_server_restarts_total`, `evr_server_registrations_total`, `evr_server_runtime_info`.

## Doing it yourself

Nothing here requires `evr-docker` at run time.

- `m` → Write a docker-compose file (or `evr-docker export compose`) writes a plain compose file. The image `ghcr.io/marshmallow-mia/echovr-server` is
  configured only through environment variables (`evr-supervisor -h` lists them). It brings its own
  Echo-RS; mount a writable directory at `/home/container`, which also keeps the sign-in, and open the link in its log
  (or set `EVR_DISCORD_ID` and `EVR_PASSWORD`). The compose file reads a stored password from `secrets.env` and needs Docker Compose 2.30 or newer.
- `/etc/evr-docker/config.yaml` can be edited by hand. `evr-docker config edit` validates it, and `server apply` applies it.

## Moving from v1

The old setup (`run.sh`, `install.sh`, cron `echo_update.sh`) is kept on the [`v1`](https://github.com/marshmallow-mia/Echo-VR-Server-on-Docker/tree/v1) branch.

`sudo evr-docker` finds a v1 installation on first start and offers to move it (later: `m` → Move a v1 installation).
The same with commands:

```sh
sudo evr-docker migrate detect
sudo evr-docker migrate run
```

The old servers are replaced, not taken over: evr-docker removes the old containers and creates a new server for each on
the same port. Each new server shows its own link to approve (`c` in the dashboard). The game files are not needed any more. The old update cron job is disabled.

Once the new servers run:

- The old logs (`ready-at-dawn-echo-arena/logs/`) are moved to `/srv/echovr/logs/v1/`. You can also keep them where
  they are or delete them.
- You are asked whether to delete the old scripts (`run.sh`, `scripts/`, … and the cron job), the old
  `ready-at-dawn-echo-arena` image and the old game folder. Nothing is deleted unless you pick it and confirm.

`migrate run --logs move|keep|delete` and `--remove scripts,image,game` answer these up front; without `--remove`
it asks for each part, and `--yes` alone deletes nothing.

## Troubleshooting

- The doctor (`D`, or `evr-docker doctor`) checks Docker, LXC settings, disk, Echo-RS, the account, port conflicts and the public IP.
- A server **to approve** waits for you to open its link (`c` in the dashboard).
- A server in **failed** state shows the reason in the dashboard and in `server status`. Common ones:
  - `registration_failed`: EchoVRCE refused the server or did not take it in time; check the 1:1 port forward.
  - `sign_in`: EchoVRCE can't be asked for a link right now, or does not accept the stored Discord ID and password. Set them
    with `evr-docker account set`, or go back to links with `evr-docker account forget`.
  - `invalid_config`: the Echo-RS version it should run is not installed.
- A server that registers but gets no matches: the host account needs the server host role in a guild. The console says so.
- Under Proxmox LXC, Docker needs `nesting=1,keyctl=1`.

## Building

```sh
go test ./...
go build ./cmd/evr-docker ./cmd/evr-supervisor
docker build -f image/Dockerfile -t echovr-server:dev .
```

`pkg/` holds the shared packages, which the Pterodactyl product also uses: Echo-RS releases, the EchoVRCE
account, the supervisor, status, metrics, alerts, updates and TUI widgets.

## License

GNU General Public License v3.0. Echo VR is property of Meta / Ready At Dawn and is not included or needed.
[Echo-RS](https://github.com/echo-vrce/Echo-RS) comes with its own licence, which the image and each installed release include.
