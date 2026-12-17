# Benchmarks: searching for releases

Measurements of how long a search for releases takes, made on 2026-12-17
against real indexers. They show what one setup did on one afternoon, not
what every setup will do: public indexers vary a lot from minute to minute,
and another set of indexers gives other numbers. Each section says how it
was measured, so it can be measured again.

## The setup

- Four public indexers, all through one Prowlarr on the local network:
  Knaben, The Pirate Bay, LimeTorrents and TorrentDownload.
- Three titles, with their real TMDB, TheTVDB and IMDb ids:
  - *Seven Pounds* (2008), a movie;
  - *The Mentalist* S04E03, a show;
  - *Ranking of Kings* S01E05, an anime with a second title, *Ousama
    Ranking*, so it is searched twice per indexer.
- The searches were run one at a time, never two at once, so they did not
  compete for the indexers.

What Prowlarr knew of the indexers that day, over their whole history:

| Indexer | Average answer | Queries | Failed |
|---|---|---|---|
| Knaben | 163 ms | 1,600 | 0 |
| The Pirate Bay | 600 ms | 1,809 | 4 |
| LimeTorrents | 1,404 ms | 766 | 38 |
| TorrentDownload | 162 ms | 169 | 101 |

TorrentDownload was refusing most queries with "too many requests", and
LimeTorrents sometimes answered in a second and sometimes not within a
minute. That spread is what the change below is about.

## unified before and after searching the indexers at the same time

Until commit `b7ec8a9`, unified asked its indexers one after another and
waited up to 90 seconds for each, and the Releases page did not skip
indexers known to be down. Since then it asks them all at once, waits at
most 20 seconds for each, skips those that are down on the Releases page
too, and shows releases as they arrive.

**How it was measured.** A small Go program called unified's own search
function (`library.Search`), the one the Releases page and the background
search use, built once from commit `4a2b24b` (before) and once from
`b7ec8a9` (after). No server ran and nothing was downloaded. Each setup
searched the three titles twice:

- **Before**: the old code without indexer health, as the old Releases
  page searched.
- **At the same time only**: the new code without indexer health, which
  shows what asking all indexers at once and the 20 second limit gain by
  themselves.
- **After**: the new code with indexer health, as the Releases page
  searches now.

| Setup | All 6 searches | Median | Slowest |
|---|---|---|---|
| Before | 180 s | 6.4 s | 95.7 s |
| At the same time only | 32 s | 2.2 s | 20.0 s |
| After | 36 s | 3.2 s | 20.0 s |

Each search in seconds, with the number of releases found:

| Search | Before | At the same time only | After |
|---|---|---|---|
| *Seven Pounds*, 1st | 66.6 (133) | 2.1 (133) | 4.2 (133) |
| *The Mentalist*, 1st | 2.7 (41) | 2.0 (41) | 1.9 (41) |
| *Ranking of Kings*, 1st | 10.1 (27) | 4.0 (27) | 5.8 (27) |
| *Seven Pounds*, 2nd | 1.9 (133) | 2.1 (133) | 2.2 (133) |
| *The Mentalist*, 2nd | 2.6 (41) | 20.0 (18) | 20.0 (18) |
| *Ranking of Kings*, 2nd | 95.7 (21) | 2.4 (27) | 2.1 (13) |

Now that releases arrive as each indexer answers, the first ones showed on
the page after 0.14 s (*Seven Pounds*), 1.8 s (*The Mentalist*) and 4.3 s
(*Ranking of Kings*), measured separately.

What this shows:

- The gain is in the worst case. Before, one indexer that hung held a
  search for 66 or 96 seconds, twice in six searches. After, no search
  waited more than 20 seconds, and the page showed releases long before.
- A search where every indexer answers quickly gained less, from about 2 to
  3 seconds to about 2, as the fast indexers were fast before too.
- Most of the gain comes from asking the indexers at the same time; skipping
  indexers that are down mostly saves waiting on the same broken one again.
- It has a cost: an indexer cut off at 20 seconds, or skipped as down,
  brings none of its releases. That happened to *The Mentalist* (18 instead
  of 41) and *Ranking of Kings* (13 instead of 27), both LimeTorrents. An
  indexer that is slow but worth waiting for can be given a longer
  `timeout_seconds` of its own; the page shows the others meanwhile.

## unified compared with Sonarr and Radarr

**How it was measured.** Sonarr 4.0.20.3014 and Radarr 7.0.3.10918 ran in
Docker, set up through their API with the same indexers through the same
Prowlarr, RSS off, and the titles added unmonitored, so they searched only
when asked. *Ranking of Kings* was set up as an anime series in Sonarr, as
its users would. Their manual search (`GET /api/v3/release`) was timed
against unified's search from `b7ec8a9` without indexer health. Each title
was searched three times, unified and the other taking turns at going
first, with 5 seconds between searches.

Prowlarr had paused TorrentDownload, and by the time Radarr was set up
LimeTorrents too, after failures, so neither could be added there.
unified was given the same indexers as the app it was compared with: three
for the shows (Sonarr), two for the movie (Radarr).

Medians of the three:

| Title | unified, first releases | unified, all | Sonarr or Radarr, all | Releases, unified / other |
|---|---|---|---|---|
| *Seven Pounds* | 0.15 s | 0.20 s | 0.61 s (Radarr) | 103 / 103 |
| *The Mentalist* | 0.07 s | 1.3 s | 103 s (Sonarr) | 41 / 18 |
| *Ranking of Kings* | 2.1 s | 17 s | 2.1 s (Sonarr) | 27 / 0 |

Sonarr and Radarr show a manual search's releases once every indexer has
answered; unified shows each indexer's as it answers.

### Why the numbers differ

Prowlarr keeps every query it is sent, with its text, its type and how many
results it gave. None of these public indexers can be searched by TheTVDB or
IMDb id, so both apps fell back to searching by text, and asked different
questions.

*The Mentalist* S04E03:

| | What was asked of each indexer | Results |
|---|---|---|
| unified | `The Mentalist S04E03` | Knaben 2, The Pirate Bay 16, LimeTorrents 23: 41 |
| Sonarr | `Mentalist`, `El Mentalista`, `O Mentalista` and `Mentalist 2013`, each with season 4 and episode 3 | Knaben 2, The Pirate Bay 16, LimeTorrents none: 18 |

Knaben and The Pirate Bay gave both the same releases. The difference is
LimeTorrents, which answered unified's search and never answered Sonarr's
`Mentalist`; Sonarr waited about 100 seconds for it twice. Sonarr also
searches every other title it knows for the show, here Spanish and
Portuguese ones that found nothing, and each is another request.

*Ranking of Kings* S01E05:

| | What was asked | Indexers | Results |
|---|---|---|---|
| unified | `Ranking of Kings S01E05` and `Ousama Ranking S01E05`, in TV | all three | 27 |
| Sonarr, as anime | `Ranking of Kings 05` and `Ousama Ranking 05`, in anime | Knaben only | 0 |

For an anime series Sonarr searches the way fansub releases are named
(`[Group] Show - 05`), in the anime category, and skips indexers without
one. These general sites name their releases `S01E05` and file them under
TV, so it found none, quickly. unified searches by season and episode first
and by the absolute number only when that finds nothing. With the series
set to standard in Sonarr, or with indexers that file anime properly,
Sonarr would do differently here.

The release counts are everything the indexers sent back, before either
app's quality rules turn down other episodes, fakes or sizes. Which release
each then picks is what decides the download, and that was not compared.

## What a search costs in Prowlarr

Prowlarr spaces the requests to one indexer about 2 seconds apart, as many
of its site definitions ask, so as not to be blocked by the site. Two
searches sent to Knaben at once took 1.8 s and 3.9 s; two sent at once to
Knaben and The Pirate Bay took 0.23 s and 0.93 s. Asking different indexers
at the same time is free; asking one indexer several things is not. unified
sends one to three requests per indexer for an episode (by id where the
indexer can, by each title, and by absolute number for anime when the rest
finds nothing), and each one after the first costs about 2 seconds there.
