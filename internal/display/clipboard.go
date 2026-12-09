package display

import (
	"fmt"

	"github.com/Actual-Intelligence-LLC/localhosted/internal/notice"
	"github.com/atotto/clipboard"
)

// CopyURLSilent copies without printing. Used by --json mode where
// stdout carries exactly one JSON object.
func CopyURLSilent(url string) error {
	if clipboard.Unsupported {
		return fmt.Errorf("clipboard unsupported on this platform")
	}
	return clipboard.WriteAll(url)
}

// CopyURL copies the printed (clean, credential-free) URL to the clipboard.
// The autologin QR variant never lands here: clipboard history and pastes
// persist, screen QRs don't. Failures warn only — headless sessions and
// missing linux backends are normal, never fatal.
func CopyURL(url string) {
	if err := CopyURLSilent(url); err != nil {
		notice.Warnf("clipboard copy failed (%v)", err)
		return
	}
	fmt.Println("  Clipboard: URL copied.")
}
