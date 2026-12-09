package display

import (
	"strings"
	"testing"
)

func TestQRTextNoPassword(t *testing.T) {
	if got := QRText("https://abc.tail.ts.net/", ""); got != "https://abc.tail.ts.net/" {
		t.Fatalf("got %q", got)
	}
}

func TestQRTextPassword(t *testing.T) {
	got := QRText("https://abc.tail.ts.net/", "secret")
	if got != "https://lqr:secret@abc.tail.ts.net/" {
		t.Fatalf("got %q", got)
	}
}

func TestQRTextSpecialChars(t *testing.T) {
	got := QRText("http://10.0.0.5:3001/", "p@ss:w/d%")
	u := "http://lqr:p%40ss%3Aw%2Fd%25@10.0.0.5:3001/"
	if got != u {
		t.Fatalf("got %q want %q", got, u)
	}
}

func TestQRTextBadURL(t *testing.T) {
	if got := QRText("::not-a-url", "secret"); got != "::not-a-url" {
		t.Fatalf("got %q", got)
	}
}

func TestRenderQR(t *testing.T) {
	var plain strings.Builder
	RenderQR(&plain, "https://lqr:secret@abc.tail.ts.net/", false)
	if plain.Len() < 100 || !strings.Contains(plain.String(), "\x1b[") {
		t.Fatalf("plain render too short or not ansi: %d bytes", plain.Len())
	}
	if !strings.Contains(plain.String(), "47m") {
		t.Fatalf("plain render missing white bg")
	}

	var colored strings.Builder
	RenderQR(&colored, "https://lqr:secret@abc.tail.ts.net/", true)
	if !strings.Contains(colored.String(), "48;5;") {
		t.Fatalf("colored render missing 256-color bg")
	}
}
