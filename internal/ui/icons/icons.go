package icons

import "github.com/egoist/mygo/ui"

func stroke(shapes string) *ui.SVG {
	return ui.MustParseSVG([]byte(
		`<svg xmlns="http://www.w3.org/2000/svg" viewBox="0 0 20 20" fill="none" stroke="currentColor" stroke-width="1.65" stroke-linecap="round" stroke-linejoin="round">` +
			shapes + `</svg>`,
	))
}

var (
	Play       = stroke(`<path d="M7 4.5l9 5.5-9 5.5z" fill="currentColor" stroke="none"/>`)
	Pause      = stroke(`<path d="M7.2 5.2v9.6M12.8 5.2v9.6" stroke-width="2.1"/>`)
	Fullscreen = stroke(
		`<path d="M3.5 7.2V4.7a1.2 1.2 0 0 1 1.2-1.2h2.5"/>` +
			`<path d="M12.8 3.5h2.5a1.2 1.2 0 0 1 1.2 1.2v2.5"/>` +
			`<path d="M16.5 12.8v2.5a1.2 1.2 0 0 1-1.2 1.2h-2.5"/>` +
			`<path d="M7.2 16.5H4.7a1.2 1.2 0 0 1-1.2-1.2v-2.5"/>`,
	)
	Volume = stroke(
		`<path d="M3.8 8h2.8l3.8-3.2v10.4L6.6 12H3.8a1 1 0 0 1-1-1V9a1 1 0 0 1 1-1Z"/>` +
			`<path d="M13.5 7.4a3.6 3.6 0 0 1 0 5.2M15.8 5.4a6.4 6.4 0 0 1 0 9.2"/>`,
	)
	VolumeMute = stroke(
		`<path d="M3.8 8h2.8l3.8-3.2v10.4L6.6 12H3.8a1 1 0 0 1-1-1V9a1 1 0 0 1 1-1Z"/>` +
			`<path d="M13.5 8l3.6 4M17.1 8l-3.6 4"/>`,
	)

	Camera = stroke(
		`<path d="M3 6.8A2 2 0 0 1 5 4.8h1.8l1.2-1.8h4l1.2 1.8H15a2 2 0 0 1 2 2v7.4a2 2 0 0 1-2 2H5a2 2 0 0 1-2-2Z"/>` +
			`<circle cx="10" cy="10.4" r="3.1"/>`,
	)
	Folder = stroke(
		`<path d="M2.5 5.5A1.8 1.8 0 0 1 4.3 3.7h3.4l1.6 1.8h6.4a1.8 1.8 0 0 1 1.8 1.8v7.2a1.8 1.8 0 0 1-1.8 1.8H4.3a1.8 1.8 0 0 1-1.8-1.8Z"/>`,
	)
	Refresh = stroke(
		`<path d="M16.5 10a6.5 6.5 0 1 1-1.7-4.4"/>` +
			`<path d="M16.5 3.6v3h-3"/>`,
	)
	Sun = stroke(
		`<circle cx="10" cy="10" r="3.4"/>` +
			`<path d="M10 2.5v1.8M10 15.7v1.8M2.5 10h1.8M15.7 10h1.8M4.7 4.7l1.3 1.3M14 14l1.3 1.3M15.3 4.7 14 6M6 14l-1.3 1.3"/>`,
	)
	Moon = stroke(
		`<path d="M16.2 11.8A6.5 6.5 0 0 1 8.2 3.8a6.5 6.5 0 1 0 8 8Z"/>`,
	)
	Copy = stroke(
		`<rect x="7" y="7" width="9.5" height="9.5" rx="2"/>` +
			`<path d="M13 7V5.5A2 2 0 0 0 11 3.5H5.5a2 2 0 0 0-2 2V11a2 2 0 0 0 2 2H7"/>`,
	)
	Grid = stroke(
		`<rect x="3" y="3" width="5.8" height="5.8" rx="1.4"/>` +
			`<rect x="11.2" y="3" width="5.8" height="5.8" rx="1.4"/>` +
			`<rect x="3" y="11.2" width="5.8" height="5.8" rx="1.4"/>` +
			`<rect x="11.2" y="11.2" width="5.8" height="5.8" rx="1.4"/>`,
	)
	ImageSize = stroke(
		`<rect x="2.8" y="4" width="14.4" height="12" rx="2.2"/>` +
			`<path d="m4.5 13.8 3.6-4.2 2.9 3.1 2-2.2 2.5 3.3"/>` +
			`<circle cx="13.2" cy="7.5" r="1.1"/>`,
	)
	GalleryAspect = stroke(
		`<rect x="2.7" y="5.5" width="14.6" height="9" rx="1.7"/>` +
			`<path d="M10 4 7.6.5h4.8Zm0 12 2.4 3.5H7.6Z" fill="currentColor" stroke="none"/>`,
	)
	GallerySquare = stroke(
		`<rect x="4.5" y="5.5" width="11" height="9" rx="1.7"/>` +
			`<path d="M10 .5 12.4 4H7.6Zm0 19-2.4-3.5h4.8Z" fill="currentColor" stroke="none"/>`,
	)
	GalleryLayout = GalleryAspect
	BurstOff      = stroke(
		`<rect x="2.6" y="4.8" width="6.2" height="10.4" rx="1.6"/>` +
			`<rect x="11.2" y="4.8" width="6.2" height="10.4" rx="1.6"/>`,
	)
	BurstOn = stroke(
		`<path d="M6.8 3.2h6.4"/>` +
			`<path d="M4.8 6h10.4"/>` +
			`<rect x="3" y="8.8" width="14" height="8.4" rx="2"/>` +
			`<path d="m7.8 13.1 1.6 1.6 3-3.2"/>`,
	)
	Similar = stroke(
		`<path d="M7.8 15.8H4.5A1.7 1.7 0 0 1 2.8 14.1V5a1.7 1.7 0 0 1 1.7-1.7h10.1A1.7 1.7 0 0 1 16.3 5v2"/>` +
			`<path d="m4.8 11.4 2.1-2.5 1.4 1.4m7.3 4.5 2.4 2.4"/>` +
			`<circle cx="12.9" cy="12" r="3.8"/>`,
	)
	Close = stroke(
		`<path d="M5.2 5.2 14.8 14.8M14.8 5.2 5.2 14.8"/>`,
	)
	ChevronLeft = stroke(
		`<path d="M12.2 4.5 6.8 10l5.4 5.5"/>`,
	)
	ChevronRight = stroke(
		`<path d="M7.8 4.5 13.2 10l-5.4 5.5"/>`,
	)
	ChevronDown = stroke(
		`<path d="M4.8 7.5 10 12.7l5.2-5.2"/>`,
	)
	ChevronUpDown = stroke(
		`<path d="M6.8 7.6 10 4.4l3.2 3.2M6.8 12.4 10 15.6l3.2-3.2"/>`,
	)
	Check = stroke(
		`<path d="m4.5 10.4 3.5 3.6 7.5-7.8"/>`,
	)
	Sparkles = stroke(
		`<path d="M10 2.5 11.6 7.4 16.5 9 11.6 10.6 10 15.5 8.4 10.6 3.5 9 8.4 7.4Z"/>` +
			`<path d="M15.8 13.5 16.5 15.5 18.5 16.2 16.5 16.9 15.8 18.9 15.1 16.9 13.1 16.2 15.1 15.5Z"/>`,
	)
	Alert = stroke(
		`<path d="M10 3.2 17.2 15.8a1.2 1.2 0 0 1-1.05 1.8H3.85a1.2 1.2 0 0 1-1.05-1.8Z"/>` +
			`<path d="M10 8.2v3.6M10 14.4h.01"/>`,
	)
	Minus = stroke(
		`<path d="M4.8 10h10.4"/>`,
	)
	Plus = stroke(
		`<path d="M10 4.8v10.4M4.8 10h10.4"/>`,
	)
	Settings = stroke(
		`<path d="M8.6 2.4H11.4L11.8 4.3 12.8 4.7 14.4 3.7 16.3 5.6 15.3 7.2 15.7 8.2 17.6 8.6` +
			`V11.4L15.7 11.8 15.3 12.8 16.3 14.4 14.4 16.3 12.8 15.3 11.8 15.7 11.4 17.6` +
			`H8.6L8.2 15.7 7.2 15.3 5.6 16.3 3.7 14.4 4.7 12.8 4.3 11.8 2.4 11.4` +
			`V8.6L4.3 8.2 4.7 7.2 3.7 5.6 5.6 3.7 7.2 4.7 8.2 4.3Z"/>` +
			`<circle cx="10" cy="10" r="2.6"/>`,
	)
	Globe = stroke(
		`<circle cx="10" cy="10" r="6.8"/>` +
			`<path d="M10 3.2a10.2 10.2 0 0 1 0 13.6 10.2 10.2 0 0 1 0-13.6"/>` +
			`<path d="M3.4 10h13.2"/>`,
	)
	Cloud = stroke(
		`<path d="M6.4 15.5h8.1a3.4 3.4 0 0 0 .5-6.75A4.9 4.9 0 0 0 5.5 7.4a3.6 3.6 0 0 0 .9 8.1Z"/>`,
	)
	CloudUp = stroke(
		`<path d="M6.2 15.3H5.5a3.5 3.5 0 0 1-.4-6.98 4.8 4.8 0 0 1 9.3-1.2 3.3 3.3 0 0 1 .4 6.55"/>` +
			`<path d="M10 16.8V10.5M7.6 12.8 10 10.4l2.4 2.4"/>`,
	)
	CloudDown = stroke(
		`<path d="M6.2 15.3H5.5a3.5 3.5 0 0 1-.4-6.98 4.8 4.8 0 0 1 9.3-1.2 3.3 3.3 0 0 1 .4 6.55"/>` +
			`<path d="M10 10.4v6.4M7.6 14.4 10 16.8l2.4-2.4"/>`,
	)
	Trash = stroke(
		`<path d="M4.2 5.8h11.6M7.6 5.8V4.3a1 1 0 0 1 1-1h2.8a1 1 0 0 1 1 1v1.5"/>` +
			`<path d="M5.6 5.8l.7 9.7a1.5 1.5 0 0 0 1.5 1.4h4.4a1.5 1.5 0 0 0 1.5-1.4l.7-9.7"/>`,
	)
)
