package main

import (
	"flag"

	"lumen/internal/app"
)

// The root package is intentionally tiny: flag parsing only. The workbench,
// services and platform helpers live under internal/app.
func main() {
	opts := app.Options{}
	flag.StringVar(&opts.Root, "root", "", "workspace root directory")
	flag.BoolVar(&opts.Fresh, "fresh", false, "do not restore the previous workspace/tabs")
	flag.StringVar(&opts.Open, "open", "", "file to open at startup")
	flag.StringVar(&opts.Screenshot, "screenshot", "", "capture the window to this PNG after startup and exit")
	flag.IntVar(&opts.ShotDelay, "shot-delay", 0, "extra delay in ms before the startup screenshot is taken")
	flag.StringVar(&opts.Panel, "panel", "", "open a panel at startup: tree, palette, search, settings, keys, workspace, drawer, find, replace, goto, debug, quality, history, split, tabs, hover")
	flag.StringVar(&opts.Search, "search", "", "query for the startup search / find panel")
	flag.IntVar(&opts.Line, "line", 0, "place the caret at this 1-based line after opening -open")
	flag.IntVar(&opts.Col, "col", 0, "place the caret at this 1-based column (default: line start)")
	flag.StringVar(&opts.Exec, "exec", "", "command to run in the terminal drawer at startup")
	flag.IntVar(&opts.DrawerTab, "drawer-tab", 0, "drawer tab at startup: 0 problems, 1 git, 2 terminal")
	flag.IntVar(&opts.Width, "width", 1440, "initial window width in dp")
	flag.IntVar(&opts.Height, "height", 900, "initial window height in dp")
	flag.IntVar(&opts.BreakLine, "brk", 0, "set a breakpoint at this 1-based line before a debug startup")
	flag.Parse()

	app.Main(opts)
}
