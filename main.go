package main

import (
	"flag"
	"log"
	"os"

	"gioui.org/app"
	"gioui.org/unit"
)

func main() {
	// Must run before Gio creates the window so sizes and screenshots use real
	// per-monitor pixels.
	enableHighDPI()
	opts := Options{}
	flag.StringVar(&opts.Root, "root", "", "workspace root directory")
	flag.StringVar(&opts.Open, "open", "", "file to open at startup")
	flag.StringVar(&opts.Screenshot, "screenshot", "", "capture the window to this PNG after startup and exit")
	flag.StringVar(&opts.Panel, "panel", "", "open a panel at startup: tree, palette, search, settings, keys, workspace, drawer")
	flag.StringVar(&opts.Search, "search", "", "query for the startup search panel")
	flag.StringVar(&opts.Exec, "exec", "", "command to run in the terminal drawer at startup")
	flag.IntVar(&opts.DrawerTab, "drawer-tab", 0, "drawer tab at startup: 0 problems, 1 git, 2 terminal")
	flag.IntVar(&opts.Width, "width", 1440, "initial window width in dp")
	flag.IntVar(&opts.Height, "height", 900, "initial window height in dp")
	flag.IntVar(&opts.BreakLine, "brk", 0, "set a breakpoint at this 1-based line before a debug startup")
	flag.Parse()

	a := NewApp(opts)
	a.screenshotPath = opts.Screenshot

	go func() {
		// Fit the initial window into the cursor monitor's logical work area.
		// app.Size is in dp, so a 1440x900 dp window becomes 2880x1800 physical
		// on a 200% display and would spill over the screen.
		winW, winH := opts.Width, opts.Height
		if d := currentDisplay(); d.Valid {
			_, _, lw, lh := d.logical()
			if lw > 0 && winW > lw-16 {
				winW = lw - 16
			}
			if lh > 0 && winH > lh-48 {
				winH = lh - 48
			}
		}
		w := new(app.Window)
		w.Option(
			app.Title("Lumen"),
			// Frameless: the 52dp axis row doubles as the title bar with its
			// own minimize/maximize/close controls (top padding is removed).
			app.Decorated(false),
			app.Size(unit.Dp(float32(winW)), unit.Dp(float32(winH))),
		)
		if err := a.run(w); err != nil {
			log.Print(err)
		}
	}()

	app.Main()
	os.Exit(0)
}
