package snapshot

import (
	"fmt"
	"image/png"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"time"

	"github.com/muesli/termenv"
	"github.com/tornikegomareli/rex-stack/internal/rex"
)

// Options say what to draw and where to save it.
type Options struct {
	Block  string
	Title  string
	Masks  []string // more patterns to mask
	Dir    string   // where to save; empty means where macOS saves screenshots
	NoCopy bool     // leave the clipboard alone
}

// Run draws the block, saves the picture, puts it on the clipboard and prints
// what it did. It runs in a small floating pane, so it can ask its own
// terminal for the Rex theme's default colors.
func Run(o Options) error {
	fg, bg := themeColors()
	place, err := rex.Locate(o.Block)
	if err != nil {
		return err
	}
	scr, err := Capture(place, o.Block)
	if err != nil {
		return err
	}
	masked, err := scr.Mask(o.Masks)
	if err != nil {
		return err
	}
	img, err := Render(scr, Style{Title: o.Title, Fg: fg, Bg: bg, Scale: 2})
	if err != nil {
		return err
	}
	dir := o.Dir
	if dir == "" {
		dir = screenshotDir()
	}
	path := filepath.Join(dir, "Rex Snapshot "+time.Now().Format("2006-01-02 at 15.04.05")+".png")
	f, err := os.Create(path)
	if err != nil {
		return err
	}
	if err := png.Encode(f, img); err != nil {
		f.Close()
		return err
	}
	if err := f.Close(); err != nil {
		return err
	}
	copied := !o.NoCopy && exec.Command("osascript", "-e",
		fmt.Sprintf(`set the clipboard to (read (POSIX file %q) as «class PNGf»)`, path)).Run() == nil

	home, _ := os.UserHomeDir()
	show := strings.Replace(path, home, "~", 1)
	note := "saved"
	if copied {
		note = "saved and copied"
	}
	fmt.Printf("\n  \x1b[32m✓\x1b[0m snapshot %s\n  \x1b[2m%s\x1b[0m\n", note, show)
	if masked > 0 {
		fmt.Printf("  \x1b[2m%d secret(s) masked\x1b[0m\n", masked)
	}
	// In its own pane, leave the message up long enough to read.
	if info, err := os.Stdout.Stat(); err == nil && info.Mode()&os.ModeCharDevice != 0 {
		time.Sleep(1800 * time.Millisecond)
	}
	return nil
}

func themeColors() (fg, bg [3]uint8) {
	fg, bg = [3]uint8{0xd8, 0xde, 0xe9}, [3]uint8{0x16, 0x18, 0x1d}
	out := termenv.NewOutput(os.Stdout)
	done := make(chan [2]termenv.Color, 1)
	go func() { done <- [2]termenv.Color{out.ForegroundColor(), out.BackgroundColor()} }()
	select {
	case c := <-done:
		if v, ok := c[0].(termenv.RGBColor); ok {
			fg = hex(string(v))
		}
		if v, ok := c[1].(termenv.RGBColor); ok {
			bg = hex(string(v))
		}
	case <-time.After(500 * time.Millisecond):
	}
	return fg, bg
}

func hex(s string) [3]uint8 {
	var r, g, b uint8
	fmt.Sscanf(strings.TrimPrefix(s, "#"), "%02x%02x%02x", &r, &g, &b)
	return [3]uint8{r, g, b}
}

// screenshotDir is where macOS saves screenshots, or the Desktop.
func screenshotDir() string {
	if b, err := exec.Command("defaults", "read", "com.apple.screencapture", "location").Output(); err == nil {
		dir := strings.TrimSpace(string(b))
		if strings.HasPrefix(dir, "~") {
			home, _ := os.UserHomeDir()
			dir = filepath.Join(home, dir[1:])
		}
		if info, err := os.Stat(dir); err == nil && info.IsDir() {
			return dir
		}
	}
	home, _ := os.UserHomeDir()
	return filepath.Join(home, "Desktop")
}
