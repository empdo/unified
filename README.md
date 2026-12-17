# unified

One program that finds, downloads and files movies and TV episodes.

It does in one program what Sonarr, Radarr, a torrent client, Bazarr and
Jellyseerr do together. It is torrents only: there is no Usenet.

End to end, it:

1. keeps a library of the movies and shows you want, and knows which
   episodes have aired;
2. finds releases through Torznab indexers, such as the ones in Prowlarr,
   by reading their RSS feeds and by searching them;
3. ranks the releases by quality profile (resolution, language, codec, HDR,
   size, seeders) and picks the best;
4. downloads it with its own BitTorrent client, bound to a WireGuard VPN, so
   no torrent traffic leaves any other way;
5. hardlinks the finished files into the movie and TV folders, named the way
   Jellyfin expects, and keeps seeding them;
6. fetches subtitles and tells Jellyfin about the new files;
7. takes requests from Seerr apps (mako, Streamyfin and others) and follows
   Trakt and TMDB lists, adding what is on them.

It has a web UI and a command line, and runs as a Docker image.

## Features

- Library with posters, a page per movie or show, a calendar of airing
  episodes, and a history of what happened.
- Searches by TheTVDB, IMDb or TMDB id, reads RSS feeds every 5 minutes,
  handles anime numbering and season packs.
- Quality profiles with size limits and upgrades (WEB to BluRay, SDR to HDR,
  1080p to 2160p), and checks for fakes and upscales.
- Embedded BitTorrent client: uTP first, speed limits, queues, seeding by
  ratio or time, seeding rules per private tracker.
- Play a movie or episode while it downloads, in VLC, mpv, Infuse or Kodi:
  what the player needs next is downloaded first.
- VPN binding: if the tunnel drops, traffic stops instead of leaking.
- Downloads on an SSD and the library on an HDD, with a limit on the
  download folder.
- Subtitles from OpenSubtitles.com and Subdl.
- Requests from Seerr apps, signed in with Jellyfin accounts, and for
  friends and family the web UI itself without its machinery, to ask for
  things, manage their seasons and withdraw, within a space limit per person.
- Jellyfin library updates, and TheTVDB season numbering for anime.
- Discover (TMDB) and lists (Trakt watchlists and lists, public TMDB lists).
- Sign in with Jellyfin accounts (admins get everything, everyone else what
  they need to ask for things to watch), a password, or OpenID Connect.
- Notifications (ntfy, Discord, any URL), and a command or URL run after
  each import.
- A backup of the database every day.

## Quick start with Docker

You need Docker with Compose, and a Mullvad WireGuard config file.

1. Put the WireGuard config at `config/wg0.conf`. Use a separate Mullvad
   device (key) from the one on your PC.
2. In `compose.yaml`, point the `/media` volume at a folder that holds
   downloads, movies and tv (one mount, so hardlinks work), writable by
   `PUID`/`PGID`.
3. Start it:

       docker compose up -d --build

4. Open http://localhost:8080 right away. The first visit asks you to set a
   password, or to go without one. Whoever opens it first chooses.
5. In Settings, add your TMDB key (free, from themoviedb.org).
6. Prowlarr runs alongside it, on port 9696. Add your trackers there, then in
   unified's Settings → Sources give Prowlarr's address
   (`http://prowlarr:9696`) and its API key. The indexers follow from there.
7. Add a movie or a show, or follow a list. unified does the rest.

Without `wg0.conf` the container refuses to start, unless `VPN=off` is set.
More in [Running in a container](docs/guide.md#running-in-a-container).

## Quick start from source

You need Go, and Node with pnpm. The web UI is built into the binary, so
build it first:

    pnpm -C ui install
    pnpm -C ui build
    go build -o unified .

Then:

    ./unified init                          # writes ~/.config/unified/config.toml
    $EDITOR ~/.config/unified/config.toml   # folders, and vpn_interface
    ./unified serve                         # http://127.0.0.1:8080

The config file holds only what unified needs to start: its folders, ports and
VPN interface. Then open the web UI and, under Settings, add your TMDB key and
an indexer; settings made there are kept in unified's database. `serve` keeps
running: it downloads, imports and seeds. To reach it from other devices use
`--addr 0.0.0.0:8080`, and set a password on the first visit.
`./unified add movie blade runner 2049` adds a movie from the terminal.

## Documentation

Everything else is in [docs/guide.md](docs/guide.md):

- [Getting started and signing in](docs/guide.md#getting-started-and-signing-in):
  [password](docs/guide.md#password), [OIDC](docs/guide.md#signing-in-with-oidc),
  [Jellyfin accounts](docs/guide.md#signing-in-with-jellyfin-accounts)
- [Indexers and searching](docs/guide.md#indexers-and-searching)
- [Which release is chosen](docs/guide.md#which-release-is-chosen) and
  [quality profiles](docs/guide.md#quality-profiles-sizes-and-upgrades)
- [Downloads, failures and the blocklist](docs/guide.md#downloads-failures-and-the-blocklist)
- [Seeding](docs/guide.md#seeding), [VPN](docs/guide.md#vpn) and
  [sharing the network](docs/guide.md#sharing-the-network)
- [Storage and disk limits](docs/guide.md#storage-and-disk-limits)
- [Subtitles](docs/guide.md#subtitles)
- [Requests from Seerr apps and space limits](docs/guide.md#requests-from-seerr-apps-and-space-limits)
- [Jellyfin updates and TheTVDB numbering](docs/guide.md#jellyfin-updates-and-thetvdb-numbering)
- [Lists and Discover](docs/guide.md#lists-and-discover)
- [Calendar and history](docs/guide.md#calendar-and-history)
- [After-import hooks and notifications](docs/guide.md#after-import-hooks-and-notifications)
- [Logs](docs/guide.md#logs-and-memory) and
  [backups and restoring](docs/guide.md#backups-and-restoring)
- [Movies and shows you already have](docs/guide.md#movies-and-shows-you-already-have)
- [The command line](docs/guide.md#the-command-line)
- [Building and developing](docs/guide.md#building-and-developing)
- [Configuration reference](docs/guide.md#configuration-reference) and
  [environment variables](docs/guide.md#environment-variables)
