package fastcolor

import (
	"strings"
	"testing"
)

func TestWriteStringFixedWidths(t *testing.T) {
	defer func(old bool) { NoColor = old }(NoColor)
	NoColor = true

	// "Café" is 4 characters, so the padding is width-4. The widths sit around
	// one and two times the length of the padding string.
	for _, width := range []int{5, 135, 136, 137, 267, 268, 269, 1000} {
		padding := strings.Repeat(" ", width-4)

		var sb strings.Builder
		Reset.WriteStringFixed(&sb, "Café", width, false)
		if got, want := sb.String(), "Café"+padding; got != want {
			t.Errorf("width %d, right padding: got %q, want %q", width, got, want)
		}

		sb.Reset()
		Reset.WriteStringFixed(&sb, "Café", width, true)
		if got, want := sb.String(), padding+"Café"; got != want {
			t.Errorf("width %d, left padding: got %q, want %q", width, got, want)
		}
	}
}

func TestWriteStringFixedColor(t *testing.T) {
	defer func(old bool) { NoColor = old }(NoColor)
	NoColor = false

	var sb strings.Builder
	FgBlue.WriteStringFixed(&sb, "", 300, false)
	if got, want := sb.String(), "\x1b[34m"+strings.Repeat(" ", 300)+"\x1b[0m"; got != want {
		t.Errorf("got %q, want %q", got, want)
	}
}
