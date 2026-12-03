package site

// The home page's hero: a large device behind and a phone or tablet in front
// pass a clip, copying on one and pasting on the other, then two others take
// over. Its markup is built here once; site.css animates it (no scripts).
// No pair is Apple-to-Apple: Apple does that already.

import (
	"fmt"
	"html"
	"html/template"
	"strings"
)

type pair struct {
	Back, Front string // device kinds
	Sender      string // "back" or "front"
	Text        string
	Cipher      string // what the encrypted clip looks like in flight
}

var pairs = []pair{
	{"macbook", "android", "front", "Wi-Fi password: orange-river-42", "7f3a·9c21"},
	{"windows", "iphone", "back", "Booking ref K7Q-29XZ · Gate B14", "e08b·41d7"},
	{"terminal", "iphone", "front", "docker compose up -d", "c5e2·0a9f"},
	{"ipad", "android", "back", "Café Lumen, 12 Rue Oberkampf · 7:30 pm", "3b71·d4e6"},
	{"windows", "ipad", "front", "Invoice 2026-114 · due Friday", "a92c·5f18"},
}

var deviceNames = map[string]string{"iphone": "iPhone", "android": "Android", "ipad": "iPad", "macbook": "MacBook", "windows": "Windows PC", "terminal": "Linux terminal"}

// Where the text sits on the 640 × 480 stage, for the clip's arc.
var (
	anchorBack  = [2]int{190, 210}
	anchorFront = map[string][2]int{"phone": {536, 150}, "ipad": {524, 170}}
)

const logoSVG = `<svg class="logo" viewBox="0 0 512 512" aria-hidden="true"><path fill="#FEA001" d="M54.3 102.1L234.7 73.5A64.4 64.4 0 0 1 308.3 127L351.9 401.8A64.4 64.4 0 0 1 298.4 475.4L117.9 504A64.4 64.4 0 0 1 44.3 450.5L0.8 175.7A64.4 64.4 0 0 1 54.3 102.1Z"/><path d="M85.3 271.7L202.2 253.1" fill="none" stroke="#383838" stroke-linecap="round" stroke-width="35.3"/><path d="M99.9 363.9L216.8 345.4" fill="none" stroke="#383838" stroke-linecap="round" stroke-width="35.3"/><path fill="#FEE27B" d="M261.1 7.5L415.9 23.8L512 142.5L486.2 388.2A64.4 64.4 0 0 1 415.4 445.4L217.2 424.6A64.4 64.4 0 0 1 160 353.9L190.3 64.8A64.4 64.4 0 0 1 261.1 7.5Z"/><path fill="#FEA001" d="M415.9 23.8L512 142.5L449.7 135.9A45.3 45.3 0 0 1 409.4 86.1Z"/><path d="M248.1 210.8L427.7 229.6" fill="none" stroke="#383838" stroke-linecap="round" stroke-width="35.3"/><path d="M238.3 303.7L353.9 315.8" fill="none" stroke="#383838" stroke-linecap="round" stroke-width="35.3"/></svg>`

// heroHTML is the hero's stage, built once.
var heroHTML = buildHero()

func buildHero() template.HTML {
	var b strings.Builder
	b.WriteString(`<div class="stage" aria-hidden="true"><div class="glow"></div><div class="glow2"></div>`)
	for i, p := range pairs {
		frontKind := "phone"
		if p.Front == "ipad" {
			frontKind = "ipad"
		}
		backRole, frontRole := "dst", "src"
		src, dst := anchorFront[frontKind], anchorBack
		if p.Sender == "back" {
			backRole, frontRole = "src", "dst"
			src, dst = dst, src
		}
		top := min(src[1], dst[1]) - 150
		path := fmt.Sprintf("M%d %d Q %d %d %d %d", src[0], src[1], (src[0]+dst[0])/2, top, dst[0], dst[1])
		fmt.Fprintf(&b, `<div class="pair p%d">`, i)
		fmt.Fprintf(&b, `<div class="back"><div class="float">%s</div></div>`, backDevice(p.Back, backRole, p.Text))
		fmt.Fprintf(&b, `<div class="front front-%s"><div class="float float2">%s</div></div>`, frontKind, frontDevice(p.Front, frontRole, p.Text))
		fmt.Fprintf(&b, `<svg class="arc" viewBox="0 0 640 480" width="640" height="480"><defs><linearGradient id="trail%d" x1="%d" y1="0" x2="%d" y2="0" gradientUnits="userSpaceOnUse"><stop offset="0" stop-color="#FEA001" stop-opacity="0"/><stop offset="1" stop-color="#FEA001"/></linearGradient></defs><path class="trail" d="%s" pathLength="100" stroke="url(#trail%d)"/></svg>`,
			i, src[0], dst[0], path, i)
		fmt.Fprintf(&b, `<div class="packet path-%s-%s"><span class="packet-lock">%s</span><span class="packet-code">%s…</span></div>`, frontKind, p.Sender, svg("lock"), p.Cipher)
		fmt.Fprintf(&b, `<span class="label label-back">%s</span><span class="label label-%s">%s</span></div>`, deviceNames[p.Back], frontKind, deviceNames[p.Front])
	}
	fmt.Fprintf(&b, `<div class="stage-badge"><span class="badge-lock">%s</span>End-to-end encrypted · only your devices hold the key</div></div>`, svg("lock"))
	return template.HTML(b.String())
}

func backDevice(kind, role, text string) string {
	switch kind {
	case "macbook":
		return `<div class="macbook"><div class="dev macbook-lid"><span class="macbook-notch"></span><div class="screen">` + editorScreen(true, role, text) + `</div></div><div class="macbook-base"></div></div>`
	case "windows":
		return `<div class="monitor"><div class="dev monitor-frame"><div class="screen">` + editorScreen(false, role, text) + `</div></div><div class="monitor-stand"></div><div class="monitor-foot"></div></div>`
	case "terminal":
		return `<div class="dev terminal">` + terminalScreen(role, text) + `</div>`
	}
	return `<div class="dev ipad-land"><div class="screen">` + appScreen(role, text, "dark wide") + `</div></div>`
}

func frontDevice(kind, role, text string) string {
	if kind == "ipad" {
		return `<div class="dev ipad-port"><div class="screen">` + appScreen(role, text, "ipad") + `</div></div>`
	}
	camera := `<span class="island"></span>`
	if kind == "android" {
		camera = `<span class="camera"></span>`
	}
	return `<div class="dev phone ` + kind + `">` + camera + `<div class="screen">` + appScreen(role, text, "handset") + `</div></div>`
}

// appScreen is the Cross Copy Paste app: its clipboard card, Send and Receive.
// Its look is a class name, which mustn't be a device's: .phone sets a size.
func appScreen(role, text, look string) string {
	t := html.EscapeString(text)
	body := `<span class="sel">` + t + `</span>`
	if role == "dst" {
		body = `<span class="placeholder">Nothing waiting</span><div class="reveal">` + t + `</div>`
	}
	tap := `<span class="tap tap-` + role + `"></span>`
	send, recv := "", ""
	if role == "src" {
		send = tap
	} else {
		recv = tap
	}
	banner := `Sent, end-to-end encrypted`
	cls := "copied"
	if role == "dst" {
		banner, cls = "Received and copied", "pasted"
	}
	return `<div class="app ` + look + `"><div class="app-head">` + logoSVG + `<b>Cross Copy Paste</b></div>` +
		`<div class="app-card"><span class="app-card-label">Clipboard</span><div class="app-card-text">` + body + `</div></div>` +
		`<span class="app-btn app-send btn-` + roleIf(role, "src") + `">` + svg("share") + `Send` + send + `</span>` +
		`<span class="app-btn app-recv btn-` + roleIf(role, "dst") + `">` + svg("download") + `Receive` + recv + `</span>` +
		`<div class="app-foot">` + svg("lock") + `Only your devices hold the key</div>` +
		`<div class="banner ` + cls + `"><span class="banner-icon">` + logoSVG + `</span><span class="banner-text"><b>Cross Copy Paste</b><span>` + banner + `</span></span></div></div>`
}

// roleIf names the button's animation when it's the one this screen taps.
func roleIf(role, want string) string {
	if role == want {
		return role
	}
	return "idle"
}

// editorScreen is a dark document on a Mac or a PC: select and send, or
// receive and paste, with the apps' real shortcuts.
func editorScreen(mac bool, role, text string) string {
	t := html.EscapeString(text)
	bar := `<span class="win-controls">— ▢ ✕</span>`
	if mac {
		bar = `<span class="traffic"><i></i><i></i><i></i></span>`
	}
	title := "Trip plan"
	keys := []string{"Ctrl", "Alt", "Shift"}
	if mac {
		keys = []string{"⌃", "⌥", "⌘"}
	}
	var line, label, toast, cls string
	if role == "src" {
		title, line, label, toast, cls = "Trip plan", `<span class="sel">`+t+`</span>`, "Send selection", "Copied · sent, encrypted", "copied"
		keys = append(keys, "C")
	} else {
		title, line, label, toast, cls = "Notes", `<span class="type">`+t+`</span><span class="caret"></span>`, "Receive and paste", "Received · pasted", "pasted"
		keys = append(keys, "V")
	}
	var kb strings.Builder
	for _, k := range keys {
		kb.WriteString("<kbd>" + k + "</kbd>")
	}
	return `<div class="editor"><div class="titlebar` + map[bool]string{true: " mac", false: " win"}[mac] + `">` + bar + `<span class="title">` + title + `</span></div>` +
		`<div class="doc"><div class="lines"><i></i><i></i><i></i></div><div class="doc-text">` + line + `</div></div>` +
		`<div class="keys keys-` + role + `">` + kb.String() + `<span>` + label + `</span></div>` +
		`<span class="toast ` + cls + `">` + svg("check") + toast + `</span></div>`
}

func terminalScreen(role, text string) string {
	t := html.EscapeString(text)
	prompt := `<span class="t-user">ana@server</span>:<span class="t-dir">~</span>$ `
	body := `<div>` + prompt + `echo "<span class="sel">` + t + `</span>" | ccopy send</div><div class="copied-line">✓ Sent, end-to-end encrypted</div>`
	if role == "dst" {
		body = `<div>` + prompt + `<span class="cmd">ccopy receive</span></div><div class="reveal">` + t + `</div><div class="pasted-line">✓ Also on the clipboard</div>`
	}
	return `<div class="term"><div class="term-bar"><i></i><i></i><i></i><span>ana@server — ssh</span></div><div class="term-body"><div class="t-dim">Last login: Tue Dec 1 09:12</div>` + body + `</div></div>`
}
