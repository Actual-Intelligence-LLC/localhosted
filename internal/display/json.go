package display

import (
	"encoding/json"
	"fmt"
	"io"
	"os"
	"time"
)

// Exposure is the machine-readable expose result for --json.
type Exposure struct {
	URL       string     `json:"url"`
	QRURL     string     `json:"qr_url,omitempty"`
	Port      int        `json:"port"`
	Transport string     `json:"transport"`
	Protected bool       `json:"protected"`
	ExpiresAt *time.Time `json:"expires_at,omitempty"`
	Errors    []string   `json:"errors,omitempty"`
}

// VersionInfo is the --json shape for --version.
type VersionInfo struct {
	Version string `json:"version"`
	Commit  string `json:"commit"`
	Built   string `json:"built"`
}

// ListEntry is one exposure in `lqr ls --json`.
type ListEntry struct {
	Port      int        `json:"port"`
	Transport string     `json:"transport"`
	URL       string     `json:"url"`
	Created   time.Time  `json:"created"`
	Protected bool       `json:"protected"`
	ExpiresAt *time.Time `json:"expires_at,omitempty"`
	Status    string     `json:"status"`
}

// ListResult is the --json shape for `lqr ls`.
type ListResult struct {
	Exposures []ListEntry `json:"exposures"`
	Errors    []string    `json:"errors,omitempty"`
}

// KillResult is the --json shape for `lqr kill`.
type KillResult struct {
	Port      int      `json:"port,omitempty"`
	Transport string   `json:"transport,omitempty"`
	Removed   int      `json:"removed"`
	Errors    []string `json:"errors,omitempty"`
}

// Encode writes one JSON object to w. Exposed for tests.
func Encode(w io.Writer, v any) error {
	enc := json.NewEncoder(w)
	enc.SetEscapeHTML(false)
	return enc.Encode(v)
}

// PrintJSON writes one JSON object to stdout. An encode failure is reported
// on stderr; there is no JSON left to attach it to.
func PrintJSON(v any) {
	if err := Encode(os.Stdout, v); err != nil {
		fmt.Fprintf(os.Stderr, "lqr WARNING: json encode failed (%v)\n", err)
	}
}
