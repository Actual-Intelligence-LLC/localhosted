# Security policy

## Supported versions

`localhosted` is at 1.x. Security fixes go into the latest release only. If you run an older build, update it and re-check your exposures with `lqr ls`.

## Sharing safely

Links are local by default: tailnet-only when Tailscale is up, same Wi-Fi otherwise. `--public` is the explicit opt-in for an internet-reachable link. When you share publicly:

1. Pass a password via `LQR_PASSWORD` or `--password -`, so the browser asks for credentials and the secret stays out of argv and shell history.
2. Pass `--expires`, for example `--expires 2h`, so the link dies alone. Public links default to eight hours. On a LAN link, `--expires` stops the proxy; the app keeps running.
3. Never expose tools that can run code (Jupyter, ComfyUI, editor servers, database consoles) to the public internet. Use `lqr 3000 --private` so only your tailnet can reach them.

The QR code signs the phone in directly when you set a password. Treat a displayed QR like the password itself: anyone who photographs it gets in. LAN mode serves plain HTTP, so a password on a LAN link crosses the Wi-Fi unencrypted; prefer `--private` or `--public` (both HTTPS) for anything sensitive.

The password protects the lqr link, not the app. LAN mode always uses lqr's proxy; without a password, anyone on the same Wi-Fi can reach it. If the app itself also listens on the LAN interface, that app port stays reachable without auth, so the password only protects the proxy. On a host whose only address is public, `--lan` refuses; use `--public` with a password and expiry, or `--private`. Only the password is checked; the username is ignored, so any value (including empty) is accepted. Basic auth has no lockout, and browsers resend the credential on cross-site requests, so it is not a CSRF defense and a short password is guessable. Use a long random password and a short expiry on public links.

`lqr`'s proxy sends `Host: localhost:<app-port>` to your app so host-validating dev servers accept the request, and mirrors the `Host` the phone sent in `X-Forwarded-Host`. That forwarded header is client-supplied, not a validated hostname: do not use it as a trust boundary or a cache key without checking it in the app.

Teardown verifies that a tailscale front still points at lqr's backend before removing it. The check and the removal are separate tailscale commands, so a mapping another tool changes in that instant can be removed. lqr cannot make the pair atomic.

## What `localhosted` stores

- `~/.lqr/exposures.json` keeps the port, transport, URL, created and expiry times, proxy port, cloudflared pid, supervising lqr pid, and the Tailscale front. It stores neither passwords nor hashes. On Unix it is created `0600` in a `0700` directory. On Windows those modes are not honored, so access follows the profile ACL: an account that can read your profile can read this file. It holds metadata only. Treat it as trusted input: whoever can write it can point an entry at any tailnet front lqr recorded, which is the same power as running `tailscale serve` themselves.
- A password lives only in the running process: in the proxy's memory, and in its environment when passed through `LQR_PASSWORD`, or in argv when passed as `--password <value>`.
- The clipboard and the printed link never include the password. The `--json` result includes it in `qr_url` (matching the QR code), so do not log or capture JSON output from a protected exposure.
- The auth header is stripped before requests reach your app, so the lqr password does not appear in the app's access logs.
- Tailscale serve mappings persist in the Tailscale config until `lqr kill` removes them. Cloudflare tunnels die with their process on a normal stop. A SIGKILLed `lqr` can leave `cloudflared` running on macOS; after a crash, check `pgrep cloudflared` and `lqr ls`.

## Reporting a vulnerability

Use GitHub private vulnerability reporting on the `localhosted` repo. Do not open a public issue for a security hole. Expect a first response within two business days.

If the report concerns a leaked password rather than the tool, rotate the password and run `lqr kill all`. No tool change can unshare a link that already went out.
