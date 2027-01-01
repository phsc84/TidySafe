package view

import (
	"slices"
	"strings"
	"testing"

	"github.com/phsc84/tidysafe/internal/wire"
)

// The times to choose from hold the one in force, once and in order (C232).
func TestIntervals(t *testing.T) {
	for now, want := range map[int][]string{
		60:   {"Every 1 minute", "Every 2 hours"},
		0:    {"Always at once", "Every 1 minute", "Every 2 hours"},
		90:   {"Every 1 minute", "Every 90 seconds", "Every 2 hours"},
		7200: {"Every 1 minute", "Every 2 hours"},
		9000: {"Every 1 minute", "Every 2 hours", "Every 150 minutes"},
	} {
		var got []string
		for _, o := range intervals("Every ", now, 60, 7200) {
			got = append(got, o.Label)
		}
		if !slices.Equal(got, want) {
			t.Errorf("%d: %q, want %q", now, got, want)
		}
	}
}

// Both views of the settings begin alike: the two buttons, and below them what the shown settings are (C240) and
// in which file (C242).
func TestSettingsHead(t *testing.T) {
	for name, c := range map[string]struct {
		page  Page
		off   string // the button of the view that is shown
		about string
		file  string
	}{
		"Mac":      {Settings(wire.Settings{Path: "/x"}, ListState{}), "mac", "Settings of TidySafe on the Mac. ", "File on the Mac"},
		"unloaded": {Page{Blocks: Unloaded(wire.PageSettings)}, "mac", "Settings of TidySafe on the Mac. ", ""},
		"PC":       {PC(PCSettings{Path: "/x"}), "pc", "Settings of TidySafe on this PC. ", "File on this PC"},
	} {
		if len(c.page.Blocks) < 2 || c.page.Desc != "" {
			t.Fatalf("%s: %+v", name, c.page)
		}
		views, _ := c.page.Blocks[0].(Row)
		about, _ := c.page.Blocks[1].(Text)
		if len(views.Items) != 2 || !strings.HasPrefix(about.Text, c.about) {
			t.Fatalf("%s: %+v, %+v", name, views, about)
		}
		var files []string
		for i, b := range c.page.Blocks {
			if f, ok := b.(Facts); ok && f.ID == "path" {
				files = append(files, f.Rows[0].Name)
				if i != 2 || f.Rows[0].Text != "/x" {
					t.Errorf("%s: block %d, %+v", name, i, f)
				}
			}
		}
		if strings.Join(files, " ") != c.file {
			t.Errorf("%s: files %q", name, files)
		}
		for i, text := range []string{"Mac", "PC"} {
			if b := views.Items[i]; b.Text != text || b.Disabled != (b.ID == c.off) || !b.Offline {
				t.Errorf("%s: %+v", name, b)
			}
		}
	}
}
