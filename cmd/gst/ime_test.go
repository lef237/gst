package main

import (
	"slices"
	"testing"
)

func decodeAll(t *testing.T, chunks ...string) []string {
	t.Helper()
	in := make(chan []byte, len(chunks))
	for _, chunk := range chunks {
		in <- []byte(chunk)
	}
	close(in)
	var got []string
	for key := range decodeKeys(t.Context(), in) {
		got = append(got, key)
	}
	return got
}

func TestFullWidthKeysActAsTheirASCIIKeys(t *testing.T) {
	for _, tt := range []struct {
		name   string
		chunks []string
		want   []string
	}{
		{"letters, digits and signs", []string{"ｊｋＱ４？"}, []string{"j", "k", "Q", "4", "?"}},
		{"ideographic space", []string{"　"}, []string{" "}},
		{"mixed with ASCII and arrows", []string{"jｊ\x1b[Bｑ"}, []string{"j", "j", "down", "q"}},
		{"split inside a character", []string{"\xef", "\xbd", "\x8aq"}, []string{"j", "q"}},
		{"kana", []string{"あ"}, []string{imeKey}},
		{"kana split inside a character", []string{"\xe3\x81", "\x82"}, []string{imeKey}},
		{"letters around kana are not commands", []string{"qっｑ\x1b[A"}, []string{imeKey, "up"}},
		{"kana before Enter", []string{"か\nj"}, []string{imeKey, "\n", "j"}},
		{"invalid bytes", []string{"\xffj\xe3"}, []string{"j"}},
	} {
		if got := decodeAll(t, tt.chunks...); !slices.Equal(got, tt.want) {
			t.Errorf("%s: got %q, want %q", tt.name, got, tt.want)
		}
	}
}

func TestCursorWaitsAfterTheKeyHints(t *testing.T) {
	for frame, want := range map[string]string{
		"title\nbody\n[keys] q:quit":         "\x1b[3;15H",
		"title\n\x1b[2m[keys]\x1b[0m q:quit": "\x1b[2;15H",
		"one line":                           "\x1b[1;10H",
	} {
		if got := parkCursor(frame); got != want {
			t.Errorf("parkCursor(%q) = %q, want %q", frame, got, want)
		}
	}
}
