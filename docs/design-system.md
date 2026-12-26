# Tsune design system

The design system is the look of Tsune's web app, which we call Ledger, and the rules that keep it.
Every frontend change in `web` builds against it. In Ledger only state has
colour, so a failed job is the first thing that an operator sees.

[`design-system/tokens.css`](design-system/tokens.css) has every value, and this page says when to use
each one. The mock in [`design-system/index.html`](design-system/index.html) shows them in light and
dark. The public site has a look of its own, and
[Public site](public-site.md#look-of-the-site) has its rules.

## Build a screen

1. Build the screen from the [primitives](#primitives) in
   `web/src/components/ui/`.
2. Take every colour, size, radius, duration and font from a token in `tokens.css`.
3. Give colour only to a state, as the [three rules](#the-three-rules) say.
4. Write the copy by the [voice](#voice) rules.
5. Run the browser gate, as [Web app](dev/web.md#check-the-screens) says. It runs
   Hallmark's sloplint too.
6. Fix every `FAIL` of sloplint.
7. Fix or waive every `REFLEX`. Put a waiver in the first comment of `styles.css`, in the form
   `/* Hallmark · waive <gate> · <evidence> · <reason> */`.

## Change a token

1. Change the value in [`design-system/tokens.css`](design-system/tokens.css) and in
   `web/src/styles.css`.
2. Run the web app's unit tests. `design-tokens.test.ts` fails when the two files differ, or when a
   colour pair does not pass WCAG AA.
3. Open [`design-system/index.html`](design-system/index.html) in a browser, and look at the value
   in light and dark.

## Add an empty-state figure

1. Pick a figure from `@lucasmarkes/hairline` that fits the moment.
2. If no library figure fits, draw a new one with `/hairline-create`, and say why in the pull request.
3. Add a row for the moment to the table in `figure.tsx`, and to [Figures](#hairline-figures).
4. Pass `figure="<moment>"` to `EmptyState`.

## The three rules

- **A hue never decorates.** No coloured brand mark, no accent links, no coloured "Admin" or
  "Default" badge.
- **A state is never colour alone.** Each badge is an icon and a word, and the icon differs for each
  state. A step lamp, which is colour alone, always carries the word of its state for a screen
  reader.
- **Nothing animates except a running job.**

On a Toyota line, a machine stops itself when something goes wrong, and a person comes to look. The
andon is the lamp that tells the floor which line stopped. So a colour on screen always means that a
job or a step is in a state. The layout is dense, because an operator scans forty jobs
and does not read a page.

## Colour

### Andon status palette

Each state has one family of three tokens, named by its meaning:

| Token | Use | Contrast |
| --- | --- | --- |
| `--status-<state>` | The solid: an icon that stands alone, a step lamp, a progress bar, a chart mark | At least 3:1 on every ground |
| `--status-<state>-tint` | The ground of a badge. It is translucent, so a badge sits on any surface | none |
| `--status-<state>-fg` | The word and icon of a badge, and status text | At least 4.5:1 on its tint and on every ground |

The solid is never under text, and text never takes the solid. A chart series takes a solid only when
it is a state, such as the runs that failed. Any other series is a neutral step of ink.

| State | Means | Icon (lucide) |
| --- | --- | --- |
| `stopped` | Failed. The line waits for someone to look. | `octagon-x` |
| `attention` | Waiting on a person: a gate, an approval, a review. | `hand` |
| `running` | A runner holds the job, it waits for CI, or Tsune closes its pull request. | `loader-circle`, spinning |
| `queued` | Accepted, no runner yet. | `clock-3` |
| `done` | Finished. A merged pull request is done too. | `check`, or `git-merge` when merged |
| `cancelled` | Stopped on purpose. Nothing to fix. | `ban` |

`queued` and `cancelled` are both grey on purpose, because neither needs anyone.

### UI states

`job/states.ts` maps each state of a job, a step and a run onto the palette, with its word. These
choices are not obvious from the names:

- A job that waits for CI is `running`, because it needs nobody. An eval job with an open pull request
  is `running` for the same reason. Its word is "Closing", because Tsune closes that pull request.
  The Evals page shows the outcome of the replay instead.
- A step that someone sent back is `cancelled`, with the icon `undo-2`. A skipped step and a pending
  step also have icons of their own, so they do not read as cancelled or queued work.
- A runner that does not respond is `stopped`. A busy one is `running`, and an idle one is `done`.
- An open pull request is neutral, a merged one is `done`, and one closed with no merge is
  `cancelled`.
- A low or medium risk is neutral, and only a high risk is `attention`.

A **neutral badge** is the badge for anything that is not a state, such as a role, "Default",
"Required" or a pipeline name. It has a `--color-background-hover` ground and
`--color-text-secondary` text. It never takes a status hue.

### Surfaces, ink and hairlines

Light is the reference theme. The app follows `prefers-color-scheme`, and there is no picker.

| Token | Use |
| --- | --- |
| `--color-background-sunken` | step logs, code wells, the sidebar and the top strip |
| `--color-background-body` | the ground of a screen without the shell, such as sign-in |
| `--color-background-surface` | tables, panels, cards |
| `--color-background-overlay` | menus, popovers, dialogs |
| `--color-background-hover` | a row under the pointer, the current nav item, neutral badges |
| `--color-border-subtle` | the hairline: dividers, table rules, panel edges |
| `--color-border-strong` | scrollbars, separators that must show, a dark step lamp |
| `--color-border-control` | inputs, checkboxes, secondary buttons |
| `--color-text-primary` | body text, titles |
| `--color-text-secondary` | meta, table heads, labels |
| `--color-text-tertiary` | timestamps, disabled text, placeholders |
| `--color-accent`, `--color-accent-hover`, `--color-on-accent` | the primary button: ink, with the ground as its text |
| `--focus-outline-color` | the focus ring, 2px solid, 2px offset |
| `--color-scrim` | behind a dialog. It is solid, never blurred |

- The four surfaces are opaque. Hover and the two hairlines are ink at low alpha, so they read the
  same on any surface.
- The control border is opaque, because the edge of an input must reach 3:1 on its own.
- In light, a panel is white with a hairline and `--shadow-low`. In dark, each step up is lighter, and
  `--shadow-low` is a top-lit edge. An overlay adds `--shadow-med`.
- Never put a card inside a card. A panel inside a panel becomes a section of it, with a divider.

### Contrast

Every text token has at least 4.5:1 on every ground. Focus, the control border, the accent and each
status solid have at least 3:1. A ground is one of the four surfaces, or the hover colour over one of
them. `design-tokens.test.ts` measures each pair.

## Type

Text is Geist. Logs, job IDs, commit SHAs, durations, step names, model IDs and inline code are Geist
Mono. The two faces come from one drawing, so they share a baseline at one size.

| Token | Use |
| --- | --- |
| `--text-xs` (12px) | table heads, badges, meta, timestamps, step lamp labels |
| `--text-sm` (13px) | table cells, logs, secondary text |
| `--text-base` (14px) | body, controls, nav |
| `--text-md` (16px) | section heads (`h2`), dialog titles |
| `--text-lg` (24px) | page titles (`h1`), the job title on its page, a figure's number |
| `--weight-normal` (400) | body |
| `--weight-medium` (500) | headings, and emphasis in a row |
| `--weight-semibold` (600) | rare: the wordmark, the title of a banner, a `strong` inside a sentence |

- The names of the weights do not start with `--font-weight-`, because sloplint counts every
  `--font-*` token as a family and fails the build at five.
- A heading has one colour (`--color-text-primary`) and sentence case. Size carries the hierarchy,
  not weight.
- Numbers that line up, such as durations, counts and costs, use `tabular-nums`.
- Do not add letter-spacing to text under 16px, and do not transform text to uppercase.

## Space, shape and density

### Spacing

Spacing is a 4px grid, `--spacing-1` to `--spacing-12`. Nothing goes between the steps.

| Place | Spacing |
| --- | --- |
| Page padding | `--spacing-6` top, `--spacing-8` sides on desktop, `--spacing-4` under 48rem |
| Between blocks on a page | `--spacing-6` |
| Inside a panel | `--spacing-4` padding, `--spacing-3` between rows of fields |
| Table cells | `--spacing-3` horizontal, no vertical padding (the row height sets it) |

### Radius

| Token | Use |
| --- | --- |
| `--radius-none` | table rows, anything flush inside a container |
| `--radius-inner` | badges, `kbd`, inline code, the step lamp |
| `--radius-element` | buttons, inputs, menu items, pipeline nodes |
| `--radius-container` | panels, tables, dialogs, popovers |

Do not use a pill radius. A status badge is a 2px tag, not a capsule.

### Density

The heights are fixed, so that rows line up:

| Token | Use |
| --- | --- |
| `--size-row-compact` (28px) | step rows and log lines inside a job |
| `--size-row-default` (44px) | job rows, settings rows |
| `--size-row-touch` (48px) | any list under 48rem wide |
| `--size-element-sm` (28px) | buttons and inputs inside a row or a toolbar |
| `--size-element-md` (32px) | the default button and input |
| `--size-element-lg` (36px) | the one primary action on a form page |
| `--size-hit-target` (44px) | the minimum touch target. Extend it with padding or a pseudo-element, not a bigger box |

- Table heads are 32px.
- Under 40rem, a job row keeps only state, title and updated. The rest moves to the page of the job.
- Tables beat cards: a list of things with the same fields is a table.

### Width

Lists, tables and logs run the full width of the page, so a long job title or log line has room.
These are Jobs, Runners, Automations and the page of a job. A person reads every other page from top
to bottom. Such a page is at most `--size-page` wide and sits in the centre. Inside either, a form
keeps `--size-form`, and prose keeps `--size-prose`. `e2e/layout.spec.js` holds the rule at 1920px.

## Step lamp

The step lamp is the one signature detail of Ledger. `StepLamp` is an 8px square with 2px corners:

| Look | When | Drawn as |
| --- | --- | --- |
| Lit | the step has a state | the solid of the step's state |
| Dark | the step is `queued`, planned but not run yet | no fill, an outline in `--color-border-strong` |
| Labelled | optional | the step's name beside it in Geist Mono |

The label takes the text colour of the state for `stopped`, `attention` and `running`, and neutral
ink for the rest. A lamp never blinks or pulses.

Use the lamp wherever the steps of a job appear as a row of states. A step on the timeline of a run
keeps its state icon instead. That is where a person reads what each step did, and the shape of the
icon tells the states apart without colour.

The step of a pipeline has no state until a job runs it, so Pipelines draws each step as an
`UnlitLamp`. The outline of a gate is in the `--status-attention` solid, because a gate will stop the
job for a person. To a screen reader, an unlit lamp says only “gate”, and never the word of a state.

## Motion

Motion shows a change of state and nothing else.

| Token | Use |
| --- | --- |
| `--duration-fast` | hover, press, colour changes |
| `--duration-medium` | disclosure, popover, menu, toast in |
| `--duration-slow` | dialog, drawer |
| `--duration-spin` | one turn of the running icon |
| `--ease-standard` | colour and state changes |
| `--ease-entrance` | things that appear |

- Animate only `color`, `background-color`, `border-color`, `opacity` and `transform`. Never use
  `transition: all`.
- The running icon is the only motion that loops. A stopped job never blinks, because flashing is an
  accessibility hazard.
- New log lines and new rows appear without animation. Nothing reveals on scroll.
- Under `prefers-reduced-motion: reduce`, every transition drops to 0.01ms and the running icon
  stands still. The word still says Running.

## Icons

Tsune uses [lucide](https://lucide.dev). The provider sets the stroke width once, at 1.75, because
icons at the default of 2 look heavy beside Geist. `--size-icon-sm` is for badges and table rows,
`-md` for buttons, nav and inputs, and `-lg` for empty states and page heads.

- An icon beside a word is `aria-hidden`. An icon-only button has an `aria-label`, and a tooltip with
  the same words.
- Use one icon for each meaning across the app. Use the icons of the palette only for those states.
- Never use an emoji as an icon, and never use a decorative dot for status.

## Mark

The mark is an andon cord that hangs from its rail, drawn as a J. Any worker can pull the cord to
stop the line. [`design-system/mark.html`](design-system/mark.html) shows its construction, sizes
and lockup in both themes.

- **Colour.** It is ink, never a hue, never on a tile and never outlined.
- **Source.** `BrandMark` in `components/ui/brand.tsx` is the source. The favicon of the app and
  the two marks in `.github/assets/` are copies, because each follows a theme in another way.
  `src/components/ui/brand.test.ts` fails when a copy differs.
- **Lockup.** The mark is 20px beside "Tsune" in Geist semibold, with a gap of 8px. The smallest size
  is 16px.
- **State.** Only the favicon of the app can show state on the cord. The handle then takes the colour of
  the worst job: stopped, then attention, then running.

## Hairline figures

Use [Hairline](https://www.npmjs.com/package/@lucasmarkes/hairline) figures in two places only:
empty states and sign-in. Never put a figure in these places:

- in a list that shows data
- on a list that a filter or a view narrowed to nothing. It is not empty, so it says how to widen it
  instead.
- on a screen that already has a figure
- in a panel, as decoration

Home's Needs you is the one empty state on a screen that can show data elsewhere. Nothing that waits
on you is the news that Home exists to give.

| Moment | Figure | Why |
| --- | --- | --- |
| Nothing waits on you (Home's Needs you) | Andon, Tsune's own | A signal tower with every lamp dark |
| No jobs yet | Line, Tsune's own | A bare conveyor |
| No runners connected | Rack, Tsune's own | An empty rack |
| No evals yet | Balance, Tsune's own | Two empty pans, live and staged |
| No automations yet | Relay | A hub that passes a signal down its branches: work that starts itself |
| No repositories connected | Branches | A commit graph: the repository that a job works on |
| No projects yet | Drawer | A filing cabinet whose drawer holds nothing yet |
| Sign-in | Padlock | The lock that you open by signing in |

- **Layout.** An empty state with a figure stacks the figure over its heading, its text and at most
  one action, centred. Without a figure, it aligns left.
- **Motion.** A figure moves only under the pointer, and under `prefers-reduced-motion` not even then.
- **Loading.** The app loads the code of a figure the first time that the figure shows. If the code
  fails to load, the empty state keeps its words.
- **Ground.** The plate of a figure must be the colour that the figure sits on. Sign-in sits on the
  page, so it passes `ground="body"`.
- **Tsune's own figures.** They are in `components/hairline/`. The package does not export its
  drawing kernel, so `kernel.js` is an unchanged copy, and its first line is the hash of the copy.
  `LICENSE` there is the notice of the library.

## Primitives

The shared components are in `web/src/components/ui/`. Open `#/gallery` in the
running app to see every component in every variant. Nothing links there. Use this table where two
components look alike:

| Component | Use it for |
| --- | --- |
| Banner | The line stopped and a person must act, as when runs are queued and no runner is online |
| Notice | News that does not stop the page, such as a job that no runner can take |
| ErrorBanner | A load or an action that failed |
| Problem | One thing set up wrong, said where it shows, with a link to the guide that fixes it. `attention` is for a branch that no check guards, and `stopped` for a repository that Tsune cannot read |
| Disclosure | With a `title`, a section of the page that opens. Without one, its summary is the whole line |
| DescriptionList | `inline` for the facts under a title. `rows` for a page of facts, each with its hint |
| StatusIcon | The icon of a state beside a word that says the state |
| TextLink | A link inside text: ink and underlined, never a hue |

## Voice

These rules apply to the text of the web app. Text in the web app can use contractions.

- **Sentence case everywhere**: page titles, buttons, table heads, nav, badges. "Pull request", not
  "Pull Request" or "PULL REQUEST".
- **Buttons are a verb and its object**: "Start job", "Retry step", "Cancel job", "Approve". Never
  "Submit", "OK", "Yes". A destructive button says what it destroys: "Revoke token".
- **States are words, not verbs**: "Failed", "Needs you", "Running". Not “Failing…” or “Is running”.
- **Errors** say what broke and what to do:
  "Couldn’t reach the runner. It last checked in 4m ago. Check the runner’s logs, then retry."
- **Empty states** say what belongs here, then the one action that fills it.
  "No jobs yet. Start one from an issue, or with New job." plus a single button. No
  "Nothing to see here", no exclamation marks.
- **Punctuation.** Use typographic quotes and apostrophes (’ “ ”). Use no em or en dashes in copy.
  Do not join meta strings with middle dots. Give each fact its own column or line.
- **Full stops.** Labels, buttons, badges, table heads and one-sentence captions end without a full
  stop. Only text of two or more sentences keeps its full stops.
- **Numbers and times.** Write numbers as digits. Write relative times as "9m ago", "2h ago" or
  "just now", and put the full timestamp in a `title` or tooltip.

## Information architecture

Tsune promises two things: you can see what runs, and you can see what waits on a person. Both are
one click or one keystroke from any page. For each screen, one module works out every row, such as
`src/features/home/home.ts` for Home. The components only render them.

### Navigation

| Group | Pages, in order | Why there |
| --- | --- | --- |
| Work, with no heading | Home, Jobs | What waits on you, then every job. You come here to act. |
| Factory | Pipelines, Agents, Automations, Evals | How the work runs, what starts it, and how you try a change to it before you reload it. |
| Operate | Runners, Insights | What runs the jobs, and how the line ran over days and weeks. |
| Settings | Settings, at the foot | People visit it and do not watch it, so it leaves the main list. |

`navigation` in `src/routes.ts` is the one list. The sidebar, the phone bar, the command palette and
the breadcrumbs all read it. The current item is `--color-background-hover` and weight 500, never a
hue.

### Shell

The sidebar and a slim top strip share the sunken ground, with no rule between them. The page sits
on one raised panel, inset 8px. On a desk the shell holds still, and the page scrolls inside its
panel. Outside a text field and with no dialog open, `[` hides the sidebar and shows it again.

A phone has no inset panel, because it cannot spare the room. The document scrolls, so that the
browser can fold its own bars away. The bottom bar has five items, never more. The top bar holds
Search, Settings and Sign out.

### Home

Home is the landing page, because both promises meet there. An address that the app does not know
opens Home, and nothing redirects the addresses that Home and Insights replaced. A new install opens
on Home too, and its Needs you lists what setup lacks.

- **Start job** is the only primary button of the page. **Save as automation** sits beside it. A
  viewer has no composer.
- Needs you lists setup problems, gates, held pull requests and failed jobs, in this order. In the
  second and the third, the one that waited longest is on top.
- An optional feature that is off is not a setup problem.
- A failure is there only for the person who started the job, and leaves after a week. The Failed
  filter of the Jobs list still has it.
- Home reads the first 200 jobs of the [inbox](../GLOSSARY.md). If the inbox has more, Needs you says so and
  links to Jobs.
- The shell loads the inbox and the setup, so the count in the nav, Needs you and the command palette
  never disagree.
- The side column holds numbers only.

### Insights

- A count moves by a share of itself (“+18%”). A share moves by points (“+3 points”).
- `GetStats` looks back 90 days at most. A range of 90 days therefore has nothing to compare with, and
  the page says so.
- Runs that failed take the `stopped` solid at the foot of a column. Runs that succeeded are ink.
- How often the merge gate was too loose comes before how often it was too strict, because it says
  whether auto-merge is safe.

### Command palette

⌘K on a Mac, Ctrl+K elsewhere, or **Search** opens the palette. It lists the gates that wait on you,
then actions, then every page that the role can see. Typing also searches the 100 most recently
changed jobs. A job ID that the palette did not load still offers to open that job.

The palette only goes places, and it never decides a gate. A keystroke that lands on the wrong row
must not approve anything. It is an ARIA combobox over a listbox. Escape closes it and gives the focus
back to whatever had it.

### Job detail

A job reads as runs, then steps, then what the picked step did.

- **Decisions come first.** A gate to approve, or a pull request held for a person, comes before the
  runs and the step panel. On a phone the decision therefore leads the page.
- **The pick.** Until a person picks a step, the panel shows the step that runs, that waits on a
  person, or that stopped the latest run. A tab that the step does not have shows its log.
- **The route.** The route belongs to the run and not to a step. The tab says so, and every agent
  step of the run shows the same route.
- **A gate before a trigger step.** When the step reads a file, the gate lists every job that an
  approval starts, with its whole prompt, before **Approve**.
- **The change at a gate.** A diff has no hue, because a hue is a state. An added line has the hover
  background and `+`, and a removed line has `−`. Each file takes one Tab for its lines, and the arrow
  keys move between them. **Send back** becomes the primary button once a comment has text.
- **A gate that takes the place of another one.** Its buttons are off for about a second, on this page and
  on Home. They have `aria-disabled` and not `disabled`, so that the browser keeps the focus. The focus
  then moves from a button to the panel or the row, and never to the button of a new gate.
- **A held pull request.** **Merge** opens a dialog that says why the pull request waits. Its button
  stays off until the person reads that reason. When the forge refuses a merge, the dialog stays open
  with the reason of the forge.
- **A queued job.** It has one row for each thing that holds it back. A row has the attention lamp
  when a person must fix it, and the queued lamp when it clears by itself.

### Factory

- Beside each pipeline, agent and automation sits how well it works, from the last 30 days.
- The page of an eval shows a better or worse figure in neutral ink, because it is not a state.
- While the factory directory differs from the live factory, the four pages open on a panel of the
  changes. The panel has a dashed hairline and no hue, because nothing in it runs yet.
- **Run eval** says that each replay opens a real pull request, which Tsune closes when the replay
  ends.
- A control plane split into roles cannot reload, so the panel says to restart it instead.
- Settings has no factory page.

### Settings

`settingsPages` in `src/shared/settings-pages.ts` lists the pages, and says which ones only an admin sees.

- An admin opens Settings on Projects. That is the one page whose settings change in the app and not
  in `config.yaml`. Anyone else opens Settings on My account.
- What setup still needs is not a page of Settings. It waits on Home, in Needs you.
- Each integration is Connected, Needs you, or Not set up. Not set up is a neutral badge, because
  nothing is wrong.

### Addresses

`src/routes.ts` has every address, and `routes.test.ts` holds each one. `redirectFor` replaces an
address in place, so Back does not return to it. It sends a person from a Settings page that their
role cannot open to the first one that it can. It sends a viewer from `#/new` to `#/jobs`.

## Hallmark rules

Hallmark's Floor binds every screen, as sloplint applies it with `--scope app`. App scope skips the
Floor rules that are only for pages: a hero above the fold, about 80 words a screen, a capped
container. Beyond the rules above, a screen also needs `overflow-x: clip` on `html` and `body`,
`:focus-visible` on every control, and no invented figures.

Tsune overrules these Reflex rules and Hallmark defaults, on the record:

| What Hallmark says | What Tsune does, and why |
| --- | --- |
| Body text is 16px or more (`craft.md` § 1) | Body is 14px and table cells 13px. An operator console shows forty rows at once. At 16px the jobs list loses a third of its rows above the fold. Line heights stay at 20px, so that the text stays legible. |
| Labels are never in mono (rule 64) | Step names, model IDs and pipeline IDs stay in mono. They are identifiers that people type in config and match in logs. Real labels are in Geist. Waive each selector with this reason. |
| A custom run picks a display face that no theme uses (`fonts.md`) | One family, Geist, at every size. A display face on data would fight the density. |
| An edge or a shadow, not both (F24) | In light, panels and overlays keep both. A white panel on a light ground needs the hairline for its edge, and the soft shadow to sit above the page. |

The names of the tokens follow [Astryx](https://astryx.atmeta.com/), apart from three groups. Where
Tailwind v4 has a namespace that the app uses, such as `--text-*`, the name of Tailwind wins. The six
states have names by meaning, not by tone. The durations have names of their own.
