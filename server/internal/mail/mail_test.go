package mail

import (
	"bufio"
	"bytes"
	"context"
	"encoding/base64"
	"io"
	"mime"
	"mime/multipart"
	"mime/quotedprintable"
	"net"
	"net/mail"
	"os"
	"strings"
	"testing"
	"time"
)

const (
	testFrom = "Cross Copy Paste <no-reply@crosscopypaste.com>"
	testSite = "https://crosscopypaste.com"
)

var testWhen = time.Date(2026, 12, 1, 14, 32, 0, 0, time.UTC)

func all() []Message {
	return []Message{
		{To: "ana@example.com", Kind: Confirm, Code: "482913"},
		{To: "ana@example.com", Kind: Exists},
		{To: "ana@example.com", Kind: Reset, Code: "193207"},
		{To: "ana@example.com", Kind: Changed, When: testWhen, Where: "Cross Copy Paste for Windows"},
		{To: "ana@example.com", Kind: Changed, When: testWhen, Where: "a web browser", WasReset: true},
		{To: "ana@example.com", Kind: Deleted},
		{To: "ana@example.com", Kind: Passkey, When: testWhen, Where: "a web browser", Name: "iCloud Keychain"},
		{To: "ana@example.com", Kind: SignIn, When: testWhen, Where: "a web browser", Name: "Chrome on Windows", How: "Passkey"},
		{To: "ana@example.com", Kind: SignIn, When: testWhen, Where: "Cross Copy Paste for Android", Name: "Pixel 9", How: "Password"},
		{To: "ana@example.com", Kind: Deleted, Barred: true},
		{To: "ana@example.com", Kind: Barred, Contact: "support@crosscopypaste.com"},
		{To: "ana@example.com", Kind: Barred},
		{To: "ana@example.com", Kind: ConfirmEmail, Address: "ana.old@example.com", Token: "abc123"},
		{To: "ana@example.com", Kind: EmailChanged, Address: "ana.new@example.com", When: testWhen, Contact: "support@crosscopypaste.com"},
		{To: "ana@example.com", Kind: EmailChanged, Address: "ana.new@example.com", When: testWhen},
	}
}

// parsed is an email read back the way a mail app reads it.
type parsed struct {
	header      mail.Header
	subject     string
	text, html  string
	logo        []byte
	logoContent string
}

func parse(t *testing.T, raw []byte) parsed {
	t.Helper()
	msg, err := mail.ReadMessage(bytes.NewReader(raw))
	if err != nil {
		t.Fatal(err)
	}
	var p parsed
	p.header = msg.Header
	p.subject, err = new(mime.WordDecoder).DecodeHeader(msg.Header.Get("Subject"))
	if err != nil {
		t.Fatal(err)
	}
	var walk func(r io.Reader, contentType string)
	walk = func(r io.Reader, contentType string) {
		mt, params, err := mime.ParseMediaType(contentType)
		if err != nil {
			t.Fatal(err)
		}
		mr := multipart.NewReader(r, params["boundary"])
		for {
			part, err := mr.NextRawPart()
			if err == io.EOF {
				return
			}
			if err != nil {
				t.Fatalf("%s: %v", mt, err)
			}
			ct := part.Header.Get("Content-Type")
			var body []byte
			switch part.Header.Get("Content-Transfer-Encoding") {
			case "quoted-printable":
				body, err = io.ReadAll(quotedprintable.NewReader(part))
			case "base64":
				body, err = io.ReadAll(base64.NewDecoder(base64.StdEncoding, part))
			default:
				body, err = io.ReadAll(part)
			}
			if err != nil {
				t.Fatal(err)
			}
			switch {
			case strings.HasPrefix(ct, "multipart/"):
				walk(bytes.NewReader(body), ct)
			case strings.HasPrefix(ct, "text/plain"):
				p.text = strings.ReplaceAll(string(body), "\r\n", "\n")
			case strings.HasPrefix(ct, "text/html"):
				p.html = strings.ReplaceAll(string(body), "\r\n", "\n")
			case ct == "image/png":
				p.logo, p.logoContent = body, part.Header.Get("Content-Id")
			}
		}
	}
	walk(msg.Body, msg.Header.Get("Content-Type"))
	return p
}

func TestEveryEmail(t *testing.T) {
	for _, m := range all() {
		raw, err := Build(m, testFrom, testSite, testWhen)
		if err != nil {
			t.Fatal(err)
		}
		for _, line := range strings.Split(string(raw), "\r\n") {
			if len(line) > 998 {
				t.Fatalf("%s: a line of %d characters (SMTP allows 998)", m.Kind, len(line))
			}
		}
		p := parse(t, raw)
		name := string(m.Kind)
		if p.subject != Subject(m) || p.header.Get("To") != "ana@example.com" || !strings.Contains(p.header.Get("From"), "no-reply@crosscopypaste.com") ||
			p.header.Get("Auto-Submitted") != "auto-generated" || !strings.HasSuffix(p.header.Get("Message-Id"), "@crosscopypaste.com>") {
			t.Fatalf("%s headers: %v (subject %q)", name, p.header, p.subject)
		}
		if !bytes.Equal(p.logo, logoPNG) || p.logoContent != "<logo>" || !strings.Contains(p.html, `src="cid:logo"`) {
			t.Fatalf("%s: the logo isn't attached and used", name)
		}
		// Both versions say the same, with the same links.
		c := build(m, testSite)
		for _, s := range []string{c.title, c.blocks[0].text} {
			if !strings.Contains(p.text, s) {
				t.Errorf("%s: the text version lacks %q", name, s)
			}
		}
		if !strings.Contains(p.html, ">"+c.title+"<") {
			t.Errorf("%s: the HTML lacks its title", name)
		}
		for _, bl := range c.blocks {
			if bl.url != "" && (!strings.Contains(p.text, bl.url) || !strings.Contains(p.html, `href="`+bl.url+`"`)) {
				t.Errorf("%s: the link %s isn't in both versions", name, bl.url)
			}
		}
		if strings.Contains(p.html, "{link}") || strings.Contains(p.text, "{link}") || strings.Contains(p.html, "%!") {
			t.Errorf("%s: a placeholder was left in", name)
		}
		if strings.Contains(p.html, "<img") && strings.Count(p.html, "<img") != 1 {
			t.Errorf("%s: images other than the logo", name)
		}
		if m.Code != "" {
			// In the subject (for autofill) and both versions; in the HTML as
			// two groups that copy as six digits.
			if !strings.HasPrefix(p.subject, m.Code+" ") || !strings.Contains(p.text, "    "+m.Code+"\n") ||
				!strings.Contains(p.html, ">"+m.Code[:3]+`<span style="display:inline-block;width:18px"></span>`+m.Code[3:]+"<") {
				t.Errorf("%s: the code isn't shown right", name)
			}
		}
	}
}

func TestChangedSaysWhenWhereAndWhetherReset(t *testing.T) {
	changed, reset := all()[3], all()[4]
	text := Text(changed, testSite)
	if !strings.Contains(text, "When: Tuesday 1 December 2026, 14:32 UTC") || !strings.Contains(text, "Where: Cross Copy Paste for Windows") ||
		!strings.Contains(text, "Your devices stay signed in.") {
		t.Fatalf("changed: %s", text)
	}
	text = Text(reset, testSite)
	if Subject(reset) != "Your Cross Copy Paste password was reset" || !strings.Contains(text, "Every device and passkey was signed out") ||
		!strings.Contains(text, "Secure your email account first") {
		t.Fatalf("reset: %s", text)
	}
}

func TestPasskeySaysWhichWhenAndWhere(t *testing.T) {
	m := all()[6]
	text := Text(m, testSite)
	if Subject(m) != "A passkey was added to your Cross Copy Paste account" || !strings.Contains(text, "Passkey: iCloud Keychain") ||
		!strings.Contains(text, "When: Tuesday 1 December 2026, 14:32 UTC") || !strings.Contains(text, "removes every passkey, including this one") ||
		!strings.Contains(text, testSite+"/reset") {
		t.Fatalf("passkey: %s", text)
	}
}

func TestSignInSaysWhichWhenAndHow(t *testing.T) {
	m := all()[8]
	text := Text(m, testSite)
	for _, want := range []string{"When: Tuesday 1 December 2026, 14:32 UTC", "Device: Pixel 9", "App: Cross Copy Paste for Android", "Signed in with: Password", testSite + "/reset"} {
		if !strings.Contains(text, want) {
			t.Errorf("no %q in: %s", want, text)
		}
	}
	if Subject(m) != "New sign-in: Pixel 9" || !strings.Contains(Text(all()[7], testSite), "App: Web browser") {
		t.Errorf("%q, %s", Subject(m), Text(all()[7], testSite))
	}
}

func TestNoEmailStartsWithSomeone(t *testing.T) {
	for _, m := range all() {
		c := build(m, testSite)
		for _, s := range []string{c.subject, c.preheader, c.blocks[0].text} {
			if strings.HasPrefix(s, "Someone") {
				t.Errorf("%s: %q", m.Kind, s)
			}
		}
	}
}

func TestHTMLEscapes(t *testing.T) {
	h := HTML(Message{Kind: Changed, When: testWhen, Where: `<script>alert(1)</script>`}, testSite)
	if strings.Contains(h, "<script>") || !strings.Contains(h, "&lt;script&gt;") {
		t.Fatal("Where wasn't escaped")
	}
}

func TestBuildRefusesBadAddresses(t *testing.T) {
	for _, to := range []string{"", "not an address", "ana@example.com\r\nBcc: everyone@example.com", "Ana <ana@example.com>"} {
		if _, err := Build(Message{To: to, Kind: Exists}, testFrom, testSite, testWhen); err == nil {
			t.Errorf("Build took the address %q", to)
		}
	}
}

func TestMaskAddress(t *testing.T) {
	for in, want := range map[string]string{"ana@example.com": "a••@example.com", "a@x.io": "a@x.io", "christopher@x.io": "c•••@x.io", "nope": "•••"} {
		if got := maskAddress(in); got != want {
			t.Errorf("maskAddress(%q) = %q, want %q", in, got, want)
		}
	}
}

// TestSMTP sends through a tiny SMTP server on the loopback interface (the
// only place the sender goes without TLS).
func TestSMTP(t *testing.T) {
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	defer ln.Close()
	got := make(chan []string, 1)
	go func() {
		conn, err := ln.Accept()
		if err != nil {
			return
		}
		defer conn.Close()
		r := bufio.NewReader(conn)
		say := func(s string) { io.WriteString(conn, s+"\r\n") }
		var log []string
		say("220 test ESMTP")
		for {
			line, err := r.ReadString('\n')
			if err != nil {
				return
			}
			line = strings.TrimRight(line, "\r\n")
			log = append(log, line)
			switch {
			case strings.HasPrefix(line, "EHLO"):
				say("250-test")
				say("250 AUTH PLAIN")
			case strings.HasPrefix(line, "AUTH PLAIN"):
				say("235 ok")
			case strings.HasPrefix(line, "MAIL"), strings.HasPrefix(line, "RCPT"):
				say("250 ok")
			case line == "DATA":
				say("354 go on")
				for {
					l, err := r.ReadString('\n')
					if err != nil || l == ".\r\n" {
						break
					}
					log = append(log, strings.TrimRight(l, "\r\n"))
				}
				say("250 queued")
			case line == "QUIT":
				say("221 bye")
				got <- log
				return
			}
		}
	}()
	s := &SMTP{Addr: ln.Addr().String(), Username: "user", Password: "secret", From: testFrom, Site: testSite}
	if err := s.Send(context.Background(), Message{To: "ana@example.com", Kind: Confirm, Code: "482913"}); err != nil {
		t.Fatal(err)
	}
	log := strings.Join(<-got, "\n")
	for _, want := range []string{"EHLO crosscopypaste.com", "AUTH PLAIN " + base64.StdEncoding.EncodeToString([]byte("\x00user\x00secret")),
		"MAIL FROM:<no-reply@crosscopypaste.com>", "RCPT TO:<ana@example.com>", "Subject: 482913 is your Cross Copy Paste code"} {
		if !strings.Contains(log, want) {
			t.Errorf("the server didn't get %q", want)
		}
	}
}

// Writing CCOPY_MAIL_PREVIEW=dir go test -run Preview ./internal/mail saves
// every email's HTML and text, to look at in a browser.
func TestPreview(t *testing.T) {
	dir := os.Getenv("CCOPY_MAIL_PREVIEW")
	if dir == "" {
		t.Skip("set CCOPY_MAIL_PREVIEW to a folder")
	}
	for i, m := range all() {
		name := dir + "/" + string(rune('1'+i)) + "-" + string(m.Kind)
		os.WriteFile(name+".html", []byte(HTML(m, testSite)), 0o644)
		os.WriteFile(name+".txt", []byte(Text(m, testSite)), 0o644)
	}
	os.WriteFile(dir+"/logo.png", logoPNG, 0o644)
}
