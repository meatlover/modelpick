# Changelog

## Unreleased

## v0.7.0 — 2026-11-30

### Added

- A second load balancing algorithm, `"load_balance": "most_left_per_hour"`:
  the group picks the usable member with the most quota left per hour on its
  longest window, (100 − used%) ÷ hours until that window resets, so the
  quota that lapses soonest is spent first. Members' caps and `max_used`
  still skip them first; equal scores go to file order; a member whose usage
  cannot be read is picked only after every member with a score. It reads
  every member's usage, where `random` stops at the first usable one.
  `random` and the `load_balance` output are unchanged. See
  `docs/configuration.md`.
- The ui chooses it: a load balancing group's header has an algorithm menu
  in place of the `algorithm: random` text, and choosing one rewrites the
  whole group's `load_balance` (op `group.algorithm`). New groups still
  start `random`. See `docs/operations.md`.
- `doctor`'s warning on two identical members of a `most_left_per_hour`
  group reads `same as choice 2a; picked only when 2a is skipped`: they score
  the same and ties go to file order, so the later one adds no chance.
  `random` groups keep `doubles its chance in the load balancing group`.
- An account can have a usage ceiling, `max_used` (0–100): every choice of
  that account, in every profile, is skipped while any of its windows is at
  or over it, on top of the choice's own `cap`
  (`7d window 96% >= max_used 95`; when the cap blocks too, its reason is
  given). A choice without `cap` on such an account now reads usage and is
  held to the ceiling; unknown usage skips it. Accounts without `max_used`
  behave as before, and `account_ref` is unchanged. `modelpick config` shows
  it, and `doctor`'s "never picked" check holds such a choice to the
  ceiling (a fixed cap at or above it covers any later cap of the same
  account and model). See `docs/configuration.md`.
- The ui edits it: each row of the Accounts tab has a **Max used** box
  (empty, showing `none`, when unset; Enter or leaving it saves, emptying it
  clears, Esc reverts, and a value outside 0–100 or not a number is refused
  with the reason). The Profiles tab notes `Account max used 95%` on every
  card of such an account. See `docs/operations.md`.
- `modelpick ui --service`, for launchd or systemd: never reuses another
  instance, and exits 0 within 10 s of its executable being replaced, so the
  service manager starts the new one. It prints its URLs without the token
  and says where the token is. An example launchd agent is in
  `examples/launchd/`. See `docs/operations.md`.
- `modelpick ui --origin URL` accepts requests through a reverse proxy at URL
  (Host its host, Origin it exactly) and prints the public URL as a second
  line.

### Changed

- Running `modelpick ui` leaves one up-to-date UI: an instance whose
  executable was replaced on disk is no longer reused. It is stopped
  (SIGTERM, only the pid in `ui.json` that answered with its token; never
  SIGKILL) and served over on its port, or, when it runs with `--service`,
  waited for (up to 30 s) while it restarts itself, then reused. Only the
  pid the ping reports (`X-Modelpick-Pid`) is signalled. With `--port`, the
  port is also asked with the token in `ui-token`, so a deleted or stale
  `ui.json` cannot leave a service failing on "address in use".
- The UI's token is kept in `<cache>/ui-token` (`0600`) and reused by every
  run, so the cookie and a saved link survive a restart or an upgrade.
- An authenticated `GET /api/ping` carries `X-Modelpick-Binary-Replaced`,
  `X-Modelpick-Service` and `X-Modelpick-Pid`.
- Every UI response carries `Referrer-Policy: no-referrer`; the cookie set
  through an `https` `--origin` is `Secure`.

## v0.6.0 — 2026-11-02

### Added

- An `opencode-go` account with no `key_file` uses OpenCode's own login.
  The ui's Add account form offers it as "OpenCode login".

### Changed

- The ui's Usage tab marks one window per account. A general (not
  model-scoped) window at 95% or more turns its bar, percent and reset time
  orange and the account reads **Near limit**; at 100% they turn red and it
  reads **Limit reached**. A full window wins over a near one; among the same
  colour the one that resets last, and on a tie the first. The account's
  other windows are greyed out instead of dark orange.

## v0.5.0 — 2026-11-01

### New

- Homebrew: `brew install meatlover/tap/modelpick` installs the latest
  release on macOS and Linux. The tap picks up a new release within about an
  hour. See `docs/getting-started.md`.
- Pace caps take a signed offset, `"pace-50"` to `"pace+50"` (`"pace+0"`
  included). `"pace-10"` lets a choice run only while its window's usage lags
  time by more than 10 points, and blocks it for the first tenth of every
  window. Skip reasons always show the sign (`day 3.5 of 7, -10`). A `pace-N`
  or `pace+0` cap on a window with no reset time blocks the choice instead of
  falling back to `default_cap`; on Claude an idle account has no running 5h
  session, so such a cap on the 5h position blocks the choice while the account
  is idle. A `pace+N` cap on a window with no reset time at 0% used passes
  without a warning. A window whose reset time has passed now also
  takes its next reset to be one length later, so `ls` and the ui's Usage tab
  show that time instead of the passed one. See `docs/configuration.md`.

### Fixed

- The tools modelpick starts (`opencode models`, the Codex login renewal,
  `claude --version`, `security`, the browser opener) run in your home
  directory; the Claude renewal already ran in a temporary directory. Before,
  they ran in the directory `modelpick` was started from, so a `modelpick ui`
  left running in a folder that was later deleted showed `cannot list models
  … opencode models exited with status 1`. That message now also ends with
  OpenCode's own last error line, without colour codes and with anything
  token-like hidden.

- Idle Claude accounts no longer shift cap positions onto the 7d window: with
  no 5h session running the usage response has no 5h window, so the ui showed
  `7d` and `2` instead of `5h` and `7d`. modelpick now counts the missing
  window as 5h at 0%.

## v0.4.0 — 2026-10-30

### New

- `modelpick help`, `--help` and `-h` print the usage, with a line on each
  command, to stdout and exit 0; `modelpick <command> --help` and
  `modelpick help <command>` print that command's usage. Before, they exited 1
  with "unknown command" (`pick --help` printed a failed pick, `ui --help` a
  flag-package message).
- `modelpick ui` tells you when a newer `modelpick` is installed under it
  (for example by autodeploy): the page shows a grey note, "A newer modelpick
  is installed. Stop this one (Ctrl-C where you ran `modelpick ui`) and run
  `modelpick ui` again.", and `/api/state` carries `binary_replaced`.
- Pushing a `vX.Y.Z` tag publishes a GitHub Release: archives for linux and
  darwin on amd64 and arm64, `SHA256SUMS`, and that version's changelog
  section as the notes. The job runs `scripts/check.sh` first, refuses a tag
  whose `internal/cli/version.go` or changelog section disagrees, and runs the
  built binary to confirm `modelpick version` prints the tag. See
  `docs/release.md`.
- The project is MIT licensed (Meatlover LLC).
- `doctor` (and `doctor all` and the UI's doctor status) warns when a Claude
  login's refresh token expires within `login_expiry_warning_days` (default 7)
  and reports an error once it has expired, naming the UTC time. Renewal never
  extends that date, so only logging in again helps. `0` turns the check off;
  Codex and OpenCode Go logins have no known expiry and are never reported.
  These findings do not block config edits.

### Changed

- A config file that does not exist is reported with the path looked for and
  where to start: "no config file at <path>. Start from the example: … (also
  in each release archive as config.example.json), then run `modelpick
  doctor`." Other read errors keep their text.
- Release archives hold `config.example.json` (a copy of
  `examples/config.json`) next to `README.md`.
- The documentation is reorganised: `docs/install.md` is now
  `docs/getting-started.md` and `docs/admin.md` is `docs/operations.md`; new
  are `docs/concepts.md` (how a pick is decided, with a worked example),
  `docs/reference.md` (every command, output field, exit code and environment
  variable), `CONTRIBUTING.md` and `SECURITY.md`. Tests keep the docs in step
  with the code.

## v0.3.0 — 2026-10-30

### New

- `modelpick version` (alias `--version`) names the build: the release tag it
  was built at (`v0.2.0`), or else the commit's UTC date and first 6 hex
  digits (`20261024-54fbf8`), with `-dirty` for uncommitted changes.
- An expired Claude or Codex login is renewed. When a usage call is due,
  modelpick asks Claude Code (`claude -p`, a few tokens of that subscription)
  or Codex (`codex app-server`, no quota) to renew it, then makes the call. It
  still never writes a vendor file or handles a refresh token. A failed
  renewal counts as an attempt, retried at most once per
  `min_call_interval_minutes`, and shows the old reading with `renewal failed:
  <reason>`; anything token-like in the reason reads `[redacted]`. If the
  refresh token itself has expired, log in again.
- The page's Refresh button works for an expired account that can be renewed.
- Load balancing groups: a profile position can hold two or more choices
  (`"load_balance": "random"`), and `pick` takes a random usable member, moving
  on only when none is usable. `pick` JSON gains `load_balance`; `doctor`
  extends never-picked to groups and warns on identical members. The UI
  creates, edits and dissolves groups (⇉ Load balance…, shown while a
  profile has two or more choices outside groups).

### Changed

- Removing an account in the UI now also deletes its cached state
  (`<account>.json` and `<account>.lock` in the cache dir), so adding an
  account of the same name later starts with no inherited reading or floor.
  A hand-edited removal or rename leaves the files; they are safe to delete.
- The UI's doctor status lists each problem with a Go to that opens the tab
  holding its item, scrolls to it and lights it up for a moment. Check all,
  which read as "check every problem", is now **Diagnose** (`doctor all`),
  in the header left of the status instead of inside its panel.
- A choice card's schedules end under Remove's right edge.
- An account whose general (not model-scoped) window is at 100% reads
  **Limit reached** instead of ok; that window's bar and the nearest reset
  time are orange.
- "No caps" is now **Remove all caps**, a text link. Every Remove is red.
  A card's actions (Remove, Remove all caps, + schedule, + caps), an
  account's Remove and a Usage row's Refresh rest half transparent and grey,
  and show in full under the pointer or with focus inside the card or row.
- A card's blue frame shows on hover and keyboard focus, not after a click.
  A load balancing group's frame is grey.
- `ls`, `pick`, `env` and `doctor` exit 130 on Ctrl-C, which cancels a renewal.
- The UI no longer refuses an edit as "changed outside the UI" when it was
  made on a card before the page had redrawn after the card's previous edit
  (a field, cap or schedule edit made while another was in flight).
- A card redrawn while one of its edits is in flight shows that edit, instead
  of the value before it until the edit is answered.
- The live smoke test renews only with `MODELPICK_LIVE_RENEW=1`.

## v0.2.0 — 2026-10-24

### New

- `modelpick ui`: a local web page for usage, profiles, schedules and accounts.
  Every edit is checked like `doctor` and applied at once. The first write
  reformats the config file and saves the old one to
  `~/.cache/modelpick/config.before-ui.json`.
- Pace caps: a cap position may be `"pace+N"` (N 5–50), which allows the share
  of the window already elapsed plus N, or `"default"`.
- Schedules: `allow_during` (usable only while a schedule matches), alongside
  `skip_during`, and a list form with one entry per set of days.
- `modelpick env <profile> [--refresh]`: the pick as `sh` export lines for
  `eval`. A failed pick unsets every `MODELPICK_*` variable and ends in `false`.
- `modelpick pick` with no profile: a table of every profile's pick.
- `modelpick ls [<account>…]`: list or refresh only the named accounts.
- `modelpick doctor all`: also makes at most one usage call per account that
  has no fresh reading. Plain `doctor` still makes none.

### Changed

- The `ls` table's columns are now `ACCOUNT STATE WINDOW USED RESETS AGE`.
  RESETS shows the time left and the reset time, error messages print below
  the table, and the VENDOR column is gone. `ls --json` is unchanged.
- `pick` with no profile prints the table instead of a failed result. Exit
  codes: 1 if any profile failed, else 2 if any had errors, else 0.
  `pick <profile>` output is unchanged.
- `doctor` prints one line per problem, naming every account it affects, and
  reports a stored failed usage reading.
- `models` is a reserved account name, because `ls models` lists models.
- A build at a release tag, including `go install …@v0.2.0`, now reports its
  real version in the User-Agent of usage calls.

## v0.1.0 — 2026-10-23

First release: Claude Code, Codex and OpenCode Go accounts; `pick`, `ls`,
`ls models`, `config` and `doctor`.
