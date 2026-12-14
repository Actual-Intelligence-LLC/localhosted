package tunnel

import (
	"strings"
	"testing"
)

const serveStatusJSON = `{
  "TCP": {"443": {"HTTPS": true}},
  "Web": {
    "host.tail.ts.net:443": {
      "Handlers": {"/": {"Proxy": "http://127.0.0.1:3000"}}
    },
    "host.tail.ts.net:8443": {
      "Handlers": {"/": {"Proxy": "http://127.0.0.1:4096"}}
    },
    "host.tail.ts.net:9443": {
      "Handlers": {"/": {"Proxy": ""}, "/api": {"Proxy": "http://127.0.0.1:8080"}}
    }
  },
  "AllowFunnel": {"host.tail.ts.net:443": true}
}`

func TestParseMappings(t *testing.T) {
	maps, err := parseMappings([]byte(serveStatusJSON))
	if err != nil {
		t.Fatal(err)
	}
	if len(maps) != 4 {
		t.Fatalf("got %d mappings, want 4 (the empty-Proxy handler still occupies its front): %+v", len(maps), maps)
	}
	byFront := map[string][]Mapping{}
	for _, m := range maps {
		byFront[m.Front] = append(byFront[m.Front], m)
	}

	fronts := byFront["443"]
	if len(fronts) != 1 || fronts[0].Proxy != "http://127.0.0.1:3000" || !fronts[0].Funnel {
		t.Fatalf("443 mappings = %+v", fronts)
	}
	fronts = byFront["8443"]
	if len(fronts) != 1 || fronts[0].Proxy != "http://127.0.0.1:4096" || fronts[0].Funnel {
		t.Fatalf("8443 mappings = %+v", fronts)
	}
	fronts = byFront["9443"]
	var proxied, occupied int
	for _, m := range fronts {
		switch m.Proxy {
		case "":
			occupied++
		case "http://127.0.0.1:8080":
			proxied++
		}
	}
	if len(fronts) != 2 || proxied != 1 || occupied != 1 {
		t.Fatalf("9443 mappings = %+v, want one proxy and one occupied handler", fronts)
	}
}

func TestParseMappingsMalformed(t *testing.T) {
	if _, err := parseMappings([]byte("not json")); err == nil {
		t.Fatal("expected an error for malformed JSON")
	}
	if maps, err := parseMappings([]byte("{}")); err != nil || len(maps) != 0 {
		t.Fatalf("empty config: maps=%+v err=%v", maps, err)
	}
}

func TestAllocateFront(t *testing.T) {
	used := func(fronts ...string) []Mapping {
		maps := make([]Mapping, 0, len(fronts))
		for _, f := range fronts {
			maps = append(maps, Mapping{Front: f, Proxy: "http://127.0.0.1:3000"})
		}
		return maps
	}
	cases := []struct {
		name    string
		maps    []Mapping
		funnel  bool
		want    string
		wantErr string
	}{
		{"private first", nil, false, "443", ""},
		{"private skips 443", used("443"), false, "8443", ""},
		{"private treats a non-proxy handler as occupied", []Mapping{{Front: "443", Proxy: ""}}, false, "8443", ""},
		{"private skips 443 8443", used("443", "8443"), false, "9443", ""},
		{"private falls back to the dynamic range", used("443", "8443", "9443", "10443", "12443"), false, "20000", ""},
		{"private dynamic range skips used fronts", used("443", "8443", "9443", "10443", "12443", "20000"), false, "20001", ""},
		{"private counts an empty proxy on the dynamic front", []Mapping{
			{Front: "443", Proxy: "http://127.0.0.1:3000"},
			{Front: "8443", Proxy: "http://127.0.0.1:4096"},
			{Front: "9443", Proxy: "http://127.0.0.1:5000"},
			{Front: "10443", Proxy: "http://127.0.0.1:5001"},
			{Front: "12443", Proxy: "http://127.0.0.1:5002"},
			{Front: "20000", Proxy: ""},
		}, false, "20001", ""},
		{"public first", nil, true, "443", ""},
		{"public skips 443", used("443"), true, "8443", ""},
		{"public skips 443 8443", used("443", "8443"), true, "10000", ""},
		{"public exhausted", used("443", "8443", "10000"), true, "", "no free tailscale funnel front"},
	}
	for _, tc := range cases {
		got, err := AllocateFront(tc.maps, tc.funnel)
		if tc.wantErr != "" {
			if err == nil || !strings.Contains(err.Error(), tc.wantErr) {
				t.Fatalf("%s: got %q err=%v, want error containing %q", tc.name, got, err, tc.wantErr)
			}
			continue
		}
		if err != nil || got != tc.want {
			t.Fatalf("%s: got %q err=%v, want %q", tc.name, got, err, tc.want)
		}
	}
}

func TestFrontURL(t *testing.T) {
	if got := frontURL("host.tail.ts.net.", "443"); got != "https://host.tail.ts.net." {
		t.Fatalf("443 URL = %q", got)
	}
	if got := frontURL("host.tail.ts.net.", "8443"); got != "https://host.tail.ts.net.:8443" {
		t.Fatalf("8443 URL = %q", got)
	}
}

func TestServeLAN(t *testing.T) {
	if got := ServeLAN("192.168.1.20", 51234); got != "http://192.168.1.20:51234" {
		t.Fatalf("ServeLAN = %q", got)
	}
}
