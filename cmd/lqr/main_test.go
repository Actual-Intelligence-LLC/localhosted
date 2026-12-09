package main

import "testing"

func TestJSONRequested(t *testing.T) {
	cases := []struct {
		args []string
		want bool
	}{
		{[]string{"--json"}, true},
		{[]string{"-json"}, true},
		{[]string{"--json=true"}, true},
		{[]string{"--json=false"}, false},
		{[]string{"--json=0"}, false},
		{[]string{"--json=FALSE"}, false},
		{[]string{"--json=1"}, true},
		{[]string{"--json", "--json=false"}, false},
		{[]string{"kill", "3000", "--json"}, true},
		{[]string{"--json", "ls"}, true},
		{[]string{"3000"}, false},
	}
	for _, tc := range cases {
		if got := jsonRequested(tc.args); got != tc.want {
			t.Fatalf("jsonRequested(%q) = %v, want %v", tc.args, got, tc.want)
		}
	}
}

func TestIsNumeric(t *testing.T) {
	for _, s := range []string{"0", "3000", "65535", "-1"} {
		if !isNumeric(s) {
			t.Fatalf("isNumeric(%q) = false", s)
		}
	}
	for _, s := range []string{"", "all", "30m", "3e3"} {
		if isNumeric(s) {
			t.Fatalf("isNumeric(%q) = true", s)
		}
	}
}
