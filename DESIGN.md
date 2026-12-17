---
name: unified
description: An evening paper about your own screen, where every movie and episode carries a cinema ticket whose condition is its state.
colors:
  newsprint: "#f3efe5"
  white-paper: "#fffdf7"
  sheet-grey: "#ebe5d8"
  ink: "#1a1a1a"
  muted-ink: "#5b564c"
  hairline: "#d8d1c1"
  strong-rule: "#8a8270"
  press-red: "#c8102e"
  press-red-deep: "#a50e26"
  downloading-red: "#a50e26"
  downloading-wash: "#fbe3e6"
  downloading-fill: "#f4b9c1"
  second-ink: "#233e66"
  second-ink-wash: "#e4e9f1"
  second-ink-fill: "#c3d0e4"
  booked-ochre: "#7a5200"
  booked-wash: "#fbf0d6"
  ledger-green: "#2b6436"
  ledger-wash: "#e3efe3"
  unused-wash: "#ebe7de"
  torn-red: "#b00d26"
  torn-wash: "#fbe3e6"
  error-ink: "#8f0c22"
  warn-ink: "#6b4800"
  strip-ink: "#3b1117"
  strip-paper: "#f3efe5"
  strip-muted: "#e2c4c4"
  strip-track: "#5e2a32"
typography:
  masthead:
    fontFamily: "'Saira Variable', 'Arial Black', system-ui, sans-serif"
    fontSize: "34px"
    fontWeight: 800
    lineHeight: 1
    letterSpacing: "-0.03em"
  lead-headline:
    fontFamily: "'Saira Variable', 'Arial Black', system-ui, sans-serif"
    fontSize: "44px"
    fontWeight: 800
    lineHeight: 1.02
    letterSpacing: "-0.015em"
  display:
    fontFamily: "'Saira Variable', 'Arial Black', system-ui, sans-serif"
    fontSize: "32px"
    fontWeight: 800
    lineHeight: 1.1
    letterSpacing: "-0.015em"
  headline:
    fontFamily: "'Saira Variable', 'Arial Black', system-ui, sans-serif"
    fontSize: "22px"
    fontWeight: 800
    lineHeight: 1.15
    letterSpacing: "-0.01em"
  title:
    fontFamily: "'Source Serif 4 Variable', Georgia, 'Times New Roman', serif"
    fontSize: "18px"
    fontWeight: 700
    lineHeight: 1.25
  body:
    fontFamily: "'Saira Variable', system-ui, -apple-system, 'Segoe UI', sans-serif"
    fontSize: "15px"
    fontWeight: 400
    lineHeight: 1.5
  prose:
    fontFamily: "'Source Serif 4 Variable', Georgia, 'Times New Roman', serif"
    fontSize: "17px"
    fontWeight: 400
    lineHeight: 1.55
  label:
    fontFamily: "'Saira Variable', 'Arial Narrow', system-ui, sans-serif"
    fontSize: "13px"
    fontWeight: 700
    lineHeight: 1.2
    letterSpacing: "0.05em"
    fontVariation: "'wdth' 87.5"
  ticket:
    fontFamily: "'Saira Variable', 'Arial Narrow', system-ui, sans-serif"
    fontSize: "12px"
    fontWeight: 700
    lineHeight: 1
    letterSpacing: "0.06em"
    fontFeature: "'tnum'"
    fontVariation: "'wdth' 87.5"
  mono:
    fontFamily: "ui-monospace, 'SF Mono', Menlo, Consolas, monospace"
    fontSize: "12.5px"
    lineHeight: 1.55
rounded:
  ticket: "3px"
  radius-sm: "6px"
  control: "8px"
  radius: "10px"
  pill: "999px"
spacing:
  xxs: "4px"
  xs: "8px"
  sm: "12px"
  md: "16px"
  lg: "24px"
  xl: "32px"
  page-gutter: "24px"
  phone-gutter: "16px"
components:
  button:
    backgroundColor: "transparent"
    textColor: "{colors.ink}"
    rounded: "{rounded.control}"
    padding: "0 16px"
    height: "44px"
  button-hover:
    backgroundColor: "{colors.sheet-grey}"
  button-primary:
    backgroundColor: "{colors.press-red}"
    textColor: "#ffffff"
    rounded: "{rounded.control}"
    padding: "0 16px"
    height: "44px"
  button-primary-hover:
    backgroundColor: "{colors.press-red-deep}"
  button-ink:
    backgroundColor: "{colors.ink}"
    textColor: "{colors.newsprint}"
    rounded: "{rounded.control}"
    padding: "0 16px"
    height: "44px"
  button-danger-hover:
    backgroundColor: "{colors.torn-wash}"
    textColor: "{colors.torn-red}"
  button-danger-solid:
    backgroundColor: "{colors.torn-red}"
    textColor: "#ffffff"
    rounded: "{rounded.control}"
  button-small:
    padding: "0 12px"
    height: "36px"
  input:
    backgroundColor: "{colors.white-paper}"
    textColor: "{colors.ink}"
    rounded: "{rounded.control}"
    padding: "0 12px"
    height: "44px"
  pill:
    backgroundColor: "transparent"
    textColor: "{colors.ink}"
    rounded: "{rounded.pill}"
    padding: "0 16px"
    height: "40px"
  pill-active:
    backgroundColor: "{colors.ink}"
    textColor: "{colors.newsprint}"
  ticket-booked:
    backgroundColor: "{colors.booked-wash}"
    textColor: "{colors.booked-ochre}"
    typography: "{typography.ticket}"
    rounded: "{rounded.ticket}"
    height: "24px"
  ticket-printing:
    backgroundColor: "{colors.downloading-wash}"
    textColor: "{colors.downloading-red}"
    typography: "{typography.ticket}"
    rounded: "{rounded.ticket}"
    height: "24px"
  ticket-punched:
    backgroundColor: "{colors.ink}"
    textColor: "{colors.newsprint}"
    typography: "{typography.ticket}"
    rounded: "{rounded.ticket}"
    height: "24px"
  ticket-unused:
    backgroundColor: "transparent"
    textColor: "{colors.muted-ink}"
    typography: "{typography.ticket}"
    rounded: "{rounded.ticket}"
    height: "24px"
  ticket-torn:
    backgroundColor: "{colors.torn-wash}"
    textColor: "{colors.torn-red}"
    typography: "{typography.ticket}"
    rounded: "{rounded.ticket}"
    height: "24px"
  ticket-queued:
    backgroundColor: "{colors.sheet-grey}"
    textColor: "{colors.muted-ink}"
    typography: "{typography.ticket}"
    rounded: "{rounded.ticket}"
    height: "24px"
  panel:
    backgroundColor: "{colors.white-paper}"
    rounded: "{rounded.radius}"
    padding: "18px 20px"
  title-card:
    backgroundColor: "{colors.white-paper}"
    rounded: "{rounded.radius-sm}"
    height: "132px"
  now-strip:
    backgroundColor: "{colors.strip-ink}"
    textColor: "{colors.strip-paper}"
    rounded: "{rounded.radius}"
    padding: "16px 20px 18px"
  confirm-dialog:
    backgroundColor: "{colors.white-paper}"
    textColor: "{colors.ink}"
    rounded: "{rounded.radius}"
    padding: "20px 22px 18px"
    width: "460px"
---

# Design System: unified

## Overview

**Creative North Star: "The Evening Paper"**

unified reads like an evening paper about your own screen. The masthead carries a red wordmark block and a dateline that reports what the machine is doing today ("Friday 11 December · 3 arrived today · 3 downloading"); under it, five section tabs (four for members, without Settings) set in the paper's column-label voice. Pages open on a title over a soft hairline, sections sit under hairlines too, and lists are sheets of white paper laid on newsprint. Nothing floats on cards-in-cards, and nothing is divided by a heavy rule: structure comes from hairlines, tone and space.

The second idea is the cinema ticket. Every movie, episode, download and history entry shows its state as a small admission ticket with notches cut in both ends, and the ticket's condition is the state: booked (wanted) is a dashed ochre outline, printing (downloading) fills with red ink from left to right as bytes arrive, punched (in library) is solid ink with a hole through it, unused (not wanted) is faded, torn (failed) is red. The ticket always says the state in words as well. A title in the library is itself a larger ticket, its poster on a stub torn off along a dashed line.

The system refuses the *arr admin panel: grey cards, a coloured pill per status, a sidebar, and red sprinkled over every button. It is an operating tool for one owner on desktop and phone equally, so the paper metaphor stops where it would slow a task down: no decorative flourish carries no state.

**Key Characteristics:**
- Newsprint ground, white-paper surfaces, black ink type; only soft hairlines separate things, never heavy or double rules (the owner's rule).
- Red is the press stamp: the wordmark, the current tab, the main action, and everything downloading.
- The library lists what is already downloaded first.
- The ticket is the only state vocabulary; there are no other coloured status pills.
- Saira heavy for headlines, Saira semi-condensed capitals for labels and datelines, Source Serif for titles and prose.
- Flat paper: depth comes from rules and tone, with shadows only on posters and things that float.

## Colors

A warm newsprint palette in black ink and one red that marks the brand, where you are, the main action and what is downloading; every value has a dark-mode counterpart in `ui/src/styles/tokens.css`.

### Primary
- **Press-stamp Red** (#c8102e; hover Press-red Deep #a50e26; dark mode #d92c3f): the wordmark block, the mark under the current tab and settings section, the one main action on a page (`.button.primary`), everything downloading (the printing ticket, progress bars, the running count), and failure or a VPN or database alarm. Text on it is white.

### Secondary
- **Downloading Red** (`--downloading` #a50e26, wash #fbe3e6, fill #f4b9c1; dark #ff8a93 / #3d1a1d / #6e2631; bars `--bar` #c8102e on `--bar-track` #f1dcd9, on the ink strip `--strip-bar` #f0465a): everything downloading. The printing ticket, progress bars, the running count beside Activity, and the download rate in the masthead (the upload rate is muted).
- **Second Ink** (#233e66; dark #a9c4f6): info notices only.

### Tertiary (state inks)
- **Booked Ochre** (#7a5200 on Booked Wash #fbf0d6): wanted and searching, the "stuck" note on a stalled download, the VPN-off dot.
- **Ledger Green** (#2b6436 on Ledger Wash #e3efe3): confirmation in text only: "Saved" (`.ok`), VPN connected, the grabbed release row, a seed ratio ring. The in-library ticket itself is ink, not green.
- **Torn Red** (#b00d26 on Torn Wash #fbe3e6): failed state, error text, destructive intent on hover. Error notices use Error Ink (#8f0c22) on the same wash.
- **Warn Ink** (#6b4800 on #fbf0d6): warning notices.

### Neutral
- **Newsprint** (#f3efe5; dark #16140f): the page ground, and the colour the title-card notches are cut to.
- **White Paper** (#fffdf7; dark #1f1c17): panels, lists, tables, inputs, menus, the confirm dialog.
- **Sheet Grey** (#ebe5d8; dark #2a2620): hover fill, poster placeholder, ticket stub, queued ticket, selected rows.
- **Ink** (#1a1a1a; dark #efe9dc): text, rules, links, the active tab and pill, the punched ticket, checkbox accents.
- **Muted Ink** (#5b564c; dark #a9a08d): secondary text, labels, the unused ticket.
- **Hairline** (#d8d1c1): every separator: under page heads and section headings, under the tabs, between rows, between the front page and the library. Panels have no border.
- **Strong Rule** (#8a8270): outlines of buttons, inputs, pills and title cards, held at 3:1 or more against white paper.
- **The Now strip** (Strip Oxblood #3b1117, Strip Paper #f3efe5, Strip Muted #e2c4c4, Strip Track #5e2a32, bars #ff5f6e): a deep red slab for what is downloading, the colour of the press stamp darkened to a ground; in dark mode #3a1519.

### Named Rules
**The Press-stamp Rule.** Red marks the wordmark, where you are (current tab and settings section), the one main action on a page, what is downloading, and failure. Never links, labels, headings or decoration. Failed tickets are a red outline with a warning mark, so they stay distinct from the red fill of a download.

**The Hairline Rule.** Separate content with soft hairlines (`--line`), tone or space; never with ink, double or heavy rules. In dark mode an ink rule turns into a stark white line, which the owner explicitly rejected.

**The Ink Link Rule.** Links are ink, underlined at 1px with the underline at 40% until hover; title and card links (`a.plain`) carry no underline until hovered.

## Typography

**Display Font:** Saira Variable at weight 800 (fallback Arial Black), for the wordmark, page titles, section headings and the lead headline.
**Label Font:** Saira Variable at semi-condensed width (`font-stretch: semi-condensed`, fallback Arial Narrow), uppercase with 0.03 to 0.06em tracking, for datelines, tabs, column labels, facts lines and ticket text.
**Body Font:** Saira Variable at 15px/1.5 for interface text.
**Title and Prose Font:** Source Serif 4 Variable for card and item titles, overviews and the front page, where the paper reads as a paper.
**Mono:** the system monospace for release names in the log, paths and keys.

Both families ship as variable fonts from `@fontsource-variable` (Saira with its width axis).

### Hierarchy
- **Masthead** (800, 34px, line-height 1, -0.03em; 26px on phones): the "unified" wordmark only, white on red.
- **Lead headline** (800, 44px/1.02, -0.015em; 30px on phones): the front-page lead story on Library, the only display size above h1.
- **Display / h1** (800, 32px/1.1, -0.015em; 26px on phones; 40px in a media hero): the page title, one per page, inside `.page-head`.
- **Headline / h2** (800, 22px/1.15, -0.01em; 20px on phones): a section, over a hairline (`.section-head` or `section > h2`).
- **Title / h3** (Source Serif 700, 18px/1.25): a card or item title. Inside a `.panel` or the confirm dialog, a heading of either level renders as this serif card heading (19 to 20px).
- **Body** (400, 15px/1.5): interface text; 14px in rows, buttons and pills; 13px for meta lines.
- **Prose** (Source Serif 400, 17px/1.55, max 62 to 70ch): overviews and the lead story, which opens on a Saira drop cap.
- **Label** (700 semi-condensed, 13px, uppercase, 0.05em, muted): column labels, date headings and the dateline (15px). Labels follow or sit beside what they describe.

### Named Rules
**The Three Levels Rule.** h1 the page, h2 a section, h3 a card; levels never skip, and a page has exactly one h1.

**The Meta-after Rule.** Facts about a title (kind, year, what arrived and when) go in a meta line under or after the title, never as a label above it.

## Layout

- **Container:** masthead and `main` share a 1280px max width with 24px gutters (16px on phones). Settings narrows to a 200px nav column beside a 760px content column (1040px total).
- **Breakpoint:** one, at 720px. At or below it the five tabs move to a fixed bottom bar, search collapses to an icon, the dateline only shows when it carries news (on its own line), and multi-column grids fall to one column.
- **The tab bar:** `--tabbar` is 0 on desktop and `60px + env(safe-area-inset-bottom)` on phones. `main` pads its bottom by it, and anything sticky at the bottom sits at `bottom: var(--tabbar)`.
- **Grids:** title cards `repeat(auto-fill, minmax(330px, 1fr))` with 14px gaps; Now items `minmax(260px, 1fr)`; Discover posters `minmax(160px, 1fr)`; the front page `2fr / 1fr` with a hairline between lead and briefs; media hero `220px` poster column.
- **Spacing rhythm:** 4, 8, 12, 16, 24, 32px, with 14px and 18px used inside headings and panels. Sections sit 32px apart (24px on phones); a page head leaves 24px (18px on phones).
- **Rows wrap, never squeeze:** list rows `flex-wrap`; a long release name takes `flex: 1 1 16rem; min-width: 0` and side facts drop below.
- **Measure:** prose holds to 62 to 70ch.
- **Touch:** under `pointer: coarse` every button, icon button, pill and checkbox row is at least 44px.

## Elevation & Depth

The paper is flat. Structure comes from hairlines (under page heads, section headings, the tabs and the front page, and between rows) and from tone (newsprint ground, white-paper sheets, sheet-grey fills). Shadows appear only where something is a physical object lying on the paper (a poster) or floats above it (menus, the confirm dialog).

**Shadow Vocabulary:**
- **Lead poster** (`0 6px 20px rgb(0 0 0 / 0.18)`): the front-page lead poster and the media hero poster.
- **Small poster** (`0 2px 6px rgb(0 0 0 / 0.2)`): posters on ticket stubs and in add results.
- **Card lift** (`filter: drop-shadow(0 8px 12px rgb(0 0 0 / 0.12))` with a 3px rise): a title card under a fine pointer only.
- **Floating menu** (`0 10px 28px rgb(0 0 0 / 0.18)`): search results and the More menu, always with a 1.5px ink border.
- **Dialog** (`0 18px 48px rgb(0 0 0 / 0.28)`): the confirm dialog, over a `rgb(22 20 15 / 0.45)` backdrop.

### Named Rules
**The Flat Paper Rule.** Panels, lists, tables and the Now strip carry no shadow; if a surface needs separating, it gets a hairline or a tone step, not a lift.

## Shapes

- **Controls** (8px): buttons, inputs, selects, icon buttons, segmented controls, menus.
- **Sheets** (10px, `--radius`): panels, lists, tables, notices, the Now strip, the confirm dialog.
- **Posters and title cards** (6px, `--radius-sm`); small posters 3 to 4px.
- **Tickets** (3px) with semicircular notches (5px radius) masked out of both ends; the punched ticket adds a 3.5px hole near its left end. The title card cuts 10px notches top and bottom where its stub tears off, filled with the page colour.
- **Pills** (999px): filters and the running-count badge.
- **Borders:** 1.5px Strong Rule on interactive outlines, 1px Hairline on sheets, 1.5px ink on floating surfaces and the segmented control.
- **The wordmark** is the one square-cornered red block.

## Components

### Buttons
Outlined paper buttons in a strict role order; the role, not the colour, is chosen first.
- **Default** (`.button`): transparent, 1.5px Strong Rule outline, 14px/600, 44px high, 8px radius, 16px padding, 8px icon gap. Hover fills Sheet Grey and inks the border; active nudges down 1px.
- **Primary** (`.button.primary`): Press-stamp Red with white text, hover Press-red Deep. At most one per page.
- **Ink** (`.button.ink`): solid ink, the strong second action, and the confirm button of a non-destructive confirmation.
- **Danger** (`.button.danger`): ink outline at rest; on hover the border and text turn Torn Red over Torn Wash. `.danger.solid` (solid Torn Red, white text) appears only inside the confirm dialog.
- **Quiet** (`.button.quiet`): no outline until hover, for actions repeated down a list. **Small** (`.small`): 36px, 13px, grows to 44px on touch.
- **Disabled:** muted text on Hairline; filled variants turn Sheet Grey.
- **Icons** are lucide-react at 16 to 20px beside a text label.

### Pills and segmented controls
Filters are a wrapping row of 40px pills (1.5px outline, 999px radius, 14px/600) with a tabular count at 70% opacity; the chosen pill fills with ink and its count goes to full contrast. State uses `aria-pressed` on buttons or `aria-current="page"` on links. On phones the Library filter row scrolls sideways edge to edge. The segmented control is an ink-bordered group whose chosen segment fills with ink.

### Inputs
44px, 8px radius, 1.5px Strong Rule border on White Paper, red caret; hover and focus ink the border. Field labels are 13px/600 above the control. Checkboxes and radios take the ink accent.

### The state ticket (signature)
`<StateBadge state label percent>`: 24px high, 12px semi-condensed capitals at 0.06em, tabular numbers, notched ends. States: `wanted` booked, `searching` booked with a pulsing dot, `queued` dashed grey, `downloading` printing (pass `percent` and the red ink fills to it, animated over 0.6s), `imported`/`done` punched, `ignored` unused, `failed` torn (red outline with a warning icon). The label always names the state. A ticket whose state changes while in view arrives in its own way (see Motion).

### Title card (signature)
A library title as a cinema ticket: an 84px stub (72px on phones) holding the poster on a state-tinted ground (booked wash when wanted, downloading wash when downloading, a greyed poster when not wanted), a dashed tear line with notches top and bottom, and a body with the serif title, a 13px meta line and the state ticket. The whole card is the link; a 4px red progress line runs along the bottom while it downloads. Hover inks the border and adds the card lift.

### The Now strip
Library opens on what is running. While anything runs it is a deep oxblood slab (10px radius, 16px 20px padding): an uppercase "NOW" headline, a tabular summary, the search schedule and a Search button in strip colours, then a grid of items, each with a serif title, percentage, release name, a red progress bar (`--strip-bar`) on the strip track and a meta line (stalled downloads explain why in ochre). When idle it collapses to one line on the page over a hairline.

### Front page
The latest arrivals as a front page under the Now strip: a lead story (180px poster, 44px headline, a semi-condensed meta line after it, a serif overview with a drop cap, up to five arrived episodes) beside a column of briefs (small poster, serif headline, meta line), closed by a hairline. On phones the briefs drop under the lead.

### Panels, lists and tables
Panels are white-paper sheets with no border (10px radius, 18px 20px padding, 14px gap) whose heading is always the serif card heading. Lists are one sheet with hairline-divided rows (10px 16px). Release tables put semi-condensed muted column labels over a hairline, 10px 12px cells, the grabbed row in Ledger Wash, rejected rows muted.

### Navigation
Masthead: wordmark, dateline (today's date and news; a VPN or database alarm in red), search (ink-bordered input with a `/` hint and a results menu) and, at the right end of the tabs, the download rate in red (upload muted), the VPN status, and who is signed in: their name, muted ("Owner" for the password, which names no one; nothing when no sign-in is needed), and a quiet **Sign out**, icon only below 960px. On phones the status, name and sign-out sit beside the search icon, the name cut short at 9 characters. Tabs: semi-condensed 16px capitals, muted until current, the current one underlined with a 4px red mark, the line under the tab row a hairline. On phones the tabs become a fixed bottom bar of five icon-over-label buttons with a 3px red mark above the current one; the running count sits on the Activity icon. The mark is one element for the whole row that slides to the tab that becomes current (see Motion).

### Notices and feedback
`<Notice kind>` in info (second-ink wash), warn and error tints with a faint border; errors use `role="alert"`, others `role="status"`. Spinners are 16px ink rings; while data reloads, old content dims to 50% rather than moving. Empty states teach: a centred h2 naming what is missing, a sentence on how to get it, and the action.

### Confirm dialog
`useConfirm()` opens a native `<dialog>` (max 460px, 1.5px ink border, 10px radius, dialog shadow) with a serif title naming action and object, a muted body naming the cost and whether it can be undone, and Cancel (focused) beside a confirm button named for the action: `.danger.solid` when destructive, `.ink` otherwise. Escape and the backdrop say no. On phones the buttons stack, confirm on top.

### Disclosures
`<summary>` uses the app's own chevron (a 6px rotated corner that turns 90 degrees over 150ms), never the browser triangle. Menus (More) are ink-bordered white sheets whose destructive items sit below a hairline in Torn Red.

### Members' view
Everyone who signs in with Jellyfin uses the same app; members (Jellyfin's people who aren't its admins) get it without the machinery, decided once from `GET /api/me` (`MeContext` in `ui/src/me.tsx`). There is no separate look: the same paper, tickets and title cards, with less on them.
- **Masthead:** four tabs, no Settings; at the right end of the tabs (on phones beside the search icon) their name and **Sign out** as for admins, without the VPN status. The dateline carries no VPN or database alarm.
- **Library:** under the front page, **For you**: a section head, a one-line muted note ("What you've asked for."; admins signed in with Jellyfin read "…with your Jellyfin account") and beside it **Your space**, then their title cards in the shelf's order. Empty, the note says how to ask and offers Browse Discover. The rest follows as **From everyone else** with the usual filters. The owner, signed in otherwise, keeps one **Library** shelf.
- **Your space** (`SpaceMeter` in `ui/src/asking.tsx`): a label and the figures over an 8px ink meter on sheet grey that fills over 600ms and turns torn red when full, with a muted line under it; out of space, a warn notice says what to do. No limit, a plain muted line; admins, nothing.
- **A title:** no quality row, Browse releases, Remove… panel or episode actions. The actions row has **Get it** (primary) for a movie nobody wants, Subtitles, and **Withdraw** (default) or **Remove** (danger), whichever applies, each behind the confirm dialog saying what happens to the files. Under it, over a hairline, a sentence on what of it is theirs beside Your space. Each season says whose it is under its summary, and its actions are the ticket **Ask for this season** / **Ask for the rest**, **Withdraw** and **Remove season**. The season pills mark theirs with a small ink dot, and the page opens on their latest. Admins instead see "Asked for by …" under the facts.
- **Asking for a show** (`SeasonPicker`): the confirm dialog's sheet with a checklist of seasons over hairlines, those nobody asked for ticked, taken ones muted ("Already asked for"), and an ink **Get N seasons**.
- **Words:** no grab, release, indexer, peers, seeding or quality profile where members see them: "Looking for it", "Waits its turn", "Download started", "Ready to watch", "Not found yet; unified keeps looking."
- **Sign-in page** (`signin/`, `ui/src/signin`, a small entry of its own outside the app's sign-in wall): the masthead's wordmark with "Sign in" as its dateline over a hairline, no tabs (`--tabbar` 0). It opens on "Who's watching?": Jellyfin's people as 88px pictures with the poster radius and small-poster shadow (an initial on sheet grey when they have none), lifting under the pointer, plus "Someone else"; the one picked is laid down on the sign-in sheet above the password field. Under it sit sheets for the other ways in, single sign-on (as the Jellyfin account) and Quick Connect, whose code is stamped on in ink; below, small and muted, the owner's own way in. Signed in, everyone goes on to the app.

## Motion

The paper is alive: pages come in, tickets are printed, punched and torn in front of you, and everything you press gives a little under the finger. Motion carries state or feedback, and it never stands between the owner and the next click: nothing blocks input, anything on a frequent path settles within about 400ms, and what the keyboard does is instant.

### Tokens (`tokens.css`)
- **`--ease-out`** `cubic-bezier(0.23, 1, 0.32, 1)`: things arriving and responding (entrances, presses, menus, progress).
- **`--ease-in-out`** `cubic-bezier(0.77, 0, 0.175, 1)`: things travelling across the page (the tab mark, tickets re-sorting).
- **`--ease-stamp`** `cubic-bezier(0.2, 1.6, 0.4, 1)`: stamps and punches, which overshoot and land.
- **`--dur-press`** 120ms (press feedback), **`--dur-fast`** 160ms (hover and colour), **`--dur-base`** 220ms (menus, notices, the dialog, the page fade), **`--dur-enter`** 360ms (a piece of a page coming in), **`--dur-stamp`** 420ms (a ticket stamped or punched). Progress follows data over 600ms.

### What moves, and why
- **Between pages.** A new path's content fades up into place (opacity and 6px, 200ms ease-out, Web Animations, `usePageFade` in App.tsx) while its frame holds still (the title row, and Settings' list of sections), while the tab mark slides; the page is never snapshotted or frozen (a View Transition was tried and looked glitchy, as the mark and the new page's entrance played under a frozen snapshot). Filters (query changes) never fade the page. Rows of filter choices get the same sliding red underline as the tabs (`useSlidingUnderline` in motion.tsx).
- **The tab mark.** One red mark slides to the tab that becomes current over 280ms on `--ease-in-out` (`useTabMarker` in `App.tsx`; a `scaleX` on desktop, where tabs differ in width, a translate on the phone's equal tabs). It is placed without sliding on load and when fonts or the window change the tabs' size. On phones the new tab's icon pops (`--ease-stamp`), and an icon gives (scale 0.86) under the thumb.
- **A page's pieces coming in**, the first time a view shows its data: a rise (fade and a 3 to 16px lift on `--ease-out`, `--dur-enter`) with gaps that shrink down the group (45, 40, 35… ms, capped at 256ms) so it reads as one wave. Library: Now strip, then the lead poster laid down on the page (a slide and a 4° turn that flattens, 460ms), its story, the briefs, the shelf head and the tickets. A title's page: poster laid down, title, facts and actions, then the season. Activity: the machinery line, downloads, queue, seeds. History days, calendar days, Discover posters, settings sections and storage folders come in the same way, as do empty states.
- **Two ways in.** `.stagger` animates children as they are inserted, for lists that never reorder by themselves (so "Show older" days and a new page of posters come in too). `data-enter` (from `useEntrance`) is on for 1.2s after a view first shows its content; `.enter` and `.enter-each` inside it animate only then, for views that the 3 to 10 second status poll re-renders and reorders, which must not come in again.
- **Picking a season** brings in the season as one piece and prints its episodes onto the sheet quickly (260ms each, gaps halved).
- **Filtering or sorting the shelf** (`useFlip`): tickets that stay glide to their new places (380ms, `--ease-in-out`), those that join rise in a few at a time, those that leave go at once. Only cards on screen move, and a second change mid-glide starts from where the cards are.
- **Tickets changing state in view.** Booked and others are stamped on (a scale from 0.88, 220ms). Punched (in library) thumps down from 1.18 and a 5° tilt as its hole is punched through (the mask hole grows from nothing, overshoots and settles, `--dur-stamp`); the title card around it gives a small bump, and a "New" stamp is pressed on the stub. Printing (downloading) prints from empty to its percentage. Torn (failed) shudders.
- **A search's results arriving** (Releases). Each indexer is a line that settles where it stands (searching with a spinner and a seconds count, answered, failed in red, skipped) and fades its note in as it changes; the releases are a table whose rows glide to their new places as each answer re-ranks the list, while new ones rise in, a few at a time (`useFlip`, as the shelf does). When all have answered well the lines fold into one.
- **Progress.** Bars, the title card's progress line and the printing ticket are full-width fills slid or scaled with `transform` (600ms `--ease-out`), and fill from empty when they first show. While bytes move a sheen runs along the bar (1.8s loop). Numbers that change while on screen count to their new value (`CountUp`: pill counts, section counts, the dateline, the Now strip's percentages) in tabular figures; screen readers get only the final value. The Activity count badge pops when it changes.
- **Feedback.** Buttons scale to 0.97 under a press (`--dur-press`), pills to 0.95, icon buttons to 0.92; colours change over `--dur-fast`. A pill just chosen settles in from 0.94. On a fine pointer a title card lifts 3px with a drop-shadow and its poster tips 2.5°, front-page and Discover posters lift, and the wordmark tips 2°.
- **Things that open.** The search menu drops 4px into place in 140ms (fast, as it opens with the field, by key as often as not); the More menu grows from its button's corner (160ms); the confirm dialog rises from 10px and 0.96 over 220ms with its backdrop fading, and closes at once; the phone's search field drops in; notices and the offline bar slide down 4px. A spinner only shows after 200ms, so a quick load shows none.
- **Alive while something happens.** The searching ticket's dot pulses, the download arrow beside the rates drips, the VPN-down dot rings out, the save bar rises from the bottom edge.

### Reduced motion
Under `prefers-reduced-motion: reduce` there is no page fade, no slide, lift, tilt, scale or glide, and no stagger: groups fade in together (200ms), state changes fade (150ms), the tab mark and progress jump, numbers change at once, and loops (sheen, drip, alarm ring, searching dot) stop. The spinner still turns, slowly.

### Performance
Everything moves on `transform`, the individual transform properties, `opacity`, or a compositor-friendly `filter` (the card's drop-shadow). The two exceptions are small and rare: the punched ticket's hole (a mask radius on a 24px element, 420ms) and colour transitions. Delays live on each element (`--d`, `--d0`), never on a parent driving its children, and count-ups write to the DOM directly, not through React state.

## Do's and Don'ts

### Do:
- **Do** show every movie, episode, download and history state with `<StateBadge>`, and let its label say the state in words.
- **Do** keep red to the wordmark, a single `.button.primary` per page, and failure.
- **Do** print progress in red (`--bar` #c8102e on `--bar-track` #f1dcd9) and give every `ProgressBar` a `label`.
- **Do** open each page with `.page-head`: one h1, an optional one-line muted facts paragraph, actions at the right, a hairline beneath.
- **Do** ask before anything that cannot be undone with `useConfirm()`, naming the object in the title and the cost in the body.
- **Do** keep every touch target at least 44px under `pointer: coarse`, and keep bottom-sticky elements at `bottom: var(--tabbar)`.
- **Do** move things with the Motion tokens (`--ease-*`, `--dur-*`) on `transform`, the individual `translate`/`scale`/`rotate` properties and `opacity`; keep anything on a frequent path at or under 400ms, and give every animation a `prefers-reduced-motion: reduce` fallback (a fade, or nothing).
- **Do** bring a list in with `.stagger` when it never reorders by itself, and with `data-enter` + `.enter`/`.enter-each` (`useEntrance`) when the polled status reorders it.
- **Do** take every colour from `tokens.css`, so dark mode follows from the tokens.

### Don't:
- **Don't** add coloured status pills or badges beside the ticket; it is the only state vocabulary.
- **Don't** use red for links, labels, headings, counts, progress or decoration.
- **Don't** put an eyebrow or kicker label above a heading; facts go in a meta line after the title.
- **Don't** skip heading levels or use more than one h1 on a page.
- **Don't** use `window.confirm`, or a confirm button labelled "OK".
- **Don't** use emoji or unicode glyphs as icons; use lucide-react beside a text label.
- **Don't** use `role="tab"` for filters; pills take `aria-pressed` or `aria-current`.
- **Don't** shadow panels, lists, tables or the Now strip; separate them with hairlines and tone.
- **Don't** hard-code colours in area stylesheets.
- **Don't** animate what the keyboard does (arrow keys in the search menu, `/`, Escape), let anything entering block a click, or let data that polls in re-run an entrance.
- **Don't** animate `width`, `height`, `top`, `left`, margins or padding; progress fills are full-width layers slid with `transform`.
