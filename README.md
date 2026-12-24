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

It then downloads and verifies Echo-RS and starts the servers. **Each server prints a link the first time it starts:**
open it and approve the server with your EchoVRCE host account. The dashboard shows the links too. A link runs out after
5 minutes and the server then shows a new one; once approved, the server keeps its sign-in, so restarts don't ask again.

Run `evr-docker` again at any time to open the dashboard.

Updates of `evr-docker` itself and Echo-RS are under `U` in the dashboard (see
[Updates](#updates)). Each `evr-docker` version uses the image released with it
(`ghcr.io/marshmallow-mia/echovr-server:<version>`); after an update the servers move to it, each one after its current
match. Set `image:` in `config.yaml` to pin a different one.

Unattended:

```sh
sudo evr-docker init --servers 2 --regions euw
evr-docker account status      # each server's link to approve
# or: sudo evr-docker init --answers answers.yaml   (values may be ${ENV} references)
```

## Coming from 2.x (nEVR)

`sudo evr-docker update apply self` moves a host to 3.x. Your servers keep their names, ports, regions and guilds; each one
moves to Echo-RS after its current match.

- **Sign-in:** a server that signed in by a link takes that sign-in over. One that used the Discord ID and password, or
  whose old sign-in is no longer accepted, shows a new link: `evr-docker account status` lists them.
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
  instances/<name>/        each server's own files: sign-in, status.json, matches
/etc/evr-docker/config.yaml  settings (edit by hand or with evr-docker)
/etc/evr-docker/secrets.env  webhook (mode 0600)
```

- **`evr-supervisor`** runs inside each container. It signs the server in, starts Echo-RS, follows its log and status,
  and restarts it when it ends. When another version is wanted, the server takes no new match and switches once it is empty.
- **One sign-in per server.** Echo-RS renews the sign-in in `account.json` by itself, so two servers can't share one.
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
| `c` | sign-ins: which servers are signed in, the links to approve, `o` signs one out |
| `D` | doctor: checks of Docker, disk, Echo-RS, sign-ins, ports, public IP, with the key that fixes each |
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
evr-docker account sign-out NAME      sign a server in with another account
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
  Echo-RS; mount a writable directory at `/home/container` for the sign-in.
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
the same port. Each new server shows its own link to approve. The game files are not needed any more. The old update cron job is disabled.

Once the new servers run:

- The old logs (`ready-at-dawn-echo-arena/logs/`) are moved to `/srv/echovr/logs/v1/`. You can also keep them where
  they are or delete them.
- You are asked whether to delete the old scripts (`run.sh`, `scripts/`, … and the cron job), the old
  `ready-at-dawn-echo-arena` image and the old game folder. Nothing is deleted unless you pick it and confirm.

`migrate run --logs move|keep|delete` and `--remove scripts,image,game` answer these up front; without `--remove`
it asks for each part, and `--yes` alone deletes nothing.

## Troubleshooting

- The doctor (`D`, or `evr-docker doctor`) checks Docker, LXC settings, disk, Echo-RS, the sign-ins, port conflicts and the public IP.
- A server in **failed** state shows the reason in the dashboard and in `server status`. Common ones:
  - `registration_failed`: EchoVRCE did not take the server in time; check the 1:1 port forward.
  - `sign_in`: the server could not get a sign-in link from EchoVRCE; it tries again.
  - `invalid_config`: the Echo-RS version it should run is not installed.
- A server that registers but gets no matches: the host account needs the server host role in a guild. The console says so.
- A server in **approve code** state waits for its sign-in: open the link in the dashboard or in
  `evr-docker server logs NAME` and approve it with the host account.
- Under Proxmox LXC, Docker needs `nesting=1,keyctl=1`.

## Building

```sh
go test ./...
go build ./cmd/evr-docker ./cmd/evr-supervisor
docker build -f image/Dockerfile -t echovr-server:dev .
```

`pkg/` holds the shared packages, which the Pterodactyl product also uses: Echo-RS releases, the EchoVRCE
sign-in, the supervisor, status, metrics, alerts, updates and TUI widgets.

## License

GNU General Public License v3.0. Echo VR is property of Meta / Ready At Dawn and is not included or needed.
[Echo-RS](https://github.com/echo-vrce/Echo-RS) comes with its own licence, which the image and each installed release include.
