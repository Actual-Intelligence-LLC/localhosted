# localhosted

Expose any `localhost:PORT` as a shareable link + QR. Windows-first, zero
config, no deploy, no hosted account. One static binary (`lqr`) orchestrating
transports already on the machine (Tailscale first, LAN as the no-dependency
fallback).

Local by default: tailnet-only when Tailscale is up, LAN otherwise.
`--public` is the explicit internet opt-in.

## When to use

- Demo a local build on a phone or to a client with no preview deploy.
- Hand a public URL to Stripe/GitHub-style webhooks or OAuth against localhost.
- Reach your own local tools (opencode web, Jupyter, ComfyUI) on the go.
- Temp share with auto-teardown instead of leftover infra.

## Commands

| Command | Result |
|---|---|
| `lqr [port]` | Local. Tailnet via `tailscale serve` when Tailscale is up, LAN link otherwise. Auto-detects the port if omitted. |
| `lqr [port] --public` | Public internet. Tailscale funnel when up, otherwise a Cloudflare quick tunnel. Requires an explicit port. |
| `lqr [port] --private` | Explicit tailnet-only via `tailscale serve`. |
| `lqr [port] --lan` | Same-Wi-Fi `http://<lan-ip>:<proxy-port>` link. No Tailscale involved. |
| `lqr [port] --via cloudflare` | Cloudflare quick tunnel only. Implies `--public`. Tailscale is never probed, even when it is running. |
| `lqr [port] --via tailscale` | Tailscale only. Serve for a local link, funnel with `--public`. No LAN or cloudflare fallback. |
| `lqr [port] --password -` | Read the password from stdin. Behind a tunnel this fronts the app; on LAN it protects the lqr link only. `LQR_PASSWORD` also works. |
| `lqr [port] --expires 2h` | Auto-teardown after duration (`30m`, `8h`). Default 8h on public, none otherwise. `0` disables. On LAN it stops the proxy; the app keeps running. |
| `lqr [port] --color` | Random light QR background. Terminal only, scannable, never affects the code. |
| `lqr [port] --json` | Exactly one JSON object on stdout (see contract). Human output suppressed. |
| `lqr ls` | Active exposures with live/stale status. |
| `lqr kill <port>\|all` | Tear down tracked exposures only. Untracked ports are refused. |

Flags work before or after the port: `lqr 3000 --public` == `lqr --public 3000`.
Choose at most one of `--private`, `--public`, `--lan`.

## Output contract (`--json`)

With `--json`, stdout carries a JSON object. A normal expose prints one
object. A fatal error also prints one object and exits non-zero. A supervisor
that loses its tunnel prints a second object with the failure reason. A LAN
expose prints its object, then stays in the foreground while the proxy runs;
launch it detached and read the first line. A successful object can still carry
warnings in `errors` (retry notices, a missing password), so use the exit code
and `url`, not the presence of `errors`, to decide success. All human warnings
and notices go to stderr as well.

```json
{"url":"https://<node>.<tail>.ts.net","qr_url":"https://lqr:<pw>@<node>.<tail>.ts.net","port":3000,"transport":"funnel","protected":true,"expires_at":"2026-12-06T18:23:54-06:00"}
```

`qr_url` (autologin, password baked in) appears only when protected and
matches the QR code. `expires_at` appears only when an expiry is active.
The printed text URL and the clipboard always carry the clean `url`. Do not
log `qr_url`: it contains the password.

`errors` is an array of human-readable messages. It includes fatal errors and
non-fatal warnings (public IP, missing password, state problems, clipboard/QR
issues). It is omitted when empty. It is a message list, not a failure flag: a
successful expose can carry warnings and still exit 0, for example when a
throttled cloudflare start succeeds on a retry:

```json
{"url":"https://x.trycloudflare.com","port":3000,"transport":"cloudflare","protected":false,"errors":["cloudflare is rate-limiting new quick tunnels; retrying in 20s (attempt 2 of 3)"]}
```

Exit code 0 with a non-empty `url` means success. A fatal result has an empty
`url` and a non-zero exit. A fatal example:

```json
{"url":"","port":0,"transport":"","protected":false,"errors":["nothing listening on 127.0.0.1:3000"]}
```

`--json` also applies to the other commands. `lqr ls --json`:

```json
{"exposures":[{"port":3000,"transport":"serve","url":"https://<node>.<tail>.ts.net","created":"2026-12-07T20:00:00Z","protected":false,"status":"live"}]}
```

`lqr kill 3000 --json`:

```json
{"port":3000,"transport":"serve","removed":1}
```

`lqr kill all --json` omits `port`/`transport` and reports `"removed":N`. `lqr --version --json`:

```json
{"version":"1.1.0","commit":"...","built":"..."}
```

`-h` is not an error: usage goes to stderr and no object is printed.

## Rules

1. Public link ⇒ `--public` plus a password and `--expires`. No exceptions for demos.
2. Exec-capable tools (opencode, Jupyter, anything with file/shell access):
   prefer `--private` or `--lan`; public only with password + short expiry.
3. With `--password`, any expiry, LAN mode, or cloudflare, the process blocks in the
   foreground as a supervisor. Launch it detached and read the first stdout line.
4. Never `kill` ports this skill didn't expose; `lqr` refuses them anyway.
5. When done, `lqr kill <port>`, or, for public links, let the expiry reap it. Verify with `lqr ls`.

## Gotchas (learned the hard way)

- LAN mode always runs lqr's proxy and stays in the foreground. It has no TLS;
  without `--password`, anyone on the Wi-Fi can reach the proxy. `--password`
  protects the proxy, not an app that already listens on the LAN interface.
  `--expires` on LAN stops the proxy; the app keeps running. If the only
  address is public, `--lan` refuses; use `--public` or `--private`.

- Cloudflare quick tunnels are throttled per network. A `429` / `Tunnelstore request failed` means retry later (the wait can outlast several minutes), or use `--via tailscale` or `--lan`. Explicit `--via cloudflare` waits 20s after the first throttled failure and 60s after the second; the automatic fallback does not retry. A cloudflare exposure always runs a foreground supervisor because the tunnel child must stay alive, even with `--expires 0`. Each quick tunnel also caps at 200 in-flight requests.
- A supervisor terminated by `lqr kill` exits non-zero; `lqr kill` itself returns 0. Do not read the exposure process's exit code as the kill result.
- A start reserves its port and front before opening the tunnel, so a second start on another port does not wait for it. If a start dies mid-setup, `lqr ls` shows `starting` or `stale (start died)` and `lqr kill <port>` cleans the reservation and any partial mapping.
- Each tailnet exposure takes the next free https front: the first is `https://<node>.<tail>.ts.net`, later ones are `https://<node>.<tail>.ts.net:8443`, or `:9443` when something already holds 8443. Private exposures use 443, 8443, 9443, 10443, 12443, then the lowest free front from 20000 upward; funnel allows only 443, 8443, and 10000. lqr skips any front another service already serves.
- Behind lqr's proxy the app sees `Host: localhost:<port>` and the phone's host in `X-Forwarded-Host`, so Host-validating dev servers (Vite `allowedHosts`, Django `ALLOWED_HOSTS`, Rails) accept the request.
- `--via tailscale` never falls back to LAN or cloudflare; `--via cloudflare` never probes tailscale and implies `--public`, so the password and expiry rules apply. A pinned transport that cannot start fails with the reason and a hint, not a silent switch.
- The supervisor owns the proxy process. Use a persistent background
  mechanism, not a subshell tied to your session: if the shell dies, the proxy
  stops. A tailscale mapping persists in tailscaled config, so run
  `lqr kill <port>` (or check `lqr ls`) afterward. On Unix, SIGTERM and SIGHUP
  trigger teardown. On macOS a SIGKILLed lqr can leave `cloudflared` running;
  after a crash, check `pgrep cloudflared`. Linux uses a parent-death signal and
  Windows a job object, so the direct child dies with lqr there.
- lqr prefers the `:443` front and takes the next free one when another service
  already serves it; it never overwrites an existing mapping. Free `:443` with
  `tailscale serve --https=443 off` only if you want the bare hostname and it is
  disposable.
- `--password` values with `@ : / %` are fine but must be shell-quoted.
  Prefer `LQR_PASSWORD` or `--password -`: a flag value is visible in the
  process list and shell history.
- Piped stdout disables the QR (tier 4 → tier 5 downgrade). The link still prints.
- `tailscale serve --bg <port>` syntax churns across Tailscale versions. If
  expose fails after a Tailscale update, suspect the CLI flags first.
- Clipboard copy warns (never fails) on headless sessions or missing Linux
  backends (`xclip`/`xsel`).
