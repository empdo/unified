---
version: 1
slug: "ui-src"
primary_target: "ui/src"
related_targets: []
---

# Surface brief: unified web UI (whole app)

- **Scope:** every page in ui/src, full redesign inside the pinned world; production code.
- **Mode:** Operate.
- **Audience and job:** the owner, on desktop and phone equally; checks what unified is doing, steps in when stuck, adds titles, tunes settings.
- **Proof:** the owner's real library (shows of 38 to 456 episodes, failed grab loops, 79-entry blocklist).
- **Untouched:** product behaviour, API, copy that explains consequences (rewrite only jargon and contradictions), relative paths and hash routing, the "unified" wordmark.
- **Anti-goals:** generic admin panel; red used for everything; tickets as decoration; machinery leading the media.
- **Open decisions:** none blocking; viewer roles are out of scope (single user).

## Direction contract

**THESIS:** unified is an evening paper about your own screen: the masthead reports what the machine is doing, and every movie or episode carries a cinema ticket whose condition is its state. It refuses the *arr admin panel of grey cards, coloured pills and a sidebar.

**OWN-WORLD:** Newsprint ground (#f3efe5), white-paper surfaces, black ink type and rules, double rules between sections. Red is the press-stamp: wordmark, the one primary action per page, failure and VPN alarm, nothing else. A second ink, a blue-black (#233e66), prints what is in progress. Saira heavy for headlines and labels, Saira semi-condensed caps for datelines and column labels, Source Serif for titles and prose. The ticket: booked = dashed outline in ochre (wanted), printing = blue ink filling left to right (downloading), punched = solid ink with a punched hole (in library), unused = faded grey (not wanted), torn = red (failed).

**STORY:** The owner opens unified, reads the stop-press strip (what is downloading or stuck, with the next step), scans their library by ticket state, opens a title to act on it, and leaves.

**FIRST VIEWPORT:** Masthead (wordmark, dateline that carries live news, search) over five tabs: Library, Discover, Calendar, Activity, Settings. Library opens on "Now": running downloads and searches with progress, or one quiet line when idle; then the latest arrivals; then the filterable ticket grid of shows and movies. On phones the tabs move to a bottom bar and search collapses to an icon.

**FORM:** pinned world, no roll. seed: none (pinned) "Paper + tickets as states: keep both, but make the ticket mean something everywhere: booked = wanted, printed = downloading, punched = arrived, replacing the badges." First surface pinned by the owner's answer to "What should the Library page lead with?": "What's happening: downloads in progress and wanted items first, then the library."

**FINISH:** "unreviewed and undocumented is unfinished; this build ends with the finish review, the verdict, DESIGN.md, and every shipping raster carrying its provenance"
