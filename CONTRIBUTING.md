# Contributing

## Setup

1. Install Go 1.22 or later.
2. Clone the repo and build it: `go build -o lqr ./cmd/lqr`.
3. Run the checks: `gofmt -w .`, then `go vet ./...`, then `go test ./...`.

## Workflow

Make the smallest change that fixes the problem and leave the surrounding code alone. Run what you changed: for transport code that means a live `lqr` expose against a local server, since a passing unit test cannot prove a tunnel works, while pure logic such as URL baking or output parsing belongs in unit tests instead. If the change needs a new external dependency, say so in the pull request before adding it, because stdlib wins ties. Binaries, state files, and secrets never get committed; `lqr.exe` and friends are already gitignored.

## Who can contribute

### Humans

Fork, branch, open a pull request against `main`. Explain what changed and why in plain sentences. Small pull requests get reviewed first.

### AI agents

Model-written contributions are allowed and welcome. The same workflow rules apply, with two of their own: say in the pull request which parts the model wrote, and keep the diff reviewable by keeping it small, explained, and verified by a real run. Every pull request, human or model, gets a manual review before acceptance. Nothing merges on green CI alone.

## macOS contributors needed

The maintainer does not have a Mac. CI runs `go test ./...` on `macos-latest`, and releases build darwin amd64 and arm64, but the app has not been verified on real macOS hardware. This is the highest-value contribution right now.

What is unverified:

1. Tailscale Desktop paths (`/Applications/Tailscale.app/Contents/MacOS/Tailscale`) and `serve`/`funnel` behavior.
2. Clipboard support and QR rendering in Terminal.
3. Signal handling: SIGTERM and SIGHUP teardown.
4. Process cleanup: macOS has no parent-death signal, so a SIGKILLed `lqr` can leave `cloudflared` running.

CI runs macOS on branch and pull request pushes only. Tag releases skip it because GitHub's hosted macOS arm64 runners are often unavailable; the release commit's macOS check comes from its main-branch run.

If you have a Mac, run the checks, expose a local server with `--private`, `--lan`, and `--password`, then run `lqr kill`. Report what breaks with your macOS version and architecture. The hard-kill test is the most useful: start a cloudflare expose, `kill -9` the lqr process, and check whether `cloudflared` is still running. Open an issue even if everything passes; a confirmed pass on Apple Silicon is as useful as a bug report.

## Releases

Maintainers cut releases by pushing a semver tag (`v1.1.0`). GoReleaser builds Windows, Linux, and macOS binaries plus checksums. Verify first with `goreleaser release --snapshot`.

## Docs

Match the existing tone: short sentences, active voice, second person, concrete claims only. README and SECURITY.md stay under edited review for filler; cut a sentence if the reader loses nothing without it.

## Reporting issues

Include the command you ran, its full output, `lqr ls` state, your transport (Tailscale, Cloudflare, or LAN), and your OS. For security holes, use GitHub private vulnerability reporting, never a public issue.
