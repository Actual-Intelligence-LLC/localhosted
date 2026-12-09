package display

import (
	"io"
	"math/rand/v2"
	"net/url"
	"os"

	"github.com/Actual-Intelligence-LLC/localhosted/internal/notice"
	"github.com/mattn/go-colorable"
	"github.com/mdp/qrterminal/v3"
)

// palette holds prebaked 256-color background codes for the QR "whites".
// All are light pastels: dark modules on light background is what phone
// cameras scan reliably. Never add dark codes here.
var palette = []string{
	"121", // mint
	"153", // ice
	"229", // lemon
	"223", // peach
	"189", // lilac
	"218", // rose
}

// QRText returns the string the QR encodes. With a password it bakes in an
// autologin userinfo (lqr:<pw>@) so the phone browser skips the login
// prompt; userinfo is url-encoded so @ : / % in passwords survive.
func QRText(rawURL, password string) string {
	if password == "" {
		return rawURL
	}
	u, err := url.Parse(rawURL)
	if err != nil || u.Host == "" {
		return rawURL
	}
	u.User = url.UserPassword("lqr", password)
	return u.String()
}

// RenderQR writes a full-block QR to w. color picks one random palette
// background; otherwise plain white. Exposed for tests.
func RenderQR(w io.Writer, text string, color bool) {
	white := qrterminal.WHITE
	if color {
		white = "\033[48;5;" + palette[rand.IntN(len(palette))] + "m  \033[0m"
	}
	qrterminal.GenerateWithConfig(text, qrterminal.Config{
		Level:     qrterminal.M,
		Writer:    w,
		BlackChar: qrterminal.BLACK,
		WhiteChar: white,
		QuietZone: qrterminal.QUIET_ZONE,
	})
}

// PrintQR prints the QR when stdout is a terminal. Piped output skips it
// silently (tier 4 → tier 5 downgrade: the plain link is already printed).
// Render failures warn but never fail the expose.
func PrintQR(text string, color bool) {
	fi, err := os.Stdout.Stat()
	if err != nil || fi.Mode()&os.ModeCharDevice == 0 {
		return
	}
	func() {
		defer func() {
			if recover() != nil {
				notice.Warnf("qr render failed")
			}
		}()
		RenderQR(colorable.NewColorableStdout(), text, color)
	}()
}
