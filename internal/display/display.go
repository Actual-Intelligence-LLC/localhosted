package display

import (
	"fmt"
	"time"
)

func PrintResult(url string, port int, transport string) {
	fmt.Printf("\n  lqr -> localhost:%d\n", port)
	fmt.Printf("  URL: %s\n\n", url)
	switch transport {
	case "funnel":
		fmt.Println("  PUBLIC via tailscale funnel — reachable without Tailscale.")
		fmt.Println("  Phone: just open the URL (works with Private Relay on).")
		fmt.Println("  Kill:  lqr kill <port>")
	case "serve":
		fmt.Println("  PRIVATE via tailscale serve — tailnet only.")
		fmt.Println("  Phone: Tailscale ON, Private Relay can break MagicDNS.")
		fmt.Println("  Kill:  lqr kill <port>")
	default: // cloudflare
		fmt.Println("  PUBLIC via cloudflare quick tunnel — reachable without Tailscale.")
		fmt.Println("  Phone: just open the URL. URL is RANDOM, changes every run.")
		fmt.Println("  Kill:  lqr kill <port>  (kills local cloudflared)")
	}
}

// PrintStatus shows auth + expiry lines. Prints nothing when neither applies.
func PrintStatus(protected bool, expiresAt time.Time, transport string) {
	if protected {
		fmt.Println("  Auth: password protected (browser will prompt).")
	}
	if !expiresAt.IsZero() {
		if transport == "lan" {
			fmt.Printf("  Expires: %s (lqr stops its proxy; app keeps running).\n", expiresAt.Format("15:04 Mon"))
		} else {
			fmt.Printf("  Expires: %s (auto-teardown).\n", expiresAt.Format("15:04 Mon"))
		}
	}
}

// PrintLAN is tier 4/5 output: same-wifi link, no tailscale.
// Tier 5 is this function with no QR attempt at all.
func PrintLAN(url string, port int) {
	fmt.Printf("\n  lqr -> localhost:%d\n", port)
	fmt.Printf("  URL: %s\n\n", url)
	fmt.Println("  LAN via wifi — same network only, no tailscale.")
	fmt.Println("  Phone: join same wifi, open URL as-is.")
	fmt.Println("  Note: lqr proxies the app; it can stay bound to localhost.")
	fmt.Println("  Kill:  lqr kill <port>  (stops the proxy; app keeps running)")
}
