package ui

import "github.com/egoist/mygo/ui"

func strokeIcon(shapes string) *ui.SVG {
	return ui.MustParseSVG([]byte(
		`<svg xmlns="http://www.w3.org/2000/svg" viewBox="0 0 20 20" fill="none" stroke="currentColor" stroke-width="1.65" stroke-linecap="round" stroke-linejoin="round">` +
			shapes + `</svg>`,
	))
}

var (
	iconCamera = strokeIcon(
		`<path d="M3 6.8A2 2 0 0 1 5 4.8h1.8l1.2-1.8h4l1.2 1.8H15a2 2 0 0 1 2 2v7.4a2 2 0 0 1-2 2H5a2 2 0 0 1-2-2Z"/>` +
			`<circle cx="10" cy="10.4" r="3.1"/>`,
	)
	iconFolder = strokeIcon(
		`<path d="M2.5 5.5A1.8 1.8 0 0 1 4.3 3.7h3.4l1.6 1.8h6.4a1.8 1.8 0 0 1 1.8 1.8v7.2a1.8 1.8 0 0 1-1.8 1.8H4.3a1.8 1.8 0 0 1-1.8-1.8Z"/>`,
	)
	iconRefresh = strokeIcon(
		`<path d="M16.5 10a6.5 6.5 0 1 1-1.7-4.4"/>` +
			`<path d="M16.5 3.6v3h-3"/>`,
	)
	iconSun = strokeIcon(
		`<circle cx="10" cy="10" r="3.4"/>` +
			`<path d="M10 2.5v1.8M10 15.7v1.8M2.5 10h1.8M15.7 10h1.8M4.7 4.7l1.3 1.3M14 14l1.3 1.3M15.3 4.7 14 6M6 14l-1.3 1.3"/>`,
	)
	iconMoon = strokeIcon(
		`<path d="M16.2 11.8A6.5 6.5 0 0 1 8.2 3.8a6.5 6.5 0 1 0 8 8Z"/>`,
	)
	iconCopy = strokeIcon(
		`<rect x="7" y="7" width="9.5" height="9.5" rx="2"/>` +
			`<path d="M13 7V5.5A2 2 0 0 0 11 3.5H5.5a2 2 0 0 0-2 2V11a2 2 0 0 0 2 2H7"/>`,
	)
	iconGrid = strokeIcon(
		`<rect x="3" y="3" width="5.8" height="5.8" rx="1.4"/>` +
			`<rect x="11.2" y="3" width="5.8" height="5.8" rx="1.4"/>` +
			`<rect x="3" y="11.2" width="5.8" height="5.8" rx="1.4"/>` +
			`<rect x="11.2" y="11.2" width="5.8" height="5.8" rx="1.4"/>`,
	)
	iconCalendar = strokeIcon(
		`<rect x="3" y="4.2" width="14" height="12.8" rx="2.2"/>` +
			`<path d="M6.8 2.6v3M13.2 2.6v3M3 8.2h14"/>`,
	)
	iconImageSize = strokeIcon(
		`<rect x="2.8" y="4" width="14.4" height="12" rx="2.2"/>` +
			`<path d="m4.5 13.8 3.6-4.2 2.9 3.1 2-2.2 2.5 3.3"/>` +
			`<circle cx="13.2" cy="7.5" r="1.1"/>`,
	)
	iconClose = strokeIcon(
		`<path d="M5.2 5.2 14.8 14.8M14.8 5.2 5.2 14.8"/>`,
	)
	iconChevronLeft = strokeIcon(
		`<path d="M12.2 4.5 6.8 10l5.4 5.5"/>`,
	)
	iconChevronRight = strokeIcon(
		`<path d="M7.8 4.5 13.2 10l-5.4 5.5"/>`,
	)
	iconCheck = strokeIcon(
		`<path d="m4.5 10.4 3.5 3.6 7.5-7.8"/>`,
	)
	iconSparkles = strokeIcon(
		`<path d="M10 2.5 11.6 7.4 16.5 9 11.6 10.6 10 15.5 8.4 10.6 3.5 9 8.4 7.4Z"/>` +
			`<path d="M15.8 13.5 16.5 15.5 18.5 16.2 16.5 16.9 15.8 18.9 15.1 16.9 13.1 16.2 15.1 15.5Z"/>`,
	)
	iconAlert = strokeIcon(
		`<path d="M10 3.2 17.2 15.8a1.2 1.2 0 0 1-1.05 1.8H3.85a1.2 1.2 0 0 1-1.05-1.8Z"/>` +
			`<path d="M10 8.2v3.6M10 14.4h.01"/>`,
	)
	iconMountain = strokeIcon(
		`<path d="M2.5 15.5 8.2 5.8l3.3 4.8 2.2-3 3.8 7.9Z"/>` +
			`<path d="m6.4 8.9 1.8 1.2 1.8-1.4"/>`,
	)
)
