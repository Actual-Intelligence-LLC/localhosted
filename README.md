# localhosted

![localhosted](docs/logo.gif)

Remember when showing someone a localhost app meant deploying the whole thing, opening a tunnel, fighting a firewall, and praying the link didn't die before they clicked it?

`lqr` turns any port on `localhost` into a link and a QR code. Scan it, it opens. No deploy, no server to babysit, no account with us.

Local by default: the link lives on your Tailscale tailnet when Tailscale is up, and on your Wi-Fi otherwise. `--public` is the explicit "put it on the internet" switch. Your phone gets a real link, not a `localhost` address.

## The pitch

- One command, one QR.
- Local by default, public on purpose.
- Uses the transport you already have: Tailscale, Cloudflare, or plain LAN.
- Password and expiry when you do go public.
- `lqr ls` and `lqr kill` so nothing is left running.

## Quick start

1. Start your app on any port.
2. Run `lqr <port>`, for example `lqr 3000`.
3. Scan the QR code, or open the printed link on your phone.

Example output for port 3000:

```text
  lqr -> localhost:3000
  URL: https://my-machine.tail1234.ts.net

  PRIVATE via tailscale serve - tailnet only.
  Phone: Tailscale ON, Private Relay can break MagicDNS.
  Kill:  lqr kill <port>
```

For an internet link, say so and set an expiry:

```sh
lqr <port> --public --expires 2h
```

## Install

Download the build for your macOS, Windows, or Linux machine from [GitHub Releases](https://github.com/Actual-Intelligence-LLC/localhosted/releases/latest). No Go setup is needed.

Pick the archive for your operating system and architecture, unpack it, and run `lqr` (`lqr.exe` on Windows). Put the binary on your `PATH` if you want to run it from any directory. The macOS and Linux builds are `.tar.gz`; the Windows builds are `.zip`.

`lqr` uses Tailscale and Cloudflare when they are present; neither is required:

- Tailscale Desktop with the CLI turned on gives stable private links and `--public` funnel links.
- `cloudflared` gives public links without Tailscale: `winget install Cloudflare.cloudflared`.

Packaged installs (winget, scoop, brew) are on the way.

## Share

```sh
# replace <port> with your app's port
lqr <port>                            # local: tailnet when Tailscale is up, LAN otherwise
lqr <port> --public                   # public internet: funnel, or a cloudflare quick tunnel
lqr <port> --private                  # explicit tailnet-only
lqr <port> --lan                      # same Wi-Fi link, no Tailscale involved
lqr <port> --public --via cloudflare  # public, cloudflare only; tailscale is never probed
lqr <port> --public --via tailscale   # public, funnel only; no cloudflare fallback
lqr <port> --public --expires 2h      # public, auto-teardown after two hours
lqr <port> --password -               # read the password from stdin
LQR_PASSWORD=pw lqr <port> --public   # same, without the secret in argv
lqr <port> --json                     # one JSON object on stdout, also on failure
lqr ls                                # what is exposed now, live or stale
lqr kill <port>                       # tear down one exposure (tracked ports only)
lqr kill all                          # tear down every tracked exposure
```

Flags work before or after the port: `lqr --public <port>` matches `lqr <port> --public`. Omit the port and `lqr` scans common ports (3000, 8080, 4096, 8000, 5173, and others). `--public` requires an explicit port, so a scanned service is never published by accident. `--via tailscale` and `--via cloudflare` pin the transport and never probe the other one; `--via cloudflare` implies `--public` and keeps the same port rule. A pinned transport that cannot start fails with the reason and a hint instead of switching silently.

With `--json`, failures still print one object with a human-readable `errors` array and exit non-zero. A successful run can also carry warnings in `errors`, for example a retry notice or a missing password, so use the exit code and `url` rather than the presence of `errors`. `--json` also works on `lqr ls`, `lqr kill`, and `--version`. A LAN expose prints its object and then stays in the foreground while the proxy runs; launch it detached and read the first line.

## Transports

`lqr` picks the first transport that works. Passing `--private`, `--lan`, or `--public` always wins over the automatic pick.

`--via tailscale` and `--via cloudflare` choose the transport directly. With `--via tailscale`, the private link uses serve and the public link uses funnel, and a node without funnel enabled fails instead of falling back. With `--via cloudflare`, tailscale is not probed at all. Neither flag touches the LAN transport: use `--lan` for a same-Wi-Fi link. Several tailnet exposures can run at once; each gets its own front.

| Transport | Address | Reachable | When |
|---|---|---|---|
| Tailscale serve | `https://<node>.<tail>.ts.net` (next exposure: `:8443`, `:9443`, ...) | tailnet only | default when Tailscale is up |
| Tailscale funnel | `https://<node>.<tail>.ts.net` (next free front: `:8443` or `:10000`) | anywhere | `--public` with Tailscale up |
| Cloudflare quick tunnel | `https://<random>.trycloudflare.com` | anywhere | `--public` without Tailscale; the address changes every run |
| LAN plus QR | `http://<lan-ip>:<proxy-port>` | same Wi-Fi | Tailscale down, or `--lan` |
| LAN link | same as above, printed text only | same Wi-Fi | output is piped, or the QR cannot render |

Each tailnet exposure takes the next free https front on the node: the first is `https://<node>.<tail>.ts.net`, later ones gain a port (`:8443`, or `:9443` when something already holds 8443). Private exposures use 443, 8443, 9443, 10443, 12443, then the lowest free front from 20000 upward. Funnel only permits 443, 8443, and 10000, so a public node has three slots. lqr never reuses a front another service already serves. A start reserves its port and front before opening the tunnel, so a second start on another port proceeds immediately; a second start on the same port refuses while the first is still coming up.

Cloudflare creates quick tunnels without an account, but it throttles new ones per network. A throttled start (`429`, `Tunnelstore request failed`, or an API 429) means that quota is spent: retry later, or pin `--via tailscale`/`--lan`. The wait can outlast several minutes. `--via cloudflare` waits 20s after the first throttled failure and 60s after the second, then tries once more; the automatic fallback fails immediately. A cloudflare exposure always runs a foreground supervisor because the tunnel child must stay alive, even with `--expires 0`; `lqr kill` stops it. Cloudflare also caps each quick tunnel at 200 in-flight requests.

With `--password`, the QR signs the phone in directly. The printed link and the clipboard never include the password; the browser asks for it.

LAN mode always uses lqr's proxy as the LAN listener, so a loopback-only app works. The proxy sends `Host: localhost:<app-port>` upstream and the phone's host in `X-Forwarded-Host`, so dev servers that validate Host (Vite, Django, Rails) work. Without `--password`, that proxy is open to the same Wi-Fi; with a password, it prompts. If the app also binds the LAN interface, it stays reachable directly, so the password only protects the lqr link. LAN has no TLS, and `lqr` stays in the foreground while the proxy runs. An expiry stops the proxy; the app keeps running. If the machine's only address is public, `--lan` refuses; use `--public` with a password and expiry, or `--private`.

## Skill

`SKILL.md` is a portable instruction file for LLM coding agents. Point your agent at it, or copy it into its skills directory, and it gets the CLI, the JSON contract, and the public-link safety rules. It is plain Markdown, so it works with any agent that can load a skill or instruction file.

## Security

Public links are reachable by anyone holding the address. `--public` prints a warning and defaults to an eight-hour expiry. Set a password and an expiry on anything you share, and never expose tools that can run code (Jupyter, ComfyUI, editor servers) to the public internet. See [SECURITY.md](SECURITY.md).

## Contributing

Issues and PRs are welcome. See [CONTRIBUTING.md](CONTRIBUTING.md) for setup, the checks (`gofmt`, `go vet`, `go test`), and the review rules. Small, explained diffs with a real run get reviewed first.

## License

MIT. See [LICENSE](LICENSE).
