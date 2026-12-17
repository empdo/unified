# unified guide

unified finds, downloads and files movies and TV episodes: a library, Torznab
search, release ranking, an embedded BitTorrent client and a hardlinking
importer, with a web UI and a command line. This guide has the details. The
short version is in the [README](../README.md).

## Contents

1. [Getting started and signing in](#getting-started-and-signing-in)
   - [The web UI](#the-web-ui)
   - [Password](#password)
   - [Signing in with OIDC](#signing-in-with-oidc)
   - [Signing in with Jellyfin accounts](#signing-in-with-jellyfin-accounts)
2. [Indexers and searching](#indexers-and-searching)
3. [Which release is chosen](#which-release-is-chosen)
4. [Quality profiles, sizes and upgrades](#quality-profiles-sizes-and-upgrades)
5. [Downloads, failures and the blocklist](#downloads-failures-and-the-blocklist)
   - [Playing while it downloads](#playing-while-it-downloads)
6. [Seeding](#seeding)
7. [Sharing the network](#sharing-the-network)
8. [VPN](#vpn)
9. [Storage and disk limits](#storage-and-disk-limits)
10. [Subtitles](#subtitles)
11. [Requests from Seerr apps and space limits](#requests-from-seerr-apps-and-space-limits)
12. [Jellyfin updates and TheTVDB numbering](#jellyfin-updates-and-thetvdb-numbering)
13. [Lists and Discover](#lists-and-discover)
14. [Calendar and history](#calendar-and-history)
15. [After-import hooks and notifications](#after-import-hooks-and-notifications)
16. [Logs and memory](#logs-and-memory)
17. [Backups and restoring](#backups-and-restoring)
    - [When the database can't be written](#when-the-database-cant-be-written)
18. [Movies and shows you already have](#movies-and-shows-you-already-have)
19. [The command line](#the-command-line)
20. [Running in a container](#running-in-a-container)
21. [Building and developing](#building-and-developing)
22. [Configuration reference](#configuration-reference)
23. [Environment variables](#environment-variables)

## Getting started and signing in

### The web UI

    ./unified serve                      # http://127.0.0.1:8080
    ./unified serve --addr 0.0.0.0:8080  # reachable from other devices; set up on first visit, see below

`serve` keeps running: it downloads, imports and seeds. Only one of `serve`,
`run` and `get` can run at a time, as they share the torrent client's folder
and port; a second one stops at once with "another unified (serve, run or
get) is running". It knows by a lock on `unified.lock` in `data_dir`.

The UI has five tabs: Library (what is downloading now, the latest arrivals,
what you asked for when signed in with your Jellyfin account, and every movie
and show with its state), Discover, Calendar, Activity (downloads with
progress, history, the blocklist and the log) and Settings (including
Storage). Members, signed in with Jellyfin, get the first four, without the
machinery (see [below](#signing-in-with-jellyfin-accounts)). Each movie or show has a page, and the releases found
for anything can be listed (Grab downloads one of them yourself, even one the
ranking rejected). Press / anywhere to search. On a phone the tabs sit at the
bottom of the screen.

The Activity tab shows how much has been downloaded and uploaded in all,
and since unified started, and what is moving right now; while anything
downloads or uploads, its speed is also shown next to the tabs (on a
computer).

Indexers, the TMDB key, quality rules, sign-in and the rest of Settings are
kept in unified's database and apply at once when saved. The config file holds
only what unified needs to start, such as its folders and ports (see
[Configuration reference](#configuration-reference)); unified never writes it.
The System tab shows those, for reference.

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
and `unified password --none` takes it away. Both also turn
[OIDC](#signing-in-with-oidc) off, if it is on, unless Jellyfin accounts sign
in.

Without a password, unified only answers at its IP address, `localhost` or a
local name (`nas`, `nas.local`, `*.lan`, `*.home.arpa`), so a web page can't
reach it by pointing a public name of its own at it (DNS rebinding). Run only
on this machine (127.0.0.1, the default), it works at `localhost` before
anything is chosen, as it always did. `/health` and the Seerr API work either
way. If something in front of unified already decides who gets in, such as a
proxy that signs people in, or Home Assistant, set `allow_no_password = true`
(or `UNIFIED_ALLOW_NO_PASSWORD=true`) to serve it without a password at any
name.

A `password` still in the config file, as earlier versions kept it, and
`UNIFIED_PASSWORD` are taken over, hashed, at each start while they are set;
meanwhile Settings shows the password as set there and doesn't change it.
Delete it from the file (or the environment) once unified has started with it:
the hash stays, and Settings changes it from then on.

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
there as a confidential client (one with a secret; in Pocket ID, under OIDC
Clients) with the callback URL `https://<unified's address>/auth/callback`,
then fill in its issuer URL, client ID and secret under Settings → Login →
Single sign-on, which shows the callback URL to copy. Opening
unified then goes to the provider, and back once signed in; a sign-in lasts
30 days. Allowed users (`users`) limits who may sign in, by email or user
name. Leave it empty only when the provider itself decides who may use
unified, never with one anyone can sign up at, such as Google.

With OIDC set up the password no longer works, also not for scripts. The
Seerr API keeps signing in with Jellyfin, and `/health` stays open. If
unified can't tell the address it is opened at, behind some proxies or
under a path, set the redirect URL. Signing in with
Jellyfin accounts (below) changes what OIDC does.

Saving a new issuer under Settings first checks that the provider answers
there, and refuses it otherwise. Since a wrong client ID or secret would
still lock everyone out, the page asks before turning OIDC on, and the
browser that saved it stays signed in, so a mistake can be put right from
it. Changing the issuer or client ID, or taking someone off the allowed
users, signs out every other browser. Emptying the issuer and client ID
turns OIDC off: the password signs in again, or, without one, anyone on
your network gets in, which the page asks about first. Locked out?
`unified password --none` (or `unified password` for a new password) from
a terminal also turns OIDC off, in the database, which a running unified
takes within seconds; no restart is needed.

### Signing in with Jellyfin accounts

Everyone can sign in to unified with their Jellyfin account, at one address:
Jellyfin's admins get the whole web UI, everyone else, the members, the part
of it for asking for things to watch. Turn it on under Settings → Login once
`jellyfin_url` and `jellyfin_api_key` are set and Jellyfin answers; unified
needs the key to check on whoever signs in. Opening unified then goes to the
sign-in page, at `http://host:8080/signin/`: pick yourself and enter your
Jellyfin password, use Quick Connect, or single sign-on (below). Like
Jellyfin's login screen, the people listed there are shown to anyone who
opens the page; hide someone in Jellyfin ("Hide this user from login
screens") to leave them out here too. Signed in, everyone goes on to the
web UI, which shows each what they may use. Old links to `requests/`, the
page members had before, go to the sign-in page. Who is an admin follows Jellyfin,
checked once an hour as for the Seerr API: an admin who loses the rights in
Jellyfin loses them here within the hour. Signing out ends both sign-ins.

**What members may do.** In the web UI members may:

- look around: the library and each movie or show in it, the front page,
  Discover, the calendar, search, the history and what is downloading, and
  play something while it downloads;
- get a movie or show, or more seasons of a show in the library, within
  their [space limit](#requests-from-seerr-apps-and-space-limits), always
  in the default quality profile, choosing a show's seasons. What they get
  is theirs, as though asked for from a Seerr app;
- remove a movie, a show or a season, files and all, or stop a season, that
  only they asked for. What someone else, or you, wants too stays, and
  removing asks Jellyfin first;
- withdraw from what someone else, or you, wants too: a season, or all they
  asked for of a movie or show. Their request goes and no longer counts
  towards their space; nothing is deleted or stops, as it stays for the
  others. What only they asked for can't be withdrawn, only removed, so
  nothing is ever left that nobody asked for;
- find and add subtitles.

Everything else is for admins only, and unified refuses it to members
however it is asked, not only by hiding buttons: settings, deleting files
and subtitles, single episodes, quality profiles and upgrades, releases,
Search now, failing downloads, the blocklist, lists (which download by
themselves, past anyone's space limit), scanning, storage and the log.
Members don't see the log, where files are on disk, addresses with their
keys, or the VPN's details beyond whether it is up, nor who else asked for
what. The web UI's API says who is signed in at `GET /api/me`; removing
is `DELETE /api/media/{id}` (and `/seasons/{season}`), withdrawing
`DELETE /api/media/{id}/request` (and `/seasons/{season}/request`), which
never deletes anything and answers `{"done":"withdrawn"}`.

What an admin signed in with their Jellyfin account adds or wants in the web
UI is recorded as theirs, as for anyone who asks; admins have no space
limit, and may remove anything. With the password (or
without Jellyfin accounts) it is recorded as yours, the owner's, as is
everything added from lists and everything in the library from before.

The password, if there is one, still signs in, for scripts (basic auth) and
for when Jellyfin is down: the sign-in page links to it. Changing or
removing it keeps signing in with Jellyfin; without one, only Jellyfin
accounts get in, so keep one unless you never need a way in without
Jellyfin. Locked out? `unified password` from a terminal sets one and keeps
Jellyfin accounts on; `unified password --none` turns both off, and OIDC
too, at once. While it is
on, Settings won't clear the Jellyfin address or key. Turning it off goes
back to the password, or to none if there is none.

**Single sign-on.** People whom Jellyfin signs in through an OpenID Connect
provider, with Jellyfin's SSO plugin, have no Jellyfin password, so they
can't sign in here with one. Quick Connect works for them, if it is on in
Jellyfin's dashboard. Or register unified at the same provider as a client
of its own, and set it up under Settings → Login → Single sign-on as
[above](#signing-in-with-oidc): the
sign-in page then offers **Use single sign-on** (or **Sign in with Pocket
ID**, if you fill in the optional provider name), which goes to the provider
and back, and signs in as the Jellyfin account whose name is the provider's
`preferred_username` (as the SSO plugin names accounts), regardless of case.
Nobody without a Jellyfin account of that name, or one matched to it
(below), gets in, and the allowed
users still limit who may try.

Where someone's user name at the provider isn't their Jellyfin name, match
the two under **Matched names** (Settings → Login);
everyone else needs no line there. Names match regardless of case. A
Jellyfin account matched there is reached only from the names matched to
it, not by its own name, so nobody can take it by renaming themselves at
the provider. Saving a change to the list signs out the other browsers
signed in with Jellyfin accounts, as the matches they signed in by may
have changed. With Jellyfin accounts on, signing in
through OIDC no longer gives all of the web UI by itself: only Jellyfin's
admins get it, and everyone else what members may do.

`allow_no_password` makes no difference while this is on: everyone signs in.

## Indexers and searching

unified searches Torznab indexers: Prowlarr, Jackett, or trackers directly.

**From Prowlarr.** Under Settings → Sources, give Prowlarr's address (in the
container `http://prowlarr:9696`, otherwise such as `http://localhost:9696`) and
its API key (Prowlarr: Settings → General). "Test" checks them. unified then
keeps its indexers in step with Prowlarr's, when the settings are saved, with
"Sync now", and every 15 minutes:

- Only enabled torrent indexers are taken. Usenet indexers are skipped, as
  unified is for torrents.
- A new one comes in under Prowlarr's name, made different (Name (2)) if
  another indexer has that name. Its address is `<Prowlarr's address>/<id>/api`.
- An indexer is linked to Prowlarr's by Prowlarr's id (`prowlarr_id`). It keeps
  its name in unified once it is there, with its timeout and seeding rules, so a
  rename in Prowlarr changes nothing here: downloads and seeding rules follow an
  indexer by name. Its address and key are not editable; they follow Prowlarr's
  address and the key given for Prowlarr, so changing that key is one change, and
  applies at once. (The key is not copied into each indexer's settings, but
  taken from the connection when searching, so the searching code is the same
  for every indexer.)
- One that Prowlarr deleted or disabled is removed, logged as "removed the
  indexer X, which Prowlarr no longer has", and shown in Activity → History.
  Enabling it again in Prowlarr brings it back, as a new indexer.
- When Prowlarr can't be reached, says the key is wrong, or lists no indexers
  at all (as one starting up, or another Prowlarr the address points at by
  mistake), nothing is removed: the indexers already there keep working. The error shows in Settings →
  Sources, and in the log, once an hour for the same one.
- Where Prowlarr has paused an indexer after failures, Settings shows until
  when.
- An indexer added by hand, with no Prowlarr id, is never touched. One added by
  hand before, at that address (`<Prowlarr's address>/<id>/api`, the scheme, host,
  port and a trailing slash not mattering), is linked at the first sync rather
  than added twice, and keeps its name and settings.
- Taking Prowlarr's address or key away from the settings keeps the indexers,
  as ones added by hand, with the key they searched with.

**By hand.** Any Torznab indexer can still be added under Settings → Sources,
with a name, url and API key as in Sonarr and Radarr; for Prowlarr's the url is
`http://prowlarr:9696/<id>/api`. This is also how Jackett and trackers are
added. `timeout_seconds` is how long to wait for an answer (20 by default);
sites behind FlareSolverr can take a minute the first time, so give those 90
or so. A search asks all the indexers at the same time and takes as long as the
slowest of them; one indexer's own queries go one after another.

**RSS.** Every 5 minutes unified reads each indexer's RSS feed, its newest
releases (often only the last 20), and grabs from it what is wanted.

**Searches.** Anything that becomes wanted (added, requested, or an episode
that has just aired) is searched for at once. Searches run alongside
downloads and imports, one at a time. "Search now" on the Library and
Activity pages searches for everything wanted, whenever it was last
searched.

Searches ask all the indexers at the same time, so a search takes as long as
the slowest indexer and not the sum of them. The results are ranked the same
whichever answers first. The releases page shows each indexer's progress, and
its releases as soon as it answers. For that `GET /api/releases` answers a line
of JSON at a time, flushed as it goes, with `Cache-Control: no-store` and
`X-Accel-Buffering: no`, which nginx and Caddy pass on as it is written, also
under a path prefix. A proxy set to buffer responses makes the page wait and
show everything at the end.

**Search backoff.** When a search finds nothing to grab, that item is searched
again after 3 hours, then 6, then 12, then once a day, so a long list of
missing titles doesn't wear out the indexers. The count starts again whenever
the item becomes wanted anew or a download of it fails.

**Failing indexers.** An indexer that fails is left alone for a while: for as
long as Prowlarr says when it pauses an indexer itself, otherwise 5 minutes,
growing to at most 6 hours. This keeps a search round from asking a failing
indexer again for every item. The releases page leaves those alone too, and
says so per indexer, with the time it is asked again and an Ask anyway button
for that one search. An indexer that fails on the releases page is left alone
by the background search from then on, as if it had failed there.

**Search by id.** An indexer that can be searched by id, as most behind
Prowlarr or Jackett can, is searched for a show by its TheTVDB id (or IMDb id)
with the season and episode, and for a movie by its IMDb id (or TMDB id),
which finds releases however they spell the title. Only when that finds
nothing is it searched by the title and its other names. What an indexer can
be searched by is asked once every 12 hours, and anew when it is tested in the
settings.

**Anime.** Fansubs of anime number episodes from the start of the show, with
no season ("[SubsPlease] Frieren - 28"). An episode is matched by that
absolute number too: TheXEM's where it has one, else its place in the show.
When neither id nor season and episode find anything, an indexer is also
searched for the title and that number ("Frieren 28"). See also
[TheTVDB numbering](#jellyfin-updates-and-thetvdb-numbering).

Private trackers' seeding rules can be set per indexer, see
[Seeding](#seeding).

## Which release is chosen

Releases of an accepted resolution, size and seeder count are ranked by
resolution, then a preferred language (Settings → Quality: releases naming
it, as NORDiC, SWEDiSH or Swesub do, often have subtitles or audio in it),
then the preferred codecs, then HDR (HDR10, HDR10+ or HLG), then whether it
is a PROPER or REPACK, then seeders. Dubbed releases rank last unless that
is turned off (`avoid_dubbed`).

Never chosen by themselves: cinema copies and screeners (CAM, TS, TC, SCR and
their HD forms, workprints), remuxes, and Dolby Vision without HDR
(`DV`/`DoVi` in the name and no `HDR`), which screens without Dolby Vision
show with wrong colours. unified looks for a film before it is out, so cinema
copies would otherwise turn up first. The releases page shows why a release
was turned down; Grab still takes it if you want it.

Once a torrent's file list is known, before anything is downloaded, one with a
program or script in it (`.exe`, `.lnk`, `.scr` ...), or no video but archives
or samples, is given up on and blocklisted: fakes on public trackers look like
that.

A PROPER or REPACK of something downloaded in the last two weeks, from the
same group in the same resolution and source, replaces it when it turns up in
an RSS feed.

**Upscales** are left alone. A release whose name says it is upscaled or
regraded (`Upscaled`, `AI.Upscale`, `Regraded` ...) is never taken, nor a
2160p release from a service that streams 1080p at most (Crunchyroll, HIDIVE
...), nor any release of a group under "Blocked release groups"
(`blocked_groups`). A 2160p release is taken only with a sign it was made in
4K: a 4K streaming service (AMZN, NF, ATVP, DSNP, MAX ...) or a UHD BluRay as
its source, or a second group with it in 2160p too; one that has such a sign
ranks above the preferred codec. "Take any 2160p release"
(`allow_unverified_4k`) turns that check off.

## Quality profiles, sizes and upgrades

Each movie and show has a quality profile: its resolutions, most preferred
first, and the largest releases it takes. There are two to begin with,
**1080p** (1080p, else 720p) and **4K HDR** (2160p,
else 1080p). The first is the default. Pick one when adding a title or change
it on its page; a change applies to what it downloads from then on. Profiles
are edited under Settings → Quality.
Preferred codecs and the minimum seeders apply to every profile.

**Sizes.** Sizes can be limited per movie or episode in GB (`max_movie_gb`,
`max_episode_gb`), or per minute of runtime in MB (`max_movie_mb_per_minute`,
`max_episode_mb_per_minute`), so that a 20 minute episode gets a smaller limit
than a 70 minute one. TMDB gives the runtimes; they are stored when a title is
added, and looked up in the background at start for those added before. A
season pack's limit is the sum over its episodes, each with its own runtime,
or the show's general episode runtime when TMDB has none for it. Where a size
per minute is set and the runtime is known it decides and the size in GB is
ignored; otherwise the size in GB applies. 0 means no limit of that kind.

**Upgrades.** A profile can upgrade until a resolution (`upgrade_until`): 4K
HDR does until 2160p, so a movie that came in 1080p is replaced when a 2160p
release turns up. It can also upgrade within a resolution: with
`upgrade_to_bluray` a WEB file is replaced by a BluRay release (not a remux)
and with `upgrade_to_hdr` a file without HDR by an HDR one; 4K HDR has the
latter on. Both are checkboxes under Settings → Quality.

**Files already in the library** can move to a profile's quality too: next to
the profile, and per season, "Replace … with 2160p" wants them again. Only a
release in a more preferred resolution than the file's, or a better one in the
same resolution when the profile upgrades to BluRay or HDR, is taken (the
file's resolution comes from the release it was, else from an MKV's video
track), and the file stays until the better one is imported. "Keep this file"
stops looking.

**Through the Seerr API,** `profileId` in a request picks a profile (numbered
from 1, as `/api/v1/service/radarr/0` lists them) and `is4k` the first one
preferring 2160p.

## Downloads, failures and the blocklist

A release that fails is blocklisted, and the next best one is tried. One that
failed for want of peers (no metadata, no seeders, or stalled) is let go after
a week, as peers come and go; a fake, one with nothing wanted in it, and one
marked as failed stay until removed. Activity → Blocklist lists each release
with its reason and how long it stays, and "Allow again" takes releases off
it. On the command line, `unified fail <download-id>` blocklists a download
and looks for another release.

A torrent that was downloaded before, whatever became of it, is not grabbed
again by itself, also when it turns up under another name: one that failed,
or was a fake, would otherwise come back. Grab on the releases page still
takes it, as after its files were deleted: it downloads again under its old
entry, which keeps what it uploaded before. One still seeding stops seeding
to download again, and is done at once when its files are all still there.
One that is downloading, or waiting to, can't be grabbed twice.

Downloads queue: only `max_active_downloads` download at once, the rest wait
as queued (see [Sharing the network](#sharing-the-network)). Interrupted
downloads go back in line on the next start.

A finished download whose import fails, as when the library's disk is full,
keeps its slot, and what was not imported is tried again five minutes later.

**Season packs.** When two or more episodes of a season are wanted and all of
the season has aired, a season pack is looked for first, also when the rest of
the season is in the library already: older seasons are often to be had only
as packs, and one search for the pack takes the place of one per episode. The
same goes for the RSS feeds. From a pack grabbed for part of a season only the
wanted episodes' files are downloaded, once its file list is known, and only
they are imported; the episodes in the library stay as they are. A pack's size
is judged against the limit for every episode of the season (see
[sizes](#quality-profiles-sizes-and-upgrades)), wanted or not, so its episodes
are held to the size episodes one by one are. When no pack will do, the
episodes are searched one by one.

### Playing while it downloads

A movie or episode can be played before its download is done. On the
Activity tab, Play next to a download lists its video files, each with a
link. Open the link in a player that plays network addresses: VLC (Media →
Open Network Stream), mpv, Infuse, Kodi and others. For a season pack,
"Download playlist" gives all its episodes in one `.m3u` file.

What the player asks for is downloaded first, with what comes after it (16
to 256 MB, more the longer it plays on), and the rest of the torrent goes on
downloading as before, rarest first. A read of what isn't there yet waits for
it, so playback starts within seconds when the download is faster than the
video (a 1080p WEB release needs about 5 to 10 Mbit/s, a 4K remux much more).
The first and last 8 MB of every video are downloaded before the rest, as
soon as a download starts: players read both before they play, and again to
jump to a time, as they hold the file's header and its index. A jump ahead
then waits only for that part to come in, usually a few seconds, longer on a
slow swarm. What comes in is handed on at once rather than once its whole
piece is in and checked; should a peer send something wrong, the picture
glitches for a moment, but the file is still checked, and mended, before it
is imported. Files left out, as the unwanted episodes of a season pack, can't
be played.

A link works without signing in, since players can't: the long random part
in it is what lets them, so share it only with whom you would let play it.
It works for as long as the download is in the torrent client, also while it
seeds; once it is done and no longer seeds, play the file in the library
instead. Browsers play few of the files releases come as (no MKV), so the
links are meant for players rather than for opening in a browser.

**In Jellyfin.** With `strm_url` set (Settings → Jellyfin, "Play while
downloading"), a movie or episode shows in Jellyfin as soon as its download
starts, and can be played there, in every Jellyfin app, before it is done.
unified puts a `.strm` file in the library where the video will go, named as
it will be (`Show - S01E02.strm`), holding the link to play it; Jellyfin
plays such a file from its link. Once the download is imported the real file
takes its place. If the download fails or is cancelled, the `.strm` file is
removed, along with a folder made only for it. This happens also after a
restart. With a Jellyfin API key set, Jellyfin is told of each change at once.
Only what has no file in the library yet gets one: an upgrade plays the file
there until the better one is in.

`strm_url` is unified's address as seen from Jellyfin and from the devices
people watch on, such as `http://192.168.1.10:8080`. Jellyfin's apps
usually open the link in a `.strm` themselves and only go through Jellyfin
when it transcodes, so an address that works only inside Docker's network
(`http://unified:8080`) won't do. Anyone who can see the file's path in
Jellyfin (admins, under media info) or plays it can read the link. A
change applies to downloads that start from then on, and to those running
when unified next starts.

To Jellyfin the real file is a new item in place of the `.strm` one, so
where someone stopped watching the `.strm` may not carry over to it.

Jumping is quickest in apps that play the file as it is: Jellyfin Media
Player, Findroid, Infuse, Swiftfin and the like. A browser plays few of the
files releases come as (no MKV), so Jellyfin repackages them for it, "Direct
streaming" in its playback info. Then every jump starts Jellyfin's ffmpeg
anew, which opens the file again before it goes on, and takes a little
longer.

## Seeding

Finished downloads keep seeding until they have uploaded `seed_ratio` times
their size (0: no limit) or, with `seed_days` set, have seeded for that many
days, also after a restart: `serve` seeds them again, counting what they
uploaded before towards the ratio. With `seed_while_in_library` on, a download
whose files are hardlinked into the library, so seeding costs no extra space,
seeds without limit until that stops being true; the ratio and days then apply
to the rest. `min_seed_hours` holds every download back from stopping, by
ratio or days, before it has seeded that long. A download whose files are gone
from the download folder stops seeding. Only `max_active_seeds` seed at once;
the rest wait their turn.

**Per indexer.** Private trackers' rules can be set per indexer, with
`seed_ratio` and `min_seed_hours` in Settings → Sources: they replace the global ones for what was grabbed from that indexer,
which each download remembers, also after a restart. Such a download is never
stopped before its minimum hours, then stops once it reaches the ratio
(`seed_days` still applies). With `seed_ratio = 0` and `min_seed_hours = 72`
it stops when the 72 hours are up, whatever its ratio. A setting left out uses
the global one, and so does a download from an indexer that was renamed or
removed, or chosen by hand without its indexer known.

On downloads on an SSD with the library on an HDD, see
[Storage and disk limits](#storage-and-disk-limits).

## Sharing the network

Torrents can make the rest of a home network slow, mostly through a full
upload: the router's queues fill up and everyone's traffic waits behind the
torrents' (bufferbloat). unified keeps this down in a few ways:

- Outgoing peer connections prefer uTP, which backs off as soon as it sees
  delay building up. TCP waits two seconds for uTP to connect and is only used
  for peers without uTP. Incoming TCP is still accepted. Peer details on the
  Activity tab shows how many connections use each.
- `max_download_kbps` and `max_upload_kbps` limit all torrents together, in
  KiB/s (1000 KiB/s is about 8 Mbit/s); 0 is no limit. An upload limit
  somewhat below your connection's upload speed helps the most.
  `alt_download_kbps` and `alt_upload_kbps` apply instead during
  `alt_schedule`, a daily window such as `"08:00-23:00"` (`"22:00-06:00"` runs
  past midnight). Changes in the settings apply at once.
- Only `max_active_downloads` torrents download at once and only
  `max_active_seeds` seed (3 each by default; 0 is no limit). The rest wait
  their turn, shown as queued; a queued download isn't added to the torrent
  client yet, so it makes no connections. Interrupted downloads go back in
  line on the next start.
- At most 30 connections per torrent, and `max_connections` (200 by default)
  shared among the running ones, so a home router's connection table doesn't
  fill up.

These help, but the real fix for bufferbloat is on the router: turn on SQM
(Smart Queue Management) with fq_codel or CAKE, as OpenWrt, OPNsense, pfSense
and many consumer routers offer, and set it a little below your connection's
real speeds. Then a full upload no longer slows everything else down,
whatever program causes it.

## VPN

Set `vpn_interface` in the config (the Mullvad app on Linux uses
`wg0-mullvad`; `ip -br addr` while connected shows the name) and all torrent
traffic is bound to that interface: peers, DHT, trackers and web seeds. If the
interface is missing at startup, unified refuses to start. If it goes down
while running, traffic stops rather than using the regular connection;
torrents are paused and the web UI shows it. Searches and metadata lookups
don't use the VPN. A notification is sent when the VPN drops (see
[notifications](#after-import-hooks-and-notifications)).

In the container the entrypoint brings up the WireGuard tunnel from
`config/wg0.conf` and sets the interface itself, see
[Running in a container](#running-in-a-container).

## Storage and disk limits

Settings → Storage shows what the download, movie and TV folders take, their
largest items, and the free space on their disks, and the download folder's
use against its limit.

Nothing new is grabbed when it would leave less than `min_free_gb` free (20 GB
by default; 0 turns the check off) where downloads go. With `notify_url` set,
unified sends a message when disk space runs low.

Put `download_dir` and the movie and TV folders on the same filesystem and
files are hardlinked: the library and the seeding copy are one file. If they
aren't, files are copied.

**Downloads on an SSD, the library on an HDD.** Put `download_dir` on the SSD
and the movie and TV folders on the HDD. Finished downloads are then copied to
the library, in the background (shown as importing), and seed from the SSD;
once one stops seeding its copy there is deleted, as the library has the file.
With one disk for both, files are hardlinked instead and nothing is deleted.

`max_download_gb` (Settings → Downloads) limits what the download folder
holds. When a new download would not fit, unified makes room: first the copies
of downloads that no longer seed, then by stopping seeding early, the most
uploaded first. It stops nothing when that would not make enough room. With
`wait_when_downloads_full`, as private trackers' ratio rules may call for, new
downloads wait for room instead.

## Subtitles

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

Each movie and episode shows its languages; under Subtitles you can search and
pick one yourself, delete one, or find the missing ones now, and a show's page
finds them for every episode at once. New subtitles are reported to Jellyfin
(see [Jellyfin updates](#jellyfin-updates-and-thetvdb-numbering)).

## Requests from Seerr apps and space limits

unified answers the part of Seerr's API that apps use to search and request,
so an app made for Seerr or Jellyseerr, such as mako or Streamyfin, can
request from unified directly. Set `jellyfin_url` (Settings → Jellyfin) to
your Jellyfin server, then in the app enter unified's address
(`http://host:8080`) where it asks for Seerr, or put it in the Streamyfin
plugin's Seerr URL. People sign in with their Jellyfin account, by password or
Quick Connect, as with Seerr.

A request adds the movie, or the asked-for seasons, to the library as wanted,
and unified searches for it at once; it is approved right away. Everything
wanted in the library shows in the apps as requested, also what was added in
the web UI or from a list, with download progress. Jellyfin admins can
withdraw a request, which stops its downloads and removes it from the library
if nothing of it is there yet. Everyone else can withdraw their own request
for a title someone else wants too: it stays for the others, and no longer
counts towards their space. Specials and 4K requests aren't supported. (A
request's `profileId` and `is4k` still pick a profile, see
[quality profiles](#quality-profiles-sizes-and-upgrades).)

There are no request quotas. Instead each person can be given a space limit
(see **Space limits** below); apps that read their quota from
`/api/v1/user/{id}/quota` are told there is no limit. Requests show who made
them.

**Without an app.** For someone who doesn't use a Seerr app, send them
`http://host:8080/signin/`. They sign in with their Jellyfin account (see
[Signing in with Jellyfin accounts](#signing-in-with-jellyfin-accounts) for
the ways in) and use the web UI as a member: what they asked for comes first
in the library, under For you, with how much of their space it takes; they
search for a movie or show and press **Get it**, picking a show's seasons;
and on a title's page they ask for more seasons, **Remove** what only they
asked for, or **Withdraw** from what someone else wants too. Each says first
what happens to the files.

They can remove a movie, a show or a season, files and all, that only they
asked for: not what you, or an admin, added or asked for more of in the web
UI, nor what someone else requested too; from that they can withdraw.
Jellyfin admins can remove anything. Removing asks Jellyfin first, as
deleting files does below. Everything in the library before this was kept
counts as yours, and also as asked for by whoever had requested it.

This works whichever way you sign in yourself: with the password or OIDC as
the way in, people who sign in with Jellyfin on the sign-in page still get
the web UI as members (Jellyfin's admins among them too, as you chose
another way in for admins), and the password page links to the sign-in
page. [Signing in with Jellyfin accounts](#signing-in-with-jellyfin-accounts)
makes the sign-in page the way in to all of unified.

**Space limits.** Under Settings → Jellyfin each person can be given a space
limit in GB (there is no default; blank is no limit). Jellyfin's admins have
none, whatever is set. Every season they asked for counts in full, also when
someone else wants it too, and so do its downloads while they run, until they
withdraw from it, which frees the space at once. The
web UI shows them how much they use. At the limit they can't ask for
anything new (through the page, the web UI or a Seerr app), and what only
they, and others at their limits, want waits: unified doesn't search for it
or grab it until they remove or withdraw from something. What you or an admin want too never
waits. The people table shows what each person takes.

**Staying in step with Jellyfin.** A sign-in lasts 30 days, but once an hour
unified asks Jellyfin whether each signed-in person may still sign in, and
whether as an admin. A deleted or disabled account is signed out, and an
admin who lost the rights in Jellyfin loses them here too. Deleting files
always asks Jellyfin first, however recent the last check, and while Jellyfin
can't be reached nothing is deleted; other requests go on with the rights
people had. With `jellyfin_api_key` set, unified asks with that key. Without
it, unified keeps the Jellyfin session each sign-in opens and asks with it:
it shows in Jellyfin's Devices list as "unified", signing it out there signs
the person out of unified, and signing out of unified everywhere ends it.
Admins who signed in before unified kept these sessions, and have no API key
to be checked with, sign in again before they can delete files.

**Web apps on other sites.** Apps on phones and TVs need nothing more. A web
app on another site, such as mako in a browser, also needs its address in
`seerr_origins`, for example `seerr_origins = ["https://mako.example.com"]`.
Browsers only let a page on another site read the API's answers, and stay
signed in to it, when unified allows its origin, and unified allows only those
listed: otherwise any page someone signed in visits could act in their name.
Staying signed in that way also needs unified to be opened over HTTPS.

This API does not use the web UI's password; without `jellyfin_url` it is off.
(See the note on the default in the [reference](#configuration-reference).)

## Jellyfin updates and TheTVDB numbering

**Library updates.** With a Jellyfin API key (Jellyfin: Dashboard → API Keys;
unified: Settings → Jellyfin, `jellyfin_api_key`), unified tells Jellyfin about
the movies, episodes and subtitles it adds and the files it deletes, so they
show up at once rather than at Jellyfin's next scan. Jellyfin often sees the
files under other paths than unified does, inside its own container: unified
matches its movie and TV folders to Jellyfin's movie and show libraries (the
only one of its kind, or the one with the same folder name) and has Jellyfin
scan just the changed folder. When it can't tell where a change is, Jellyfin
scans all its libraries. Test, next to the key, shows what it found.

**Seasons as TheTVDB has them.** TMDB keeps much anime in one long season that
TheTVDB, and releases, split: Frieren is one season of 38 episodes on TMDB,
two of 28 and 10 on TheTVDB. TheXEM, which unified already asks how releases
number a show's episodes, also has TheTVDB's numbering, so no TheTVDB account
is needed. Show pages group episodes into TheTVDB's seasons, with TMDB's number
beside those that differ, and per season actions follow those seasons. How
episode files are named is a setting (Settings → Jellyfin,
`episode_numbering`): `tmdb` (Show - S01E29), as Jellyfin numbers episodes by
default, or `tvdb` (Show - S02E01), for Jellyfin with its TheTVDB plugin. Shows
TheXEM does not know are numbered alike on both.

**Names of folders and files** come from the `[naming]` patterns, see the
[reference](#naming). A show or movie already in a folder, as one found by a
scan, stays in it; so does a season.

## Lists and Discover

Discover browses TMDB's trending, popular, top rated and upcoming movies and
shows. Under Discover → Lists, follow a Trakt watchlist, a Trakt list or a
public TMDB list: what is on it is added to the library, and with the list's
setting downloaded, now and again every six hours. Something removed from the
library is not added back by the next sync. Trakt needs `trakt_client_id`, the
Client ID of a free API app from https://trakt.tv/oauth/applications/new (any
redirect URI works, for example `urn:ietf:wg:oauth:2.0:oob`).

## Calendar and history

**Calendar** lists the episodes of your shows by the day they air, six weeks at
a time starting a week back, with what became of each: wanted, downloading, in
the library. Earlier and Later move six weeks back or on; today is
highlighted. Episodes are numbered as on the show's page. It is also
`GET /api/calendar?from=2025-01-31&to=2025-03-13` (both dates included; a
window is at most a year, and without them it is today and four weeks on).
Movies are not on it, as unified does not keep when they are released.

**History** keeps what happened: what was added, grabbed (from which indexer),
imported, failed and why, deleted and removed, also for movies and shows no
longer in the library. Each movie or show's page shows its own.

Once a day, events older than `history_days` (365 by default) are deleted from
it; 0 keeps it all, and anything else must be at least 30. Only the log is
trimmed: the library, what is wanted and the blocklist (which keeps its own
reasons) are not touched.

## After-import hooks and notifications

**A command or URL per imported file.** So other tools can act on a new file,
for instance to set its default audio and subtitle tracks, unified can run a
command or call a URL for each file it imports. `on_import_command` runs with
`/bin/sh -c` and gets the details in environment variables, listed under
[environment variables](#environment-variables). Because it runs with unified's
rights, only the config file sets it; the web UI shows it read-only.
`on_import_url`, set in Settings → Notifications, gets the same data as JSON
in a POST, with camelCase keys. Both run in the background, the command for at
most 10 minutes and the call for 30 seconds; a failure is logged and nothing
more.

**Notifications.** With `notify_url` set (an ntfy topic, a Discord webhook, or
any URL that takes a plain text POST), unified sends a message when something
is imported, a download fails, the VPN drops, or disk space runs low.
Settings has a test button.

## Logs and memory

unified logs what it does to its output, which in the container is the
container's log (`docker logs unified`), one line each:
`2026-12-10 14:03:12 WARN  could not send a notification: …`. `log_level` in
the config (or `UNIFIED_LOG_LEVEL`) picks how much: `debug`, `info` (the
default), `warn` for only what went wrong, or `error`. `log_format = "json"`
writes a JSON object a line instead, for log collectors. Activity → Log
shows the latest lines, whatever the level. At `debug` the
torrent library's own lines show too, marked `lib=torrent`: peers, trackers
and the like, for when downloads misbehave.

Keys that travel in addresses are kept out of the log: an indexer's
`apikey`, a tracker's `passkey` and the like show as `REDACTED`, and of a
webhook, whose address is its secret, only the host is shown. Before
unified 2026-12-17 (the `dev` branch), errors fetching a `.torrent` could
show Prowlarr's API key; if your log has such lines, give Prowlarr a new
key (Settings → General) and put it in unified's indexers.

`/api/debug/memory` (behind the login) tells where unified's memory goes: the
Go heap, the process's own memory, and its container's file cache, which
`docker stats` partly counts though the kernel frees it when memory runs
short, with the torrents and peer connections running.

## Backups and restoring

The state of unified, what is in the library, what is wanted, the history, is
one SQLite file, `unified.db` in `data_dir`. Once a day, while unified runs, it
writes a copy of it to the `backups` folder there, as
`daily-<date>-<time>.db`, and deletes the oldest until `backup_keep` of them
(7 by default) remain. 0 turns backups off. Before an upgrade changes the
database's schema, it also makes a copy named for the version the database was
at, `before-v<version>-<date>-<time>.db`, of which the last three are kept; if
the copy cannot be made, the database is left as it is and unified does not
start. The System tab shows when the last backup was made.

To restore one, stop unified, put the backup in place of `unified.db` and
delete `unified.db-wal` and `unified.db-shm` next to it, which belong to the
database they were made with, then start unified:

    cp data/backups/daily-20261210-030000.db data/unified.db
    rm -f data/unified.db-wal data/unified.db-shm

A restored backup from an older version is brought up to date when unified
starts. Backups hold the library, the history and the settings made in the web
UI, not the downloads, the library's files or `config.toml`.

### When the database can't be written

If writing to `unified.db` fails while unified runs, as when the disk that
holds `data_dir` is full or another program keeps the database locked,
unified keeps running: the web UI, the Seerr API and the torrents already
running carry on. What failed is tried again every few seconds: nothing new
is grabbed, finished downloads wait as importing, and a download given up on
keeps running until each can be recorded. Grabbing or removing by hand
answers with the error meanwhile. Activity shows an error, the dateline says
"Database not saving", and `/health` answers 503, so the container shows as
unhealthy after three failed checks in a row; the log says what fails at
most once a minute for each kind of work. Once writes work again, all of it
goes on by itself, from where it stopped. Make room on that disk, or stop
whatever holds the database.

## Movies and shows you already have

    ./unified scan                       # what the movie and TV folders hold that the library lacks
    ./unified scan --import              # add them, with the best TMDB match for each

or Library → "Find files already on disk", where each match can be checked
first. Each folder (or lone video file) in the movie folder is taken to be a
movie, each folder in the TV folder a show, best named `Title (Year)`; episodes
are told by names like `S01E02` or `1x02`, or `Season 01/Episode 2`. Files stay
where they are and count as in the library, so they aren't downloaded again.
Nothing else of what is added is wanted, unless you ask for what has no file
(`--want-missing`).

## The command line

    ./unified init                       # writes ~/.config/unified/config.toml
    ./unified add movie blade runner 2049
    ./unified add show severance -s 2    # -s season, -e episode; without them, everything
    ./unified list                       # library; `unified list <id>` for a show's episodes
    ./unified search 1                   # see how releases are ranked, grabs nothing
    ./unified run                        # search, download and import everything wanted

`unified run` exits when all downloads are imported; `unified run --seed` keeps
seeding until Ctrl-C, picking up what was seeding before. Interrupted downloads
resume on the next run. `run` is for use without `serve`, and won't start
while `serve` runs. The other commands, such as `add`, `list` and `password`,
work beside a running `serve`.

The others, from `unified help`:

| Command | What it does |
|---|---|
| `init` | write a starter config file (refuses to overwrite one) |
| `serve [--addr host:port]` | run continuously with a web UI (default `127.0.0.1:8080`) |
| `add movie <title>` | add a movie to the library |
| `add show <title> [-s N] [-e N]` | add a show; limit to a season or one episode (`-e` needs `-s`) |
| `list [media-id]` | show the library, or one show's episodes |
| `rm <media-id>` | remove from the library (files are kept) |
| `scan [--import] [--want-missing]` | find movies and shows already in the library folders |
| `search <media-id> [season [ep]]` | show how releases are ranked, without grabbing |
| `run [--seed]` | grab, download and import everything wanted |
| `downloads` | list downloads |
| `fail <download-id>` | blocklist a download and look for another release |
| `password [--none]` | set the web UI's password, or let it go without one; also turns OIDC off at once, unless Jellyfin accounts sign in |
| `parse <release name>` | show how a release name is parsed |
| `get <magnet or .torrent url>` | download a single torrent, nothing else |

The config file is read from `$UNIFIED_CONFIG`, else
`unified/config.toml` in the user's config directory
(`~/.config/unified/config.toml` on Linux). It holds only the folders, ports
and other settings needed to start; the TMDB key, indexers and the rest are
set in the web UI (`unified serve`), which the commands then use too.
`unified password` is the way in when the web UI shuts you out.

## Running in a container

    docker compose up -d --build

See `compose.yaml`. Before starting:

- Put a Mullvad WireGuard config at `config/wg0.conf`. Use a separate Mullvad
  device (key) from the one on your PC: one key connected from two places at
  once makes both connections unreliable.
- Point the `/media` volume at a folder that holds downloads, movies and tv,
  writable by `PUID`/`PGID`.

On first start a `config/config.toml` is created, with the container's folders;
it rarely needs editing. Open the UI on port 8080
right away: it asks you to set a password, or to go without one (see
[Password](#password)). Then add your TMDB key and indexers in the settings.

Prowlarr runs alongside it, on port 9696, with its data in `prowlarr/`. Add
trackers there, then give unified Prowlarr's address, `http://prowlarr:9696`,
and its API key (Prowlarr: Settings → General) under Settings → Sources; see
[Indexers and searching](#indexers-and-searching). For trackers behind Cloudflare, `compose.yaml` has a commented-out
FlareSolverr service; add it in Prowlarr under Settings → Indexers → Proxies as
`http://flaresolverr:8191` and tag the trackers that need it.

Only traffic from the tunnel's address goes through Mullvad, and only the
torrent engine uses that address. The web UI, Prowlarr and TMDB use the normal
network, and nothing outside the container is affected. Without `wg0.conf` the
container refuses to start, unless `VPN=off` is set (then torrent traffic uses
the container's normal network). The container needs `NET_ADMIN` to create the
WireGuard interface, and a host kernel with WireGuard.

The image builds for amd64 and arm64:

    docker buildx build --platform linux/amd64,linux/arm64 -t unified .

### Published image

Every push to the default branch and every version tag publishes a multi-arch
(amd64, arm64) image to `ghcr.io/<owner>/unified`. To use it instead of
building from source, in `compose.yaml` remove `build: .` and set:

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

## Building and developing

The web UI is a React app in `ui/`, built into the binary, so build it first:

    pnpm -C ui install
    pnpm -C ui build
    go build -o unified .

Go builds and tests also work before the UI is built, as from a fresh clone:
`ui/dist` then holds only a placeholder, and `serve` shows a page that says
to build the UI in place of the app. The API and the downloads run as usual.

While working on the UI, run `./unified serve` and `pnpm -C ui dev`, and open
the address Vite prints; API calls are forwarded to the running server.

### The UI's API types

The TypeScript types of what the web UI's API answers and reads are not
written by hand: `ui/src/api.gen.ts` is generated from the Go structs the
handlers encode, so a field renamed or retyped in Go changes the types and
`tsc` points at what in the UI used the old one. After changing a struct that
the API answers with or reads (the list is `APITypes` in
`internal/server/api_types.go`, with the name each has in TypeScript), run

    go generate ./internal/server     # or: pnpm -C ui generate

and commit the file. `ui/src/api.ts` re-exports the types and holds the
calls, which are written by hand. A field is optional in TypeScript when its
json tag has `omitempty` or `omitzero`, and a pointer is `T | null`. A slice
or map is typed as one, so a handler must never encode a nil one (that is
`null`): make it empty, as `nonNil` does. The `ts:"..."` tag on a field names
its TypeScript type, for one of a few strings (a union listed in `APITypes`).
`internal/tsgen` is the generator, which reads the structs by reflection and
their comments from the source. A new handler's answer gets a named struct, not
a `map[string]any`, and an entry in `APITypes`. CI runs `go generate` and
fails if the file differs from what is committed; `go test` fails the same
way, and checks that answers have the shape of their structs
(`internal/server/api_types_test.go`). The Seerr API, which answers apps, is
not covered.

### Tests

Go: `go vet ./... && go test ./...` (CI runs it with `-race`).

The UI's pure logic (formatting, routing, the wording of an item's state for
admins and for members) has unit tests, run by Vitest:

    pnpm -C ui test            # once; `pnpm -C ui test:watch` while editing

What the UI shows each role is checked in a browser by Playwright, against a
real `unified serve` built from your tree:

    pnpm -C ui exec playwright install chromium   # once; CI adds --with-deps
    pnpm -C ui test:e2e

It needs Node 22 or later, Go and pnpm. The run builds the UI (`pnpm build`)
and the binary itself, starts unified on a scratch config, and stops it and
deletes it afterwards. The scratch server is offline and harmless: temp data,
download, movies and tv folders (nothing from `config/`), no indexers and no
API keys, torrent traffic bound to loopback (`vpn_interface = "lo"`), and a
free web port and torrent port. Its library, a movie and a show with
seasons in different states, is written by `testdata/e2e/seed`, without TMDB.
A small fake Jellyfin (`ui/e2e/fake-jellyfin.ts`) lists two accounts,
alice, an admin, and bob, who is not, so the sign-in with Jellyfin accounts
runs for real.

`ui/e2e/auth.setup.ts` signs in as the owner (with the password), as alice
and as bob, and the specs, one per role (`admin`, `jellyfin-admin`,
`member`), run on a desktop and a phone-sized screen. They find things by role
and text, not by class. The member specs check that no Settings tab shows,
that `#/settings` says it is for admins, and that nothing of the machinery
(releases, file paths, removing) shows; the server's own rights are tested in
`internal/server/roles_test.go`.

Useful while writing tests: `pnpm -C ui exec playwright test --ui`, `E2E_KEEP=1`
to keep the scratch folder, `E2E_SKIP_BUILD=1` to reuse an earlier
`ui/dist`. The server's log of the last run is `ui/test-results/unified-server.log`,
and `pnpm -C ui exec playwright show-report` opens the report after a failure
in CI's download.

Layout:

    main.go, scan_cmd.go, logging.go   the command line
    ui/                    the web UI (React, TypeScript, Vite), its unit tests
                           (src/*.test.ts) and browser tests (e2e/)
    testdata/e2e/seed      fills the browser tests' scratch library
    cmd/apitypes           writes ui/src/api.gen.ts, the UI's API types
    Dockerfile, docker/    container image and its startup script
    compose.yaml           unified and Prowlarr for Docker Compose
    internal/config        TOML config
    internal/store         SQLite library and download state, and its backups
    internal/runner        the loop: wanted -> downloading -> imported; search,
                           RSS, downloads, seeding, queue, storage, hooks
    internal/server        the HTTP side: the web UI's JSON API (api_*.go, one
                           file per area; the route table is in api.go), the
                           Seerr-compatible API, OIDC and password sign-in,
                           members' rights. Serve wires the services below
                           to it and to the runner
    internal/tsgen         TypeScript types from Go structs, for cmd/apitypes
    internal/subfinder     finding and saving subtitles, after imports and in
                           a sweep of the library
    internal/jellysync     telling Jellyfin about files that changed, and
                           checking its address and API key
    internal/lists         syncing Trakt and TMDB lists into the library
    internal/art           filling in posters of titles that have none
    internal/space         how much space each member's requests take, and
                           what waits until they make room
    internal/library       adding to the library, scanning, quality rules,
                           backing off indexers that fail
    internal/password      password hashing
    internal/tmdb          metadata lookups, browsing and lists
    internal/trakt         Trakt watchlists and lists
    internal/jellyfin      signing in with a Jellyfin account
    internal/subtitles     OpenSubtitles.com and Subdl, MKV subtitle tracks
    internal/*/*test       fakes of the subtitle sites and of Jellyfin, shared
                           by the tests of the packages above
    internal/xem           scene numbering and names from TheXEM
    internal/torznab       indexer search
    internal/release       release name parsing and ranking
    internal/engine        embedded torrent client; prefers uTP over TCP
    internal/importer      hardlink into the library
    internal/disk          free space and folder sizes
    internal/notify        notifications (ntfy, Discord, plain POST)

## Configuration reference

unified's settings are in two places:

- **The config file**, TOML, holds what unified needs before its database is
  open, or what belongs to the machine it runs on: folders, ports, the VPN
  interface, backups, logging. unified reads it when it starts and never
  writes it; edit it, then restart unified. `unified init` writes a starter
  file with these keys and comments, and refuses to replace one that is there.
- **Set in the web UI**: everything under Settings, from the TMDB key and
  indexers to quality, seeding, sign-in and Jellyfin. These are kept in
  unified's database, in the `backups` with it, and apply at once when saved.

Some file settings can also come from [environment variables](#environment-variables),
which take precedence.

### The config file

"Default" is the value the starter file writes; where a key left out gets
another value, that is said.

| Key | Default | What it does |
|---|---|---|
| `data_dir` | `~/unified/data` (container: `/config/data`) | The database and saved .torrent files. Required. |
| `download_dir` | `<media>/downloads` | Where downloads go. Required. Same filesystem as the library for hardlinks, else files are copied. |
| `movies_dir` | `<media>/movies` | The movie library. Required. |
| `tv_dir` | `<media>/tv` | The TV library. Required. |
| `listen_port` | `42069` | The BitTorrent port. |
| `vpn_interface` | `""` | Network interface all torrent traffic is bound to, such as `wg0-mullvad`. Empty does not bind. `UNIFIED_VPN_INTERFACE` replaces it. |
| `backup_keep` | `7` (also when left out) | Daily database backups kept; 0 turns backups off, also the one before a migration. |
| `history_days` | `365` (also when left out) | Delete history events older than this, once a day; 0 keeps all, else at least 30. |
| `on_import_command` | `""` | Shell command run after each import, with `UNIFIED_*` variables. Only the config file sets it, since it runs with unified's rights; the web UI shows it read-only. |
| `password` | not written | A plain text password, as earlier versions kept it. Taken over as a hash at each start while it is there, and Settings doesn't change the password meanwhile; delete it once unified has started with it. |
| `allow_no_password` | `false` | Serve the web UI without a password or OIDC even on the network, when something in front decides who gets in. No effect while people sign in with Jellyfin accounts. |
| `log_level` | `"info"` | `debug`, `info`, `warn` or `error`. |
| `log_format` | `"plain"` | `plain` lines, or `json` objects for log collectors. |

`backup_keep` refuses negative values, `history_days` must be 0 or at least
30, and `log_level` and `log_format` must be one of their values.

### Set in the web UI

These are changed under Settings. They are listed by the names they have in
the database, which keeps them as one TOML document in its `settings` table,
and had in the config file of earlier versions. "Default" is a new install's
value.

**Upgrading from a version that kept them in the config file.** The first
start of this version copies those that the file holds into the database, as
they were read before, so nothing is lost; the log says which. From then on
the file's values for them are ignored, and each start warns, naming them,
until they are deleted from the file. unified doesn't change the file itself.

#### General

| Key | Default | What it does |
|---|---|---|
| `tmdb_api_key` | `""` | Free TMDB key; the "API Key" or the "API Read Access Token" works. |
| `trakt_client_id` | `""` | Client ID of a Trakt API app; only needed for Trakt lists. |
| `prowlarr_url` | `""` | Prowlarr's address, such as `http://prowlarr:9696`. With the key, unified keeps its indexers in step with Prowlarr's; empty turns that off. |
| `prowlarr_api_key` | `""` | Prowlarr's API key. Indexers from Prowlarr search with it. |
| `seed_ratio` | `1.0` | Stop seeding once this many times the size is uploaded; 0 seeds as long as unified runs. |
| `seed_while_in_library` | `false` | Seed without limit while the files are hardlinked into the library. |
| `seed_days` | `0` | Also stop seeding after this many days; 0 is no limit. |
| `min_seed_hours` | `0` | Never stop seeding, by ratio or days, before this many hours; 0 is no minimum. |
| `min_free_gb` | `20.0` (also when left out) | Don't start downloads that would leave less free space (GB) where downloads go; 0 turns it off. |
| `max_download_gb` | `0.0` | Most the download folder may hold, in GB; 0 is no limit. |
| `wait_when_downloads_full` | `false` | New downloads wait for room instead of stopping seeds early. |
| `max_download_kbps` | `0` | Download speed limit for all torrents, KiB/s; 0 is none. |
| `max_upload_kbps` | `0` | Upload speed limit for all torrents, KiB/s; 0 is none. |
| `alt_download_kbps` | `0` | Download limit during `alt_schedule`. |
| `alt_upload_kbps` | `0` | Upload limit during `alt_schedule`. |
| `alt_schedule` | `""` | Daily window for the alt limits, `"08:00-23:00"`; `"22:00-06:00"` runs past midnight. Empty is off. |
| `max_active_downloads` | `3` (also when left out) | Torrents downloading at once; the rest wait. 0 is no limit. |
| `max_active_seeds` | `3` (also when left out) | Torrents seeding at once; the rest wait. 0 is no limit. |
| `max_connections` | `200` (also when left out) | Peer connections across all torrents; 0 leaves only the limit of 30 per torrent. |
| `notify_url` | `""` | ntfy topic URL, Discord webhook, or any URL taking a plain text POST. Empty sends none. |
| `on_import_url` | `""` | URL that gets the same data as JSON in a POST after each import. |
| `jellyfin_url` | `"http://jellyfin:8096"` | Your Jellyfin server; turns on the Seerr-compatible API and its sign-in. Empty turns it off. |
| `seerr_origins` | `[]` | Web apps on other sites allowed to call the Seerr API from a browser. |
| `jellyfin_api_key` | `""` | Jellyfin API key, so unified can tell it about new and deleted files. Empty leaves it to Jellyfin's scans. |
| `episode_numbering` | `"tmdb"` | `tmdb` or `tvdb`: how episode files are numbered. |
| `strm_url` | `""` | unified's address as Jellyfin and its apps reach it; when set, what is downloading shows in Jellyfin as a `.strm` file to play while it downloads. Empty: off. |

Notes. `jellyfin_url` is `http://jellyfin:8096` also when a document from
before the setting existed lacks it (the address of a container named
`jellyfin`); only an empty value turns the Seerr API off. `seed_ratio`,
`seed_days`, `min_seed_hours`, `min_free_gb`, `max_download_gb` and the other
limits refuse negative values; `alt_schedule` must parse; `episode_numbering`
must be `tmdb` or `tvdb`; `strm_url` must start with `http://` or `https://`.

#### [naming]

How library folders and files are named, as patterns of `{Title}`, `{Year}`,
`{Season}`, `{Episode}` (or `{Season:00}`, `{Episode:00}` for two digits),
`{EpisodeTitle}`, `{Quality}`, `{Resolution}` and `{Source}`. What a value
leaves empty, as brackets or a trailing " - ", is dropped. An empty pattern is
the default. A show or movie already in a folder stays in it, and a new season
follows the style of the show's other season folders. A pattern is a name,
without `/`, `\` or `..`.

| Key | Default | What it does |
|---|---|---|
| `show_folder` | `{Title} ({Year})` | A show's folder. |
| `season_folder` | `Season {Season:00}` | A season's folder; `"."` puts episodes straight in the show's folder. |
| `episode_file` | `{Title} - S{Season:00}E{Episode:00} - {EpisodeTitle}` | An episode's file. |
| `movie_folder` | `{Title} ({Year})` | A movie's folder. |
| `movie_file` | `{Title} ({Year})` | A movie's file. |

#### [oidc]

Sign in to the web UI with an OpenID Connect provider instead of the password,
which then no longer works. See [Signing in with OIDC](#signing-in-with-oidc).
It is on when `issuer` and `client_id` are set, under Settings → Login →
Single sign-on; `unified password` turns it off. While people sign in with
Jellyfin accounts, it signs in as the Jellyfin account named by
`preferred_username` instead; see
[single sign-on](#signing-in-with-jellyfin-accounts).

| Key | Default | What it does |
|---|---|---|
| `issuer` | `""` | The provider's issuer URL, where `/.well-known/openid-configuration` is. |
| `client_id` | `""` | The confidential client's id. |
| `client_secret` | `""` | Its secret. |
| `users` | `[]` | Who may sign in, by email or user name; empty lets in anyone the provider signs in for this client. |
| `redirect_url` | not set | Where the provider sends people back. Empty: the address unified is opened at plus `/auth/callback`. |
| `name` | `""` | Optional. The provider's name on the sign-in page, as in "Sign in with Pocket ID", at most 40 characters. Empty: "single sign-on". |
| `[oidc.jellyfin_names]` | none | Optional, with Jellyfin accounts. Provider user names and the Jellyfin account each signs in as, where the two differ, one `"provider name" = "Jellyfin name"` per line; each provider name once, regardless of case. A Jellyfin account listed is reached only from the names matched to it. |

#### [subtitles]

See [Subtitles](#subtitles).

| Key | Default | What it does |
|---|---|---|
| `languages` | `["sv", "en"]` (also when left out) | ISO 639-1 codes to find subtitles in. Empty finds none. |
| `opensubtitles_api_key` | `""` | API key from opensubtitles.com (a "consumer"). |
| `opensubtitles_username` | `""` | Account there, which downloads need. |
| `opensubtitles_password` | `""` | Its password. |
| `subdl_api_key` | `""` | Free API key from subdl.com. |

#### [quality]

What is accepted and preferred. The resolutions and sizes here are those of the
first profile, the default; codecs, languages, seeders, blocked groups and the
2160p check apply to all profiles. See
[Which release is chosen](#which-release-is-chosen).

| Key | Default | What it does |
|---|---|---|
| `resolutions` | `["1080p", "720p"]` | Accepted resolutions, most preferred first. |
| `prefer_codecs` | `["x265", "HEVC", "H.265"]` (empty when an earlier config file left it out) | Preferred codecs. |
| `prefer_languages` | `[]` | ISO 639-1 codes; releases naming them (NORDiC, SWEDiSH, Swesub ...) rank higher. |
| `avoid_dubbed` | `true` (also when left out) | Rank dubbed releases below all others. |
| `max_movie_gb` | `15.0` | Largest movie release, GB; 0 is no limit. |
| `max_episode_gb` | `4.0` | Largest episode release, GB; 0 is no limit. |
| `min_seeders` | `2` | Fewest seeders a release may have. |
| `blocked_groups` | `[]` | Release groups whose releases are never taken. |
| `allow_unverified_4k` | `false` | Take any 2160p release, without a sign it was made in 4K. |

#### [[profile]]

Quality profiles; each movie or show has one, the first is the default.
Without any profile unified makes two from `[quality]`: `1080p`,
and `4k` named "4K HDR" (2160p then 1080p, sizes three times those of
`[quality]` but at least 60 GB per movie and 15 GB per episode, upgrades until
2160p, `upgrade_to_hdr`). A profile needs a name and at least one resolution,
ids and names must be unique, and `upgrade_until` must be one of its
resolutions. See [Quality profiles](#quality-profiles-sizes-and-upgrades).

| Key | Default | What it does |
|---|---|---|
| `id` | made from the name | A short id, kept by titles that have the profile. |
| `name` | required | Shown in the UI. |
| `resolutions` | required | Accepted resolutions, most preferred first. |
| `max_movie_gb` | `0` | Largest movie, GB; 0 is no limit. (A new install: 15 for `1080p`, 60 for `4k`.) |
| `max_episode_gb` | `0` | Largest episode, GB; 0 is no limit. (A new install: 4 and 15.) |
| `max_movie_mb_per_minute` | `0` | Largest movie in MB per minute of runtime; used instead of GB where the runtime is known. |
| `max_episode_mb_per_minute` | `0` | The same for an episode; a pack is as long as its episodes together. |
| `upgrade_until` | `""` | A resolution to keep looking for after downloading a less preferred one. Empty looks no more. |
| `upgrade_to_bluray` | `false` | Replace a WEB file with a BluRay release of the same resolution. |
| `upgrade_to_hdr` | `false` | Replace a file without HDR with an HDR release of the same resolution. |

#### [[indexer]]

One per Torznab indexer, under Settings → Sources. One with an empty `url` is dropped.

| Key | Default | What it does |
|---|---|---|
| `name` | none | Shown in the UI and history, and what a download remembers its indexer by. |
| `url` | none | The Torznab url, for Prowlarr `http://host:9696/<id>/api`. Kept in step by the sync for an indexer with a `prowlarr_id`. |
| `api_key` | none | The indexer's API key. Not kept for an indexer with a `prowlarr_id`, which uses `prowlarr_api_key`. |
| `timeout_seconds` | `0` (20 seconds) | How long to wait for an answer. Raise it for sites behind FlareSolverr, whose first answer can take a minute. |
| `prowlarr_id` | `0` (added by hand) | Prowlarr's id of an indexer that comes from Prowlarr. Set by the sync, which never touches an indexer without one. |
| `seed_ratio` | not set | Replaces the global `seed_ratio` for what is grabbed here. 0 with `min_seed_hours` set stops when the hours are up. |
| `min_seed_hours` | not set | Replaces the global `min_seed_hours` for what is grabbed here. |

## Environment variables

Read by unified itself:

| Variable | What it does |
|---|---|
| `UNIFIED_CONFIG` | Path of the config file. Default: `unified/config.toml` in the user's config directory. |
| `UNIFIED_DATA_DIR` | Only for `unified init`: the `data_dir` the starter file gets. Default `~/unified/data`. |
| `UNIFIED_MEDIA_DIR` | Only for `unified init`: the folder the starter file puts `downloads`, `movies` and `tv` in. Default `~/unified`. |
| `UNIFIED_PASSWORD` | A password for the web UI; taken over (hashed) at each start while set, and the web UI doesn't change it meanwhile. Take it from a `.env` file, not `compose.yaml`. |
| `UNIFIED_VPN_INTERFACE` | Replaces `vpn_interface`. The container's entrypoint sets it to `wg0` when it brings up the tunnel. |
| `UNIFIED_ALLOW_NO_PASSWORD` | `true` sets `allow_no_password`. Only a clear yes counts; anything else leaves it as the file says. |
| `UNIFIED_LOG_LEVEL` | Replaces `log_level`. |

These replace settings of the config file; none of the settings made in the
web UI comes from the environment. A setting an environment variable sets
takes precedence over the file. The web UI shows the password and the VPN
interface as set that way; `unified password` says so too when
`UNIFIED_PASSWORD` (or a `password` in the file) is set.

Set in the container (the image sets `UNIFIED_CONFIG=/config/config.toml`,
`UNIFIED_DATA_DIR=/config/data` and `UNIFIED_MEDIA_DIR=/media`, with volumes
`/config` and `/media`, and exposes port 8080):

| Variable | Default | What it does |
|---|---|---|
| `PUID`, `PGID` | `1000` | User and group the files are created as; unified runs unprivileged as them. Match the owner of your media. |
| `VPN` | `on` | `off` lets the container start without `config/wg0.conf`, with torrent traffic on its normal network. |
| `TZ` | none (compose.yaml: `Europe/Stockholm`) | Time zone of the container, for log times and `alt_schedule`. |

Given to `on_import_command` for each imported file (`on_import_url` gets the
same data as JSON with camelCase keys):

| Variable | Holds |
|---|---|
| `UNIFIED_EVENT` | `import`, or `upgrade` when it replaced a file |
| `UNIFIED_PATH` | the imported file |
| `UNIFIED_PREVIOUS_PATH` | the file it replaced, if any |
| `UNIFIED_MEDIA_TYPE` | `movie` or `show` |
| `UNIFIED_TITLE`, `UNIFIED_YEAR` | the title and year |
| `UNIFIED_TMDB_ID` | its TMDB id |
| `UNIFIED_SEASON`, `UNIFIED_EPISODE` | season and episode, as on TMDB |
| `UNIFIED_TVDB_SEASON`, `UNIFIED_TVDB_EPISODE` | season and episode, as on TheTVDB |
| `UNIFIED_EPISODE_TITLE` | the episode's title |
| `UNIFIED_RELEASE` | the release name |
| `UNIFIED_ORIGINAL_LANGUAGE` | the title's original language |
| `UNIFIED_PROFILE` | the quality profile's id |
