package main

import (
	"embed"
	"sync"

	"gioui.org/font"
	"gioui.org/font/opentype"
	"gioui.org/text"
)

// Bundled OFL fonts so the app does not depend on Google Fonts being reachable
// at runtime. Outfit is the UI face, JetBrains Mono the code face.
//
//go:embed assets/fonts/*.ttf
var bundledFontFS embed.FS

type bundledFace struct {
	file     string
	typeface string
	weight   font.Weight
}

var bundledFaceSpecs = []bundledFace{
	{"Outfit-300.ttf", "Outfit", font.Weight(-100)}, // CSS 300
	{"Outfit-400.ttf", "Outfit", font.Normal},
	{"Outfit-500.ttf", "Outfit", font.Medium},
	{"Outfit-600.ttf", "Outfit", font.SemiBold},
	{"Outfit-700.ttf", "Outfit", font.Bold},
	{"JetBrainsMono-400.ttf", "JetBrains Mono", font.Normal},
	{"JetBrainsMono-500.ttf", "JetBrains Mono", font.Medium},
	{"JetBrainsMono-700.ttf", "JetBrains Mono", font.Bold},
}

var (
	bundledFacesOnce sync.Once
	bundledFaceList  []text.FontFace
)

// loadBundledFaces parses the embedded TTFs once. Faces are registered with
// their CSS-style family and weight so typeface fallback lists can match them.
func loadBundledFaces() []text.FontFace {
	bundledFacesOnce.Do(func() {
		for _, spec := range bundledFaceSpecs {
			data, err := bundledFontFS.ReadFile("assets/fonts/" + spec.file)
			if err != nil {
				continue
			}
			parsed, err := opentype.Parse(data)
			if err != nil {
				continue
			}
			bundledFaceList = append(bundledFaceList, text.FontFace{
				Font: font.Font{Typeface: font.Typeface(spec.typeface), Weight: spec.weight},
				Face: parsed,
			})
		}
	})
	return bundledFaceList
}

var (
	appShaperOnce sync.Once
	appShaper     *text.Shaper
)

// appTextShaper returns the process-wide shaper with bundled fonts layered in
// front of the Windows system fonts (which still provide CJK fallback).
func appTextShaper() *text.Shaper {
	appShaperOnce.Do(func() {
		appShaper = text.NewShaper(text.WithCollection(loadBundledFaces()))
	})
	return appShaper
}
