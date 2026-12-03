package site

// The Credits page: everyone whose work is in Cross Copy Paste. What's listed
// is what ships; the license texts, with the libraries those libraries use,
// are in static/licenses.txt (made by scripts/licenses.py).

// CreditGroup is a part of the page.
type CreditGroup struct {
	ID, Title string
	Note      string // instead of, or above, the list
	Credits   []Credit
}

// Credit is one thing used.
type Credit struct {
	Name, URL string
	// By is who made it, and what it's for when the name doesn't say.
	By      string
	License string
}

const (
	mit       = "MIT"
	apache    = "Apache 2.0"
	mitApache = "MIT or Apache 2.0"
	bsd3      = "BSD 3-Clause"
	ofl       = "SIL Open Font License 1.1"
)

var goLanguage = Credit{"Go", "https://go.dev", "The Go Authors: the language, and its crypto, net, sys and text libraries", bsd3}

// Credits is the page.
var Credits = []CreditGroup{
	{ID: "icons", Title: "Icons", Credits: []Credit{
		{"Material Symbols", "https://fonts.google.com/icons", "Google: icons in the Android app", apache},
	}},
	{ID: "fonts", Title: "Fonts", Credits: []Credit{
		{"Inter", "https://github.com/rsms/inter", "The Inter Project Authors", ofl},
		{"Space Grotesk", "https://github.com/floriankarsten/space-grotesk", "The Space Grotesk Project Authors", ofl},
		{"JetBrains Mono", "https://github.com/JetBrains/JetBrainsMono", "The JetBrains Mono Project Authors", ofl},
	}},
	{ID: "web", Title: "Website, web app and service", Credits: []Credit{
		goLanguage,
		{"SQLite for Go", "https://modernc.org/sqlite", "The SQLite, Libc, Memory and Mathutil Authors", bsd3},
		{"goldmark", "https://github.com/yuin/goldmark", "Yusuke Inuzuka", mit},
		{"go-humanize", "https://github.com/dustin/go-humanize", "Dustin Sallings", mit},
		{"uuid", "https://github.com/google/uuid", "Google", bsd3},
		{"bigfft", "https://github.com/remyoudompheng/bigfft", "The Go Authors", bsd3},
		{"Angular", "https://angular.dev", "Google: Angular and its CDK", mit},
		{"RxJS", "https://rxjs.dev", "Google, Netflix, Microsoft and contributors", apache},
		{"tslib", "https://github.com/microsoft/tslib", "Microsoft", "0BSD"},
		{"hash-wasm", "https://github.com/Daninet/hash-wasm", "Dani Biró", mit},
		{"qr", "https://github.com/paulmillr/qr", "Paul Miller", mitApache},
		{"Passkey provider names", "https://github.com/passkeydeveloper/passkey-authenticator-aaguids", "The passkey developer community", "Community list"},
	}},
	{ID: "windows", Title: "Windows", Note: "The Windows program as a whole is under the GPL 3.0, because of Slint. Its source code is ours, and MIT too.", Credits: []Credit{
		{"Slint", "https://slint.dev", "SixtyFPS GmbH: the app’s window", "GPL 3.0"},
		{"ureq", "https://github.com/algesten/ureq", "Martin Algesten", mitApache},
		{"rustls", "https://github.com/rustls/rustls", "The rustls contributors", "Apache 2.0, ISC or MIT"},
		{"ring", "https://github.com/briansmith/ring", "Brian Smith and contributors", "Apache 2.0 and ISC"},
		{"Serde", "https://serde.rs", "Erick Tryzelaar and David Tolnay", mitApache},
		{"Rust for Windows", "https://github.com/microsoft/windows-rs", "Microsoft", mitApache},
		{"raw-window-handle", "https://github.com/rust-windowing/raw-window-handle", "The rust-windowing contributors", "MIT, Apache 2.0 or Zlib"},
		{"NSIS", "https://nsis.sourceforge.io", "The NSIS contributors: the installer", "zlib/libpng"},
	}},
	{ID: "android", Title: "Android", Credits: []Credit{
		{"Bouncy Castle", "https://www.bouncycastle.org", "The Legion of the Bouncy Castle", mit},
		{"Kotlin", "https://kotlinlang.org", "JetBrains and contributors", apache},
	}},
	{ID: "apple", Title: "iPhone, iPad and Mac", Note: "Only Apple’s own frameworks."},
	{ID: "linux", Title: "Linux and the terminal", Credits: []Credit{goLanguage}},
}
