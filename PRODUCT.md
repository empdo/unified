# Product

<!-- impeccable:product-schema 1 -->

## Platform

web

## Users

One person: the owner who runs unified on their home server. They are technically capable (they run Docker, Prowlarr, a WireGuard VPN and Jellyfin) and use the web UI to keep the machine running. Everyone else in the household, the members, watches through Jellyfin and asks for things through Seerr apps (mako, Streamyfin), or in the same web UI, signed in with their Jellyfin account (at `signin/`). For them it is the owner's UI without its machinery: the library with what they asked for first ("For you"), search, Discover, the calendar and activity, to get a movie or seasons of a show, see it arrive, remove what only they asked for, withdraw from what others want too, and add subtitles, within a space limit. Where members see it, the UI assumes no technical knowledge: plain words instead of grab, release, indexer, seeding or quality profile, and every action says what happens to the files before it happens. The server enforces what members may do; the UI only hides what they can't.

The owner uses it on desktop and phone about equally: desktop for setup, quality profiles, picking a release by hand and digging into why something failed; phone for checking what is downloading, adding a title, and stepping in when something is stuck.

## Product Purpose

unified finds, downloads and files movies and TV episodes in one program. It does what Sonarr, Radarr, a torrent client, Bazarr and Jellyseerr do together: keeps a library of what is wanted, knows which episodes have aired, searches Torznab indexers, ranks releases by quality profile, downloads them with its own BitTorrent client bound to a VPN, hardlinks finished files into Jellyfin's folders, fetches subtitles and tells Jellyfin.

Success: the owner opens the UI, sees at once what unified is doing and whether anything needs them, and gets out again. When something goes wrong, the UI says what happened and what they can do about it.

## Positioning

One program and one UI instead of five *arr-style tools wired together. Its own BitTorrent client, so it can bind torrent traffic to the VPN (traffic stops rather than leaks), download first what a player needs next, and let a movie play while it downloads. Torrents only; no Usenet.

## Operating Context

- Runs as a Docker image (also as a Home Assistant add-on behind ingress, so the UI must work under any path prefix; all paths are relative and routing is hash-based).
- Works alongside Jellyfin (library updates, .strm placeholders while downloading), Prowlarr or other Torznab indexers, TMDB, Trakt and TMDB lists, OpenSubtitles and other subtitle sites, and ntfy or Discord notifications.
- Requests arrive from Seerr apps and from members in the web UI; the owner (and Jellyfin's admins) manage there too, with everything.
- Also has a command line; the web UI is the main way to operate it day to day.

## Capabilities and Constraints

- React and Vite single-page app in `ui/`, embedded in the Go binary; polls `api/status` every few seconds.
- Pages: library (movies and shows), a page per movie or show with seasons and episodes, discover (TMDB browse and Trakt/TMDB lists), calendar of airing episodes, downloads (active, queued, seeding, blocklist, log), history, storage, releases for picking by hand, scan for files already on disk, subtitles, settings.
- Terminology the product uses: wanted, not wanted, in library, downloading, queued, seeding, grab, release, indexer, quality profile, blocklist, upgrade.
- Episodes have two numberings when TheTVDB and TMDB differ (TheTVDB splits seasons that TMDB keeps as one); the library uses TheTVDB's.
- Deleting files is irreversible and also stops seeding.
- Sign-in: Jellyfin accounts (admins get everything, everyone else is a member), a password, OIDC, or none on a private network. Members also sign in beside the password or OIDC, on the sign-in page.

## Brand Commitments

- Name: "unified", always lowercase, shown as a red wordmark block.
- On 2026-12-11 the owner chose to keep the existing "evening paper" identity and to make the cinema ticket the system that shows an item's state (wanted, downloading, in library) everywhere, instead of decoration.
- Voice: plain, complete sentences that say what will happen and why ("Keep the show in the library, with nothing wanted, so it isn't downloaded again"). British English dates and times (en-GB).

## Evidence on Hand

- The owner's real library database (config/data) for realistic content: 7 titles, shows with 38 to 456 episodes, failed grabs, a 79-entry blocklist.
- Logo: `ui/logo/logo.jpg`.
- No testimonials, users or metrics; none should be invented.

## Product Principles

1. Lead with what is happening now: downloads, searches and anything stuck come before the library.
2. Explain the consequence before the action, and protect what can't be undone.
3. Phone and desktop are equal: every task works one-handed on a phone.
4. Failure comes with a next step, not just a log line.
5. The machinery is available on demand (peers, logs, blocklist), but it doesn't crowd out the media.

## Accessibility & Inclusion

WCAG 2.2 AA: keyboard operable throughout, visible focus, text and control contrast, state never by colour alone, live announcements for status changes, and reduced motion respected (already the case for every animation).
