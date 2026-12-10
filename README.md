# unified

One program that finds, downloads and files movies and TV episodes:
a library, Torznab search, release ranking, an embedded BitTorrent client
and a hardlinking importer, with a terminal interface and a web UI.

## Web UI

    ./unified serve                      # http://127.0.0.1:8080
    ./unified serve --addr 0.0.0.0:8080  # reachable from other devices; set up on first visit, see below

`serve` keeps running: it downloads, imports and seeds. Every 5 minutes it
reads each indexer's RSS feed, its newest releases (often only the last 20),
and grabs from it what is wanted. Anything that becomes wanted (added,
requested, or an episode that has just aired) is searched for at once. When
a search finds nothing to grab, that item is searched again after 3 hours,
then 6, then 12, then once a day, so a long list of missing titles doesn't
wear out the indexers; the count starts again whenever it becomes wanted anew
or a download of it fails. "Search now" on the Library and Downloads pages
searches for everything wanted, whenever it was last searched. Searches run
alongside downloads and imports, one at a time. Don't run `unified run` at the
same time.

An indexer that can be searched by id, as most behind Prowlarr or Jackett
can, is searched for a show by its TheTVDB id (or IMDb id) with the season
and episode, and for a movie by its IMDb id (or TMDB id), which finds
releases however they spell the title. Only when that finds nothing is it
searched by the title and its other names. What an indexer can be searched
by is asked once every 12 hours, and anew when it is tested in the settings.

Fansubs of anime number episodes from the start of the show, with no season
("[SubsPlease] Frieren - 28"). An episode is matched by that absolute
number too: TheXEM's where it has one, else its place in the show. When
neither id nor season and episode find anything, an indexer is also searched
for the title and that number ("Frieren 28").

The UI has the library with posters, a page per movie or show, search, the
releases found for anything (Grab downloads one of them yourself, even one
the ranking rejected), downloads with progress, and settings.

Discover browses TMDB's trending, popular, top rated and upcoming movies and
shows. Under Discover → Lists, follow a Trakt watchlist, a Trakt list or a
public TMDB list: what is on it is added to the library, and with the list's
setting downloaded, now and again every six hours. Something removed from the
library is not added back by the next sync. Trakt needs `trakt_client_id`, the
Client ID of a free API app from https://trakt.tv/oauth/applications/new.

History keeps what happened: what was added, grabbed (from which indexer),
imported, failed and why, deleted and removed, also for movies and shows no
longer in the library. Each movie or show's page shows its own.

Calendar lists the episodes of your shows by the day they air, six weeks at
a time starting a week back, with what became of each: wanted, downloading,
in the library. Earlier and Later move six weeks back or on; today is
highlighted. Episodes are numbered as on the show's page. It is also
`GET /api/calendar?from=2025-01-31&to=2025-03-13`. Movies are not on it, as
unified does not keep when they are released.

The Downloads page shows how much has been downloaded and uploaded in all,
and since unified started, and what is moving right now; while anything
downloads or uploads, its speed is also shown next to the tabs.

### Subtitles

Like Bazarr, unified finds subtitles for what is in the library. Under
Settings → Subtitles, choose the languages (`sv, en`) and set up the sites:
OpenSubtitles.com, which is tried first, needs an API key (a free "consumer"
at opensubtitles.com) and an account to download, about 20 a day for free;
Subdl, a free API key from subdl.com, is used when OpenSubtitles has nothing
or no downloads left.

Subtitles are looked for right after something is imported, and again once a
day while a language is missing (up to 60 movies and episodes every six
hours). The best match is saved next to the video as `Movie (2020).sv.srt`:
one made for the very same file (by its OpenSubtitles hash) first, then one
for the same release group and source, and plain over SDH. Subtitles in other
encodings are saved as UTF-8. Languages a video already has count, in a file
next to it or as a track inside an MKV; forced subtitles, which only cover
lines in another language, don't.

Each movie and episode shows its languages; under Subtitles you can search
and pick one yourself, delete one, or find the missing ones now, and a show's
page finds them for every episode at once.

### Password

The first time the web UI is opened from the network (as with
`--addr 0.0.0.0:8080`, and in the container), it asks how to sign in: set a
password, or use unified without one. Whoever opens it first chooses, so open
it right after the first start; the log says so until it is done. The
password is kept as an Argon2id hash in unified's database, never as text.
After that, the web UI asks for it on a sign-in page and stays signed in for
30 days; Settings → Login changes or removes it, and signs out. Scripts can
send it with HTTP basic auth (any user name). Forgot it? `unified password`
sets a new one from a terminal (`docker exec -it unified unified password`),
and `unified password --none` takes it away.

Without a password, unified only answers at its IP address, `localhost` or a
local name (`nas`, `nas.local`, `*.lan`, `*.home.arpa`), so a web page can't
reach it by pointing a public name of its own at it (DNS rebinding). Run only
on this machine (127.0.0.1, the default), it works at `localhost` before
anything is chosen, as it always did. `/health` and the Seerr API work either
way. If something in front of unified already decides who gets in, such as a
proxy that signs people in, or Home Assistant, set `allow_no_password = true`
(or `UNIFIED_ALLOW_NO_PASSWORD=true`) to serve it without a password at any
name.

A `password` still in the config, as earlier versions kept it, is taken over
at the next start, hashed, and removed from the file. `UNIFIED_PASSWORD` is
taken over too, and sets the password each start while it is set.

After 10 wrong passwords in a row from one address, unified checks only one
every 5 seconds from it, answering the rest with 429 Too Many Requests; right
passwords never count. Jellyfin passwords given to the Seerr API count the same
way. Behind a reverse proxy all clients come from the proxy's address, so
while someone there guesses, everyone behind it waits too.

Pages on other sites can't make the web UI change anything: its API refuses
POST, PUT, PATCH and DELETE requests that the browser says came from another
site. Scripts send no such headers and are not affected, but must send JSON
bodies with `Content-Type: application/json` (as `curl --json` does).

### Signing in with OIDC

Instead of the password, the web UI can sign in through an OpenID Connect
provider such as Pocket ID, Authelia, Authentik or Keycloak. Register unified
there as a confidential client with the redirect URI
`https://<unified's address>/auth/callback`, then fill in `[oidc]` in the
config file: `issuer`, `client_id` and `client_secret`. Opening unified then
goes to the provider, and back once signed in; a sign-in lasts 30 days.
`users` limits who may sign in, by email or user name. Leave it empty only
when the provider itself decides who may use unified, never with one anyone
can sign up at, such as Google.

With OIDC set up the password no longer works, also not for scripts. The
Seerr API keeps signing in with Jellyfin, and `/health` stays open. If
unified can't tell the address it is opened at, behind some proxies, set
`redirect_url`.

### Requests from mako, Streamyfin and other Seerr apps

unified answers the part of Seerr's API that apps use to search and request,
so an app made for Seerr or Jellyseerr can request from unified directly.
Set `jellyfin_url` (Settings → Jellyfin) to your Jellyfin server, then in the
app enter unified's address (`http://host:8080`) where it asks for Seerr, or
put it in the Streamyfin plugin's Seerr URL. People sign in with their
Jellyfin account, by password or Quick Connect, as with Seerr.

A request adds the movie, or the asked-for seasons, to the library as wanted,
and unified searches for it at once; it is approved right away. Everything
wanted in the library shows in the apps as requested, also what was added in
the web UI or from a list, with download progress. Jellyfin admins can
withdraw a request, which stops its downloads and removes it from the library
if nothing of it is there yet. Specials and 4K requests aren't supported.

Request quotas work as in Seerr: `[requests]` in the config (Settings →
Jellyfin) limits how many movies and how many seasons of shows each person may
request within a number of days, for example `movie_limit = 5` with
`movie_days = 7`; 0 is no limit. The same page gives a person limits of their
own, and shows what each has used. A request over the limit is refused with
"Movie Quota exceeded." or "Series Quota exceeded."; Jellyfin admins have no
limits. A show counts the seasons the request adds. Apps read their quota from
`/api/v1/user/{id}/quota`, and requests show who made them.

Apps on phones and TVs need nothing more. A web app on another site, such as
mako in a browser, also needs its address in `seerr_origins`, for example
`seerr_origins = ["https://mako.example.com"]`. Browsers only let a page on
another site read the API's answers, and stay signed in to it, when unified
allows its origin, and unified allows only those listed: otherwise any page
someone signed in visits could act in their name. Staying signed in that way
also needs unified to be opened over HTTPS.

This API does not use the web UI's password; without `jellyfin_url` it is off.

### Jellyfin library updates

With a Jellyfin API key (Jellyfin: Dashboard → API Keys; unified: Settings →
Jellyfin), unified tells Jellyfin about the movies, episodes and subtitles it
adds and the files it deletes, so they show up at once rather than at
Jellyfin's next scan. Jellyfin often sees the files under other paths than
unified does, inside its own container: unified matches its movie and TV
folders to Jellyfin's movie and show libraries (the only one of its kind, or
the one with the same folder name) and has Jellyfin scan just the changed
folder. When it can't tell where a change is, Jellyfin scans all its
libraries. Test, next to the key, shows what it found.

### Logs

unified logs what it does to its output, which in the container is the
container's log (`docker logs unified`), one line each:
`2026-12-10 14:03:12 WARN  could not send a notification: …`. `log_level` in
the config (or `UNIFIED_LOG_LEVEL`) picks how much: `debug`, `info` (the
default), `warn` for only what went wrong, or `error`. `log_format = "json"`
writes a JSON object a line instead, for log collectors. The Downloads page's
Activity list shows the latest lines, whatever the level.

### After import

So other tools can act on a new file, for instance to set its default audio
and subtitle tracks, unified can run a command or call a URL for each file it
imports. `on_import_command` runs with `/bin/sh -c` and gets the details in
environment variables: `UNIFIED_EVENT` (`import`, or `upgrade` when it
replaced a file), `UNIFIED_PATH`, `UNIFIED_PREVIOUS_PATH`,
`UNIFIED_MEDIA_TYPE`, `UNIFIED_TITLE`, `UNIFIED_YEAR`, `UNIFIED_TMDB_ID`,
`UNIFIED_SEASON`, `UNIFIED_EPISODE`, `UNIFIED_TVDB_SEASON`,
`UNIFIED_TVDB_EPISODE`, `UNIFIED_EPISODE_TITLE`, `UNIFIED_RELEASE`,
`UNIFIED_ORIGINAL_LANGUAGE` and `UNIFIED_PROFILE`. Because it runs with
unified's rights, only the config file sets it; the web UI shows it read-only.
`on_import_url` (also in Settings → Notifications) gets the same data as JSON
in a POST, with camelCase keys. Both run in the background, the command for at
most 10 minutes and the call for 30 seconds; a failure is logged and nothing
more.

### Which release is chosen

Releases of an accepted resolution, size and seeder count are ranked by
resolution, then a preferred language (Settings → Quality: releases naming
it, as NORDiC, SWEDiSH or Swesub do, often have subtitles or audio in it),
then the preferred codecs, then HDR (HDR10, HDR10+ or HLG), then whether it
is a PROPER or REPACK, then seeders. Dubbed releases rank last unless that
is turned off. Never chosen by themselves: cinema copies and screeners (CAM, TS,
TC, SCR and their HD forms, workprints), remuxes, and Dolby Vision without
HDR (`DV`/`DoVi` in the name and no `HDR`), which screens without Dolby
Vision show with wrong colours. Unified looks for a film before it is out,
so cinema copies would otherwise turn up first. The releases page shows why
a release was turned down; Grab still takes it if you want it.

When two or more episodes of a season are wanted and all of the season has
aired, a season pack is looked for first, also when the rest of the season
is in the library already: older seasons are often to be had only as packs,
and one search for the pack takes the place of one per episode. The same
goes for the RSS feeds. From a pack grabbed for part of a season only the
wanted episodes' files are downloaded, once its file list is known, and only
they are imported; the episodes in the library stay as they are. A pack's
size is judged against the limit for every episode of the season (see the
size limits below), wanted or not, so its episodes are held to the size
episodes one by one are. When no pack will do, the episodes are searched one
by one.

Once a torrent's file list is known, before anything is downloaded, one
with a program or script in it (`.exe`, `.lnk`, `.scr` ...), or no video but
archives or samples, is given up on and blocklisted: fakes on public
trackers look like that. A PROPER or REPACK of something downloaded in the
last two weeks, from the same group in the same resolution and source,
replaces it when it turns up in an RSS feed.

A release that fails is blocklisted, and the next best one is tried. One
that failed for want of peers (no metadata, no seeders, or stalled) is let
go after a week, as peers come and go; a fake, one with nothing wanted in it,
and one marked as failed stay until removed. The Downloads page lists the
blocklist with each release's reason and how long it stays, and removes
releases from it.

### Quality profiles

Each movie and show has a quality profile: its resolutions, most preferred
first, and the largest releases it takes. There are two to begin with,
**1080p** (the resolutions and sizes under `[quality]`) and **4K HDR**
(2160p, else 1080p). The first is the default. Pick one when adding a title
or change it on its page; a change applies to what it downloads from then on.
Profiles are edited under Settings → Quality, or as `[[profile]]` blocks in the
config. A profile can upgrade until a resolution: 4K HDR does until 2160p, so
a movie that came in 1080p is replaced when a 2160p release turns up. It
can also upgrade within a resolution: with `upgrade_to_bluray` a WEB file is
replaced by a BluRay release (not a remux) and with `upgrade_to_hdr` a file
without HDR by an HDR one; 4K HDR has the latter on. Both are checkboxes
under Settings → Quality. Preferred codecs and the minimum seeders apply to every profile.

Sizes can be limited per movie or episode in GB (`max_movie_gb`,
`max_episode_gb`), or per minute of runtime in MB (`max_movie_mb_per_minute`,
`max_episode_mb_per_minute`), so that a 20 minute episode gets a smaller limit
than a 70 minute one. TMDB gives the runtimes; they are stored when a title is
added, and looked up in the background at start for those added before. A
season pack's limit is the sum over its episodes, each with its own runtime,
or the show's general episode runtime when TMDB has none for it. Where a size
per minute is set and the runtime is known it decides and the size in GB is
ignored; otherwise the size in GB applies. 0 means no limit of that kind.

Upscales are left alone. A release whose name says it is upscaled or regraded
(`Upscaled`, `AI.Upscale`, `Regraded` …) is never taken, nor a 2160p release
from a service that streams 1080p at most (Crunchyroll, HIDIVE …), nor any
release of a group under "Blocked release groups" (`blocked_groups`). A 2160p
release is taken only with a sign it was made in 4K: a 4K streaming service
(AMZN, NF, ATVP, DSNP, MAX …) or a UHD BluRay as its source, or a second group
with it in 2160p too; one that has such a sign ranks above the preferred codec.
"Take any 2160p release" (`allow_unverified_4k`) turns that check off.

Files already in the library can move to a profile's quality too: next to
the profile, and per season, "Replace … with 2160p" wants them again. Only a
release in a more preferred resolution than the file's, or a better one in
the same resolution when the profile upgrades to BluRay or HDR, is taken (the file's
resolution comes from the release it was, else from an MKV's video track),
and the file stays until the better one is imported. "Keep this file" stops
looking.

Through the Seerr API, `profileId` in a request picks a profile (numbered from
1, as `/api/v1/service/radarr/0` lists them) and `is4k` the first one
preferring 2160p.

### Seasons as TheTVDB has them

TMDB keeps much anime in one long season that TheTVDB, and releases, split:
Frieren is one season of 38 episodes on TMDB, two of 28 and 10 on TheTVDB.
TheXEM, which unified already asks how releases number a show's episodes,
also has TheTVDB's numbering, so no TheTVDB account is needed. Show pages
group episodes into TheTVDB's seasons, with TMDB's number beside those that
differ, and per season actions follow those seasons. How episode files are
named is a setting (Settings → Jellyfin, `episode_numbering`): `tmdb`
(Show - S01E29), as Jellyfin numbers episodes by default, or `tvdb`
(Show - S02E01), for Jellyfin with its TheTVDB plugin. Shows TheXEM does not
know are numbered alike on both.

### Movies and shows you already have

    ./unified scan                       # what the movie and TV folders hold that the library lacks
    ./unified scan --import              # add them, with the best TMDB match for each

or Library → "Find files already on disk", where each match can be checked
first. Each folder (or lone video file) in the movie folder is taken to be a
movie, each folder in the TV folder a show, best named `Title (Year)`;
episodes are told by names like `S01E02` or `1x02`, or `Season 01/Episode 2`.
Files stay where they are and count as in the library, so they aren't
downloaded again. Nothing else of what is added is wanted, unless you ask
for what has no file (`--want-missing`).

The Storage tab shows what the download, movie and TV folders take, their
largest items, and the free space on their disks.
Nothing new is grabbed when it would leave less than `min_free_gb` free (20 GB
by default) where downloads go. With `notify_url` set (an ntfy topic, a
Discord webhook, or any URL that takes a plain text POST), unified sends a
message when something is imported, a download fails, the VPN drops, or disk
space runs low.

Finished downloads keep seeding until they have uploaded `seed_ratio` times
their size (0: no limit) or, with `seed_days` set, have seeded for that many
days, also after a restart: `serve` seeds them again, counting what they
uploaded before towards the ratio. With `seed_while_in_library` on, a download
whose files are hardlinked into the library, so seeding costs no extra space,
seeds without limit until that stops being true; the ratio and days then apply
to the rest. `min_seed_hours` holds every download back from stopping, by ratio
or days, before it has seeded that long. A download whose files
are gone from the download folder stops seeding. Private trackers' rules can
be set per indexer, with `seed_ratio` and `min_seed_hours` in its `[[indexer]]`
block or in Settings → Sources: they replace the global ones for what was
grabbed from that indexer, which each download remembers, also after a restart.
Such a download is never stopped before its minimum hours, then stops once it
reaches the ratio (`seed_days` still applies). With `seed_ratio = 0` and
`min_seed_hours = 72` it stops when the 72 hours are up, whatever its ratio.
A setting left out uses the global one, and so does a download from an
indexer that was renamed or removed, or chosen by hand without its indexer
known. Indexers,
the TMDB key, quality rules and the password can be changed there and apply
at once. Saving edits the config file in place: your comments, blank lines and
the order of the settings stay, and only the settings that changed are
touched. If the file is in a form that cannot be edited that way, it is
written afresh instead and loses its comments; the log says so.

## Build

The web UI is a React app in `ui/`, built into the binary, so build it first:

    pnpm -C ui install
    pnpm -C ui build
    go build -o unified .

While working on the UI, run `./unified serve` and `pnpm -C ui dev`, and open
the address Vite prints; API calls are forwarded to the running server.

## Use

    ./unified init                       # writes ~/.config/unified/config.toml, then edit it
    ./unified add movie blade runner 2049
    ./unified add show severance -s 2    # -s season, -e episode; without them, everything
    ./unified list                       # library; `unified list <id>` for a show's episodes
    ./unified search 1                   # see how releases are ranked, grabs nothing
    ./unified run                        # search, download and import everything wanted

`unified run` exits when all downloads are imported; `unified run --seed` keeps
seeding until Ctrl-C, picking up what was seeding before. Interrupted
downloads resume on the next run.

## Backups

The state of unified, what is in the library, what is wanted, the history, is
one SQLite file, `unified.db` in `data_dir`. Once a day, while unified runs,
it writes a copy of it to the `backups` folder there, as
`daily-<date>-<time>.db`, and deletes the oldest until `backup_keep` of them
(7 by default) remain. 0 turns backups off. Before an upgrade changes the
database's schema, it also makes a copy named for the version the database
was at, `before-v<version>-<date>-<time>.db`, of which the last three are
kept; if the copy cannot be made, the database is left as it is and unified
does not start. The System tab shows when the last backup was made.

To restore one, stop unified, put the backup in place of `unified.db` and
delete `unified.db-wal` and `unified.db-shm` next to it, which belong to the
database they were made with, then start unified:

    cp data/backups/daily-20261210-030000.db data/unified.db
    rm -f data/unified.db-wal data/unified.db-shm

A restored backup from an older version is brought up to date when unified
starts. Backups hold the library and history, not the downloads, the
library's files or `config.toml`.

## History

The history, the log of what was added, grabbed, imported, failed and
removed, would otherwise grow for as long as unified is used. Once a day,
events older than `history_days` (365 by default) are deleted from it; 0 keeps
it all, and anything else must be at least 30. Only the log is trimmed: the
library, what is wanted and the blocklist (which keeps its own reasons) are
not touched.

## Memory

`/api/debug/memory` (behind the login) tells where unified's memory goes:
the Go heap, the process's own memory, and its container's file cache, which
`docker stats` partly counts though the kernel frees it when memory runs
short, with the torrents and peer connections running.

## Downloads on an SSD, the library on an HDD

Put `download_dir` on the SSD and the movie and TV folders on the HDD.
Finished downloads are then copied to the library, in the background (shown
as importing), and seed from the SSD; once one stops seeding its copy there is
deleted, as the library has the file. With one disk for both, files are
hardlinked instead and nothing is deleted.

`max_download_gb` (Settings → Downloads) limits what the download folder
holds. When a new download would not fit, unified makes room: first the
copies of downloads that no longer seed, then by stopping seeding early, the
most uploaded first. It stops nothing when that would not make enough room.
With `wait_when_downloads_full`, as private trackers' ratio rules may call
for, new downloads wait for room instead. The Storage page shows the
folder's use against its limit.

## Sharing the network

Torrents can make the rest of a home network slow, mostly through a full
upload: the router's queues fill up and everyone's traffic waits behind the
torrents' (bufferbloat). unified keeps this down in a few ways:

- Outgoing peer connections prefer uTP, which backs off as soon as it sees
  delay building up. TCP waits two seconds for uTP to connect and is only
  used for peers without uTP. Incoming TCP is still accepted. The downloads
  page shows how many connections use each.
- `max_download_kbps` and `max_upload_kbps` limit all torrents together, in
  KiB/s (1000 KiB/s is about 8 Mbit/s); 0 is no limit. An upload limit
  somewhat below your connection's upload speed helps the most.
  `alt_download_kbps` and `alt_upload_kbps` apply instead during
  `alt_schedule`, a daily window such as `"08:00-23:00"` (`"22:00-06:00"`
  runs past midnight). Changes in the settings apply at once.
- Only `max_active_downloads` torrents download at once and only
  `max_active_seeds` seed (3 each by default; 0 is no limit). The rest wait
  their turn, shown as queued; a queued download isn't added to the torrent
  client yet, so it makes no connections. Interrupted downloads go back in
  line on the next start.
- At most 30 connections per torrent, and `max_connections` (200 by default)
  shared among the running ones, so a home router's connection table doesn't
  fill up.

These help, but the real fix for bufferbloat is on the router: turn on SQM
(Smart Queue Management) with fq_codel or CAKE, as OpenWrt, OPNsense,
pfSense and many consumer routers offer, and set it a little below your
connection's real speeds. Then a full upload no longer slows everything
else down, whatever program causes it.

## VPN

Set `vpn_interface` in the config (the Mullvad app on Linux uses
`wg0-mullvad`) and all torrent traffic is bound to that interface: peers, DHT,
trackers and web seeds. If the interface is missing at startup, unified refuses to
start. If it goes down while running, traffic stops rather than using the
regular connection; torrents are paused and the web UI shows it. Searches and
metadata lookups don't use the VPN.

## Container

    docker compose up -d --build

See `compose.yaml`. Before starting:

- Put a Mullvad WireGuard config at `config/wg0.conf`. Use a separate
  Mullvad device (key) from the one on your PC: one key connected from two
  places at once makes both connections unreliable.
- Point the `/media` volume at a folder that holds downloads, movies and tv,
  writable by `PUID`/`PGID`.

On first start a `config/config.toml` is created. Open the UI on port 8080
right away: it asks you to set a password, or to go without one (see
[Password](#password)). Then add your TMDB key and indexers in the settings.

Prowlarr runs alongside it, on port 9696, with its data in `prowlarr/`. Add
trackers there, then add each one to unified as an indexer with the url
`http://prowlarr:9696/<id>/api` and Prowlarr's API key.

Only traffic from the tunnel's address goes through Mullvad, and only the
torrent engine uses that address. The web UI, Prowlarr and TMDB use the normal
network, and nothing outside the container is affected. Without `wg0.conf` the
container refuses to start, unless `VPN=off` is set.

The image builds for amd64 and arm64:

    docker buildx build --platform linux/amd64,linux/arm64 -t unified .

### Published image

Every push to the default branch and every version tag publishes a
multi-arch (amd64, arm64) image to `ghcr.io/<owner>/unified`. To use it
instead of building from source, in `compose.yaml` remove `build: .` and set:

    image: ghcr.io/<owner>/unified:latest

Tags: `latest` is the newest release, `X.Y.Z` and `X.Y` follow release tags,
`edge` is the newest commit on the default branch and `sha-<short>` is one
specific commit. To be able to roll back, pin a version (for example
`ghcr.io/<owner>/unified:1.4.2`) and change it back if an update misbehaves.

Releases are made with:

    git tag vX.Y.Z && git push --tags

For automatic nightly updates, point any image updater (Watchtower, Diun,
Renovate and the like) at the container; use `latest` or `edge` to follow
along, or a pinned tag if you want to approve updates yourself.

## Layout

    main.go                CLI
    run.go                 the runner and its loop: wanted -> downloading -> imported
    search.go              searching indexers and picking the best release
    downloads.go           starting, following, failing and importing downloads
    seeding.go             seeding until the seed ratio
    remove.go              removing, deleting and cancelling
    checks.go              free space, the VPN, and whether a release fits
    status.go              what the web UI shows of the runner
    scan.go                taking files already in the library folders into the library
    lists.go               following Trakt and TMDB lists
    queue.go               download and seeding slots, speed limits, connections
    storage.go             the download folder's limit, and its copies
    rss.go                 indexers' RSS feeds, and PROPERs
    indexers.go            backing off indexers that fail
    api.go, api_library.go JSON API for the web UI, and serving the built app
    seerr.go               Seerr-compatible API for requests from apps
    oidc.go                signing in to the web UI with OpenID Connect
    jellyfin_sync.go       telling Jellyfin about changed files
    subs.go                finding subtitles for the library
    ui/                    the web UI (React, TypeScript, Vite)
    Dockerfile, docker/    container image and its startup script
    internal/config        TOML config
    internal/store         SQLite library and download state, and its backups
    internal/tmdb          metadata lookups, browsing and lists
    internal/trakt         Trakt watchlists and lists
    internal/jellyfin      signing in with a Jellyfin account
    internal/subtitles     OpenSubtitles.com and Subdl, MKV subtitle tracks
    internal/xem           scene numbering and names from TheXEM
    internal/torznab       indexer search
    internal/release       release name parsing and ranking
    internal/engine        embedded torrent client; prefers uTP over TCP
    internal/importer      hardlink into the library
    internal/disk          free space and folder sizes
    internal/notify        notifications (ntfy, Discord, plain POST)
