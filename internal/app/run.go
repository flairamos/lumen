package app

import (
	"log"
	"os"
	"runtime"
	"time"

	"gioui.org/app"
	"gioui.org/unit"
)

// installHangWatchdog writes all goroutine stacks to LUMEN_STACKDUMP after a
// delay. It is a diagnostic aid for suspected UI deadlocks in screenshot or kiosk
// runs; unset in normal use.
func installHangWatchdog() {
	path := os.Getenv("LUMEN_STACKDUMP")
	if path == "" {
		return
	}
	delay := 8 * time.Second
	if v := os.Getenv("LUMEN_STACKDUMP_DELAY_MS"); v != "" {
		if ms, err := time.ParseDuration(v + "ms"); err == nil {
			delay = ms
		}
	}
	time.AfterFunc(delay, func() {
		buf := make([]byte, 1<<22)
		n := runtime.Stack(buf, true)
		_ = os.WriteFile(path, buf[:n], 0o644)
	})
}

// Main opens the Lumen window and blocks until the app exits. The tiny root
// main package only parses flags; all window setup stays with the UI package so
// platform helpers and App state remain private.
func Main(opts Options) {
	// Must run before Gio creates the window so sizes and screenshots use real
	// per-monitor pixels.
	enableHighDPI()
	installCrashLog()
	installHangWatchdog()

	a := NewApp(opts)
	a.screenshotPath = opts.Screenshot

	go func() {
		// Fit the initial window into the cursor monitor's logical work area.
		// app.Size is in dp, so a 1440x900 dp window becomes 2880x1800 physical
		// on a 200% display and would spill over the screen.
		winW, winH := opts.Width, opts.Height
		if d := primaryDisplay(); d.Valid {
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
			// Frameless: the title bar owns minimize/maximize/close controls.
			app.Decorated(false),
			app.Size(unit.Dp(float32(winW)), unit.Dp(float32(winH))),
		)
		if err := a.run(w); err != nil {
			writeCrashLine("run: " + err.Error())
			log.Print(err)
			os.Exit(1)
		}
		// Gio app.Main blocks forever after the window closes. Without an
		// explicit exit the process relies on the Go runtime deadlock detector
		// (which writes a fatal error) or lingers while a background timer is
		// alive. Exit here once the DestroyEvent cleanup has completed.
		os.Exit(0)
	}()

	app.Main()
}
