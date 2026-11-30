# Security

modelpick reads the logins of your coding tools to ask each vendor how much
of your subscription is left. This page says exactly what it reads, stores
and sends, and how to report a problem. The
[operations guide](docs/operations.md) has the full detail.

## What it reads

- **The Claude Code login**: on macOS the Keychain item Claude Code made for
  the account's `config_dir`, read with `/usr/bin/security`; else
  `<config_dir>/.credentials.json`. modelpick uses the access token and the
  two expiry dates. The refresh token is in the same item; modelpick never
  uses or keeps it.
- **The Codex login**: `<codex_home>/auth.json`, its access token and account
  id. It also reads `<codex_home>/models_cache.json` for the model list.
- **An OpenCode Go key**: one line of your `key_file`, or, for an account with
  no `key_file`, the `opencode-go` entry of OpenCode's own `auth.json`
  (`$XDG_DATA_HOME/opencode/auth.json` when `XDG_DATA_HOME` is an absolute
  path, else `~/.local/share/opencode/auth.json`). The file is read whole into
  memory, but only that entry is decoded; the other entries, including other
  providers' refresh tokens, are never decoded, used, kept, logged or sent.
  The file is never written.
- **A GitHub Copilot login**: for a `copilot` account, the `github-copilot`
  entry of OpenCode's `auth.json` (same path as above). modelpick sends its
  long-lived GitHub OAuth token as it is; it never does the short-lived
  Copilot token exchange and cannot renew the login. That token can reach
  whatever the OAuth app was granted on your GitHub account, not only the
  usage endpoint, so treat `auth.json` like any other credential file.
- **Its own config file and cache.**

Credentials are read into memory for the one request that needs them.

## What it stores

Nothing secret. The config file says only where each login lives, and the
cache (`~/.cache/modelpick/`, mode `0700`, files `0600`) holds usage readings:
window lengths, percents and reset times, the time of the last call and its
error text. Error text never includes a credential or a response body. Text
that comes from a vendor's tool (a renewal failure, the last error line of a
failed `opencode models`) is scrubbed of anything that looks like a token;
`opencode models` is never given your OpenCode key.
modelpick writes no log file; internal errors go to stderr.

It never writes a vendor's files. When a Claude or Codex access token has
expired, it runs the vendor's own tool (`claude -p` with a one-word prompt,
or `codex app-server`), which renews its own login.

## What it sends, and to whom

One HTTPS `GET` per usage call, to the vendor whose login it is, at most once
per account per 15 minutes by default:

| Vendor | Endpoint | Sends |
|---|---|---|
| Anthropic | `https://api.anthropic.com/api/oauth/usage` | The Claude access token, `anthropic-beta: oauth-2025-04-20`, and `User-Agent: claude-cli/<version> (external, cli)`, the user agent of Claude Code itself with the version `claude --version` prints. |
| OpenAI | `https://chatgpt.com/backend-api/wham/usage` | The Codex access token, `ChatGPT-Account-Id`, `User-Agent: modelpick/<version>`. |
| OpenCode | `https://opencode.ai/zen/go/v1/usage` | The OpenCode Go key, `User-Agent: modelpick/<version>`. |
| GitHub | `https://api.github.com/copilot_internal/user` | The GitHub OAuth token as `Authorization: token <token>`, `User-Agent: GitHubCopilotChat/0.26.7`. |

Redirects are never followed, so a credential cannot be sent to another host.
There is no telemetry and no other network call. `opencode models
opencode-go` and `opencode models github-copilot`, which modelpick runs to
list models, may contact OpenCode or GitHub themselves.

These usage endpoints are undocumented, and GitHub's is internal: a
persistent 403 or 404 from it likely means GitHub changed it, not that your
login is bad (a 401 means log in again with `opencode auth login`). Whether
reading your login this way is acceptable under each vendor's terms is your
decision; see the README's
[Terms and credentials](README.md#terms-and-credentials).

## The local UI

`modelpick ui` serves a page that can change your config, so it accepts only
your browser:

- it listens on `127.0.0.1` only;
- it refuses a request whose `Host` is not `127.0.0.1:<port>` or
  `localhost:<port>` (DNS rebinding), and a cross-origin request. With
  `--origin URL`, for a reverse proxy, it also accepts `Host` equal to URL's
  host and port and `Origin` equal to URL exactly; the proxy then decides who
  can reach the page, so keep it to trusted networks;
- every request needs a random token, which the printed URL carries once and
  the page then keeps in an `HttpOnly`, `SameSite=Strict` cookie (also
  `Secure` through an `https` `--origin`). The token is long-lived: it is
  made once and kept in `<cache>/ui-token` (`0600`), so it survives restarts
  and upgrades. Rotate it by deleting that file and restarting the UI. A
  `--service` instance never prints it (its output goes to a log); a reverse
  proxy may write the `?t=<token>` link to its access log, so log `$uri`
  rather than `$request_uri`, or turn the access log off for that host;
- a new `modelpick ui` sends SIGTERM to another instance only when that
  process answered the ping with the token and reported its own pid, and
  only to that pid, never to one merely recorded in `<cache>/ui.json`;
- responses carry `Content-Security-Policy: default-src 'self';
  frame-ancestors 'none'`, `X-Content-Type-Options: nosniff`,
  `Cache-Control: no-store` and `Referrer-Policy: no-referrer`.

The page never shows a credential.

## Reporting a vulnerability

Use GitHub's private vulnerability reporting: on the repository's
**Security** tab, choose **Report a vulnerability**. Please do not open a
public issue for a security problem. Include the modelpick version
(`modelpick version`), your platform, and the steps that show the problem;
leave out real tokens and keys.
