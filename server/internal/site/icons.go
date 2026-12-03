package site

import "html/template"

// The site's line icons (24 × 24, drawn in the text's colour).
var iconPaths = map[string]string{
	"lock":     `<rect x="5" y="11" width="14" height="10" rx="2"/><path d="M8 11V7a4 4 0 0 1 8 0v4"/>`,
	"iphone":   `<rect x="6" y="2" width="12" height="20" rx="3"/><rect x="9.5" y="4.6" width="5" height="2" rx="1" fill="currentColor" stroke="none"/>`,
	"android":  `<rect x="5.5" y="2" width="12" height="20" rx="2.4"/><circle cx="11.5" cy="5.7" r="1.15" fill="currentColor" stroke="none"/><path d="M18.9 8.6v2.6" stroke-width="1.3"/>`,
	"tablet":   `<rect x="4" y="2" width="16" height="20" rx="2"/><path d="M11 18h2"/>`,
	"laptop":   `<rect x="4" y="5" width="16" height="11" rx="2"/><path d="M2 19h20"/>`,
	"monitor":  `<rect x="3" y="4" width="18" height="12" rx="2"/><path d="M8 20h8M12 16v4"/>`,
	"terminal": `<rect x="3" y="4" width="18" height="16" rx="2"/><path d="M7 9l3 3-3 3M13 15h4"/>`,
	"globe":    `<circle cx="12" cy="12" r="9"/><path d="M3 12h18M12 3a14 14 0 0 1 0 18M12 3a14 14 0 0 0 0 18"/>`,
	"clock":    `<circle cx="12" cy="12" r="9"/><path d="M12 7v5l3 2"/>`,
	"key":      `<circle cx="8" cy="15" r="4"/><path d="M11 12l9-9M17 6l3 3"/>`,
	"code":     `<path d="M8 7l-5 5 5 5M16 7l5 5-5 5"/>`,
	"server":   `<rect x="3" y="4" width="18" height="7" rx="2"/><rect x="3" y="13" width="18" height="7" rx="2"/><path d="M7 7.5h.01M7 16.5h.01"/>`,
	"keyboard": `<rect x="2" y="6" width="20" height="12" rx="2"/><path d="M6 10h.01M10 10h.01M14 10h.01M18 10h.01M7 14h10"/>`,
	"share":    `<path d="M12 3v12M8 7l4-4 4 4"/><path d="M5 12v7a2 2 0 0 0 2 2h10a2 2 0 0 0 2-2v-7"/>`,
	"eyeoff":   `<path d="M3 3l18 18"/><path d="M10.6 5.1A10.6 10.6 0 0 1 12 5c6.5 0 10 7 10 7a17 17 0 0 1-3.2 4.1"/><path d="M6.6 6.6C3.9 8.4 2 12 2 12s3.5 7 10 7c1.9 0 3.6-.6 5-1.5"/>`,
	"check":    `<path d="M5 12l5 5L20 7"/>`,
	"zap":      `<path d="M13 2L4 14h7l-1 8 9-12h-7z"/>`,
	"copy":     `<rect x="9" y="9" width="12" height="12" rx="2"/><path d="M5 15V5a2 2 0 0 1 2-2h10"/>`,
	"download": `<path d="M12 3v12M7 10l5 5 5-5M5 21h14"/>`,
	"arrow":    `<path d="M5 12h14M13 6l6 6-6 6"/>`,
	"menu":     `<path d="M4 7h16M4 12h16M4 17h16"/>`,
	"shield":   `<path d="M12 3l8 3v6c0 5-3.5 8-8 9-4.5-1-8-4-8-9V6z"/><path d="M9 12l2 2 4-4"/>`,
}

// svg is an icon's markup.
func svg(name string) string {
	return `<svg class="icon" viewBox="0 0 24 24" fill="none" stroke="currentColor" stroke-width="2" stroke-linecap="round" stroke-linejoin="round" aria-hidden="true">` + iconPaths[name] + `</svg>`
}

// emptyPage is the logo with nothing on its front page (the 404 page).
const emptyPage template.HTML = `<svg class="empty-page" viewBox="-16 -16 544 544" aria-hidden="true"><path fill="#FEA001" d="M54.3 102.1L234.7 73.5A64.4 64.4 0 0 1 308.3 127L351.9 401.8A64.4 64.4 0 0 1 298.4 475.4L117.9 504A64.4 64.4 0 0 1 44.3 450.5L0.8 175.7A64.4 64.4 0 0 1 54.3 102.1Z"/><path d="M85.3 271.7L202.2 253.1M99.9 363.9L216.8 345.4" fill="none" stroke="#383838" stroke-linecap="round" stroke-width="35.3"/><path class="empty-front" d="M261.1 7.5L415.9 23.8L512 142.5L486.2 388.2A64.4 64.4 0 0 1 415.4 445.4L217.2 424.6A64.4 64.4 0 0 1 160 353.9L190.3 64.8A64.4 64.4 0 0 1 261.1 7.5Z" stroke-width="16" stroke-dasharray="44 36" stroke-linecap="round"/></svg>`

// icon is an icon for the templates.
func icon(name string) template.HTML { return template.HTML(svg(name)) }

// logo is the logo for the templates.
func logo() template.HTML { return template.HTML(logoSVG) }

// hero is the hero's stage for the templates.
func hero() template.HTML { return heroHTML }
