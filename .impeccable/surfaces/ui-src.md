---
version: 1
slug: "ui-src"
primary_target: "ui/src"
related_targets: []
---

# Surface brief: unified web UI (whole app)

- **Scope:** every page in ui/src, full redesign inside the pinned world; production code.
- **Mode:** Operate.
- **Audience and job:** everyone Jellyfin signs in, on desktop and phone equally. Admins (and the owner, by password or OIDC) check what unified is doing, step in when stuck, add titles, tune settings. Members (Jellyfin's people who aren't admins) ask for movies and shows within their space, follow what they asked for, and withdraw or remove it.
- **Proof:** the owner's real library (shows of 38 to 456 episodes, failed grab loops, 79-entry blocklist), seen both as an admin and as a member.
- **Untouched:** product behaviour, API, copy that explains consequences (rewrite only jargon and contradictions), relative paths and hash routing, the "unified" wordmark, and the server-enforced rights of each role (the UI hides what a member may not do, but never decides it).
- **Anti-goals:** generic admin panel; red used for everything; tickets as decoration; machinery leading the media; a separate, lesser-looking app for members.
- **Open decisions:** none blocking. Roles are in scope since 2026-12-14: one app for everyone, shown to each by their role (DESIGN.md, "Members' view").

## Direction contract

**THESIS:** unified is an evening paper about your own screen: the masthead reports what the machine is doing, and every movie or episode carries a cinema ticket whose condition is its state. It refuses the *arr admin panel of grey cards, coloured pills and a sidebar.

**OWN-WORLD:** Newsprint ground (#f3efe5), white-paper surfaces, black ink type; only soft hairlines separate things, never ink, double or heavy rules (the owner's rule). Red is the press-stamp: wordmark, the current-tab mark, the one primary action per page, everything downloading, failure and VPN alarm. The blue-black second ink (#233e66) is for info notices only. Saira heavy for headlines and labels, Saira semi-condensed caps for datelines and column labels, Source Serif for titles and prose. The ticket: booked = dashed outline in ochre (wanted), printing = red filling left to right (downloading), punched = solid ink with a punched hole (in library), unused = faded grey (not wanted), torn = red (failed).

**STORY:** The owner opens unified, reads the stop-press strip (what is downloading or stuck, with the next step), scans their library by ticket state, opens a title to act on it, and leaves. A member signs in with Jellyfin, sees what they asked for under "For you" with their space beside it, finds something in Discover or search, asks for it (choosing a show's seasons), and watches it arrive.

**FIRST VIEWPORT:** Masthead (wordmark, dateline that carries live news, search, and who is signed in with Sign out) over five tabs: Library, Discover, Calendar, Activity, Settings (members get four, without Settings, and no VPN status). Library opens on "Now": running downloads and searches with progress, or one quiet line when idle; then the latest arrivals; then "For you" for whoever signed in with Jellyfin; then the filterable ticket grid of shows and movies. On phones the tabs move to a bottom bar and search collapses to an icon.

**FORM:** pinned world, no roll. seed: none (pinned) "Paper + tickets as states: keep both, but make the ticket mean something everywhere: booked = wanted, printed = downloading, punched = arrived, replacing the badges." First surface pinned by the owner's answer to "What should the Library page lead with?": "What's happening: downloads in progress and wanted items first, then the library."

**FINISH:** "unreviewed and undocumented is unfinished; this build ends with the finish review, the verdict, DESIGN.md, and every shipping raster carrying its provenance"
