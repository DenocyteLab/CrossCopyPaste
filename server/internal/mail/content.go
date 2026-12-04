package mail

// What each email says, as blocks that make both the HTML and the plain
// text, so the two always have the same words. The wording and looks are
// the approved designs (the design canvas's Emails page).

import (
	"fmt"
	"html"
	"strings"
)

const (
	footer1 = "We only email you about your account: codes you ask for, sign-ins, and changes to its security."
	footer2 = "Cross Copy Paste · end-to-end encrypted clipboard"
)

// block is one part of an email's card.
type block struct {
	kind   string // "p", "code", "button", "callout", "details", "rule"
	text   string // p, callout: may hold one {link} where link goes
	bold   string // callout: its first words, in bold
	muted  bool   // p: grey and smaller
	warn   bool   // callout: red rather than orange
	label  string // button, or the link's words in a p
	url    string // button, or the link in a p
	rows   [][2]string
	digits string // code
}

type content struct {
	subject, preheader, title string
	blocks                    []block
}

// Subject is an email's subject line.
func Subject(m Message) string { return build(m, "").subject }

func build(m Message, site string) content {
	signIn, reset := site+"/login", site+"/reset"
	switch m.Kind {
	case Confirm:
		return content{
			subject:   m.Code + " is your Cross Copy Paste code",
			preheader: "Enter it to finish creating your account. It works for 15 minutes.",
			title:     "Confirm your email",
			blocks: []block{
				{kind: "p", text: "Enter this code where you’re creating your Cross Copy Paste account:"},
				{kind: "code", digits: m.Code},
				{kind: "p", muted: true, text: "It works once, for 15 minutes."},
				{kind: "rule"},
				{kind: "p", muted: true, text: "Didn’t try to create an account? Someone may have typed your address by mistake. You can ignore this email: without the code, no account is made."},
			},
		}
	case Exists:
		return content{
			subject:   "You already have a Cross Copy Paste account",
			preheader: "There was just an attempt to create another one with this address.",
			title:     "You already have an account",
			blocks: []block{
				{kind: "p", text: "There was just an attempt, probably yours, to create a Cross Copy Paste account with this address. You already have one, so nothing new was made."},
				{kind: "button", label: "Sign in", url: signIn},
				{kind: "p", text: "Forgot your password? Choose {link} on the sign-in page.", label: "Forgot password", url: reset},
				{kind: "rule"},
				{kind: "p", muted: true, text: "Wasn’t you? You don’t need to do anything: your account hasn’t changed."},
			},
		}
	case Reset:
		return content{
			subject:   m.Code + " is your Cross Copy Paste reset code",
			preheader: "Enter it to choose a new password. It works for 15 minutes.",
			title:     "Reset your password",
			blocks: []block{
				{kind: "p", text: "Enter this code to choose a new password:"},
				{kind: "code", digits: m.Code},
				{kind: "p", muted: true, text: "It works once, for 15 minutes."},
				{kind: "callout", bold: "Your devices will need to sign in again.", text: "Your clips are end-to-end encrypted with a key only your password opens, so nobody can recover it, not even us. Resetting makes a new key: every device and passkey is signed out. Nothing else is lost."},
				{kind: "rule"},
				{kind: "p", muted: true, text: "Didn’t ask to reset it? Ignore this email: your password stays as it is."},
			},
		}
	case Changed:
		c := content{
			subject:   "Your Cross Copy Paste password was changed",
			preheader: "If this was you, there’s nothing to do.",
			title:     "Your password was changed",
		}
		first := "The password of your Cross Copy Paste account was just changed."
		after := "If this was you, there’s nothing to do. Your devices stay signed in. Other browsers were signed out."
		wasnt := block{kind: "callout", warn: true, bold: "Wasn’t you?", text: "Reset your password now. Resetting signs out every device, including any that someone else added."}
		if m.WasReset {
			c.subject = "Your Cross Copy Paste password was reset"
			c.title = "Your password was reset"
			first = "The password of your Cross Copy Paste account was just reset, with a code sent to this address."
			after = "If this was you, there’s nothing more to do. Every device and passkey was signed out: sign in again on each one."
			wasnt.text = "Then someone can read your email. Secure your email account first, then reset your password again."
		}
		c.blocks = []block{
			{kind: "p", text: first},
			{kind: "details", rows: [][2]string{{"When", m.When.UTC().Format("Monday 2 January 2006, 15:04 UTC")}, {"Where", m.Where}}},
			{kind: "p", text: after},
			wasnt,
			{kind: "button", label: "Reset password", url: reset},
		}
		return c
	case Passkey:
		return content{
			subject:   "A passkey was added to your Cross Copy Paste account",
			preheader: "If this was you, there’s nothing to do.",
			title:     "A passkey was added",
			blocks: []block{
				{kind: "p", text: "A passkey was just added to your Cross Copy Paste account. It can sign in, and unlock your clips."},
				{kind: "details", rows: [][2]string{{"When", m.When.UTC().Format("Monday 2 January 2006, 15:04 UTC")}, {"Passkey", m.Name}, {"Where", m.Where}}},
				{kind: "p", text: "If this was you, there’s nothing to do."},
				{kind: "callout", warn: true, bold: "Wasn’t you?", text: "Reset your password now. Resetting signs out every device and removes every passkey, including this one."},
				{kind: "button", label: "Reset password", url: reset},
			},
		}
	case SignIn:
		app := m.Where
		if app == "a web browser" {
			app = "Web browser"
		}
		return content{
			subject:   "New sign-in: " + m.Name,
			preheader: "If this was you, there’s nothing to do.",
			title:     "New sign-in to your account",
			blocks: []block{
				{kind: "p", text: "There was just a new sign-in to your Cross Copy Paste account."},
				{kind: "details", rows: [][2]string{
					{"When", m.When.UTC().Format("Monday 2 January 2006, 15:04 UTC")},
					{"Device", m.Name},
					{"App", app},
					{"Signed in with", m.How},
				}},
				{kind: "p", text: "If this was you, there’s nothing to do."},
				{kind: "callout", warn: true, bold: "Wasn’t you?", text: "Reset your password now. Resetting signs out every device and browser, and removes every passkey."},
				{kind: "button", label: "Reset password", url: reset},
			},
		}
	case Deleted:
		again := block{kind: "p", text: "Changed your mind? You can create a new account with this address at any time."}
		if m.Barred {
			again = block{kind: "p", text: "This address can’t be used for a new account."}
		}
		return content{
			subject:   "Your Cross Copy Paste account was deleted",
			preheader: "Its devices, passkeys and keys are gone.",
			title:     "Your account was deleted",
			blocks: []block{
				{kind: "p", text: "Your Cross Copy Paste account is gone, with its devices, passkeys and keys. It can’t be recovered, not even by us."},
				again,
				{kind: "rule"},
				{kind: "p", muted: true, text: "Didn’t delete it? Deleting takes your password or one of your passkeys, so someone else may have one. If you use that password anywhere else, change it there."},
			},
		}
	case ConfirmEmail:
		return content{
			subject:   "Confirm your new email address",
			preheader: "Open the link to finish the change.",
			title:     "Confirm your new email address",
			blocks: []block{
				{kind: "p", text: "Your Cross Copy Paste account, " + m.Address + ", is moving to this address. Open the link to confirm. It works once, for 24 hours."},
				{kind: "button", label: "Confirm this address", url: site + "/confirm-email#" + m.Token},
				{kind: "rule"},
				{kind: "p", muted: true, text: "Didn’t ask for this? Ignore this email: nothing changes."},
			},
		}
	case EmailChanged:
		wasnt := block{kind: "callout", warn: true, bold: "Wasn’t you?", text: "Then someone else knew your password."}
		if m.Contact != "" {
			wasnt.text, wasnt.label, wasnt.url = "Write to {link} right away.", m.Contact, "mailto:"+m.Contact
		}
		return content{
			subject:   "Your account’s email changed",
			preheader: "It now uses " + m.Address + ".",
			title:     "Your account’s email changed",
			blocks: []block{
				{kind: "p", text: "Your Cross Copy Paste account no longer uses this address. From now on, it uses:"},
				{kind: "details", rows: [][2]string{{"New email", m.Address}, {"When", m.When.UTC().Format("Monday 2 January 2006, 15:04 UTC")}}},
				wasnt,
			},
		}
	case Barred:
		c := content{
			subject:   "This address can’t be used for Cross Copy Paste",
			preheader: "There was just an attempt to sign up with it.",
			title:     "This address can’t make an account",
			blocks: []block{
				{kind: "p", text: "There was just an attempt to make a Cross Copy Paste account with this address, but it can’t be used for one."},
				{kind: "p", text: "Didn’t try to sign up? You can ignore this email."},
			},
		}
		if m.Contact != "" {
			c.preheader = "Write to us if you think that’s a mistake."
			c.blocks[1] = block{kind: "p", text: "If you think that’s a mistake, write to {link}. Didn’t try to sign up? You can ignore this email.", label: m.Contact, url: "mailto:" + m.Contact}
		}
		return c
	}
	panic(fmt.Sprintf("mail: unknown kind %q", m.Kind))
}

// Text is an email's plain-text version.
func Text(m Message, site string) string {
	c := build(m, site)
	var b strings.Builder
	b.WriteString(c.title + "\n\n")
	for _, bl := range c.blocks {
		switch bl.kind {
		case "p":
			if bl.url != "" {
				b.WriteString(strings.Replace(bl.text, "{link}", bl.label, 1) + "\n" + bl.url + "\n\n")
			} else {
				b.WriteString(bl.text + "\n\n")
			}
		case "code":
			b.WriteString("    " + bl.digits + "\n\n")
		case "button":
			b.WriteString(bl.label + ": " + bl.url + "\n\n")
		case "callout":
			if bl.url != "" {
				b.WriteString(bl.bold + " " + strings.Replace(bl.text, "{link}", bl.label, 1) + "\n" + bl.url + "\n\n")
			} else {
				b.WriteString(bl.bold + " " + bl.text + "\n\n")
			}
		case "details":
			for _, r := range bl.rows {
				b.WriteString(r[0] + ": " + r[1] + "\n")
			}
			b.WriteString("\n")
		case "rule":
			b.WriteString("---\n\n")
		}
	}
	b.WriteString("-- \n" + footer1 + "\n" + footer2 + " · " + site + "\n")
	return b.String()
}

const (
	sans = "-apple-system,BlinkMacSystemFont,'Segoe UI',Roboto,Helvetica,Arial,sans-serif"
	mono = "ui-monospace,'SF Mono',Menlo,Consolas,'Liberation Mono',monospace"
)

// HTML is an email's HTML version: tables and inline styles, as mail apps
// need, with dark colours for mail apps in dark mode. The logo is the
// attachment with Content-ID "logo".
func HTML(m Message, site string) string {
	c := build(m, site)
	e := html.EscapeString
	var b strings.Builder
	for _, bl := range c.blocks {
		switch bl.kind {
		case "p":
			style := "margin:14px 0 0;font-size:16px;line-height:1.55;color:#231E17"
			class := "text"
			if bl.muted {
				style, class = "margin:14px 0 0;font-size:14px;line-height:1.55;color:#6F6556", "muted"
			}
			text := e(bl.text)
			if bl.url != "" {
				text = strings.Replace(text, "{link}", fmt.Sprintf(`<a class="link" href="%s" style="color:#A35C00;text-decoration:underline">%s</a>`, e(bl.url), e(bl.label)), 1)
			}
			fmt.Fprintf(&b, `<p class="%s" style="%s">%s</p>`, class, style, text)
		case "code":
			a, z := bl.digits[:len(bl.digits)/2], bl.digits[len(bl.digits)/2:]
			fmt.Fprintf(&b, `<div class="code" style="margin:20px 0 8px;padding:18px 24px;border-radius:12px;background:#FFF6E0;border:1px solid #F0D9A6;text-align:center;font-family:%s;font-size:38px;font-weight:600;letter-spacing:6px;color:#231E17">%s<span style="display:inline-block;width:18px"></span>%s</div>`, mono, e(a), e(z))
		case "button":
			fmt.Fprintf(&b, `<div style="margin:24px 0 8px"><a href="%s" style="display:inline-block;padding:13px 24px;border-radius:10px;background:#FEA001;color:#231E17;font-weight:600;font-size:16px;text-decoration:none">%s</a></div>`, e(bl.url), e(bl.label))
		case "callout":
			class, bg, border := "callout", "#FFF6E0", "#FEA001"
			if bl.warn {
				class, bg, border = "warn", "#FFF1EC", "#E5533D"
			}
			text := e(bl.text)
			if bl.url != "" {
				text = strings.Replace(text, "{link}", fmt.Sprintf(`<a class="link" href="%s" style="color:#A35C00;text-decoration:underline">%s</a>`, e(bl.url), e(bl.label)), 1)
			}
			fmt.Fprintf(&b, `<div class="%s text" style="margin:20px 0 0;padding:14px 16px;border-radius:10px;background:%s;border-left:3px solid %s;font-size:15px;line-height:1.55;color:#231E17"><b>%s</b> %s</div>`, class, bg, border, e(bl.bold), text)
		case "details":
			b.WriteString(`<table role="presentation" cellpadding="0" cellspacing="0" border="0" style="margin:18px 0 0;font-size:15px;line-height:1.45">`)
			for _, r := range bl.rows {
				fmt.Fprintf(&b, `<tr><td class="muted" style="padding:6px 16px 6px 0;color:#6F6556;white-space:nowrap;vertical-align:top">%s</td><td class="text" style="padding:6px 0;color:#231E17">%s</td></tr>`, e(r[0]), e(r[1]))
			}
			b.WriteString(`</table>`)
		case "rule":
			b.WriteString(`<div class="rule" style="margin:24px 0 0;height:1px;line-height:1px;font-size:1px;background:#F0E0BE">&nbsp;</div>`)
		}
	}
	return fmt.Sprintf(page, e(c.subject), sans, e(c.preheader), sans, e(c.title), b.String(), e(footer1), e(footer2), e(site), e(strings.TrimPrefix(site, "https://")))
}

// page is the frame every email shares. Its arguments: subject, font,
// preheader, font, title, the card's blocks, the footer's two lines, and
// the site (link and words).
const page = `<!doctype html>
<html lang="en">
<head>
<meta charset="utf-8">
<meta name="viewport" content="width=device-width, initial-scale=1">
<meta name="color-scheme" content="light dark">
<meta name="supported-color-schemes" content="light dark">
<title>%s</title>
<style>
body{margin:0;padding:0}
@media (prefers-color-scheme: dark){
.page{background:#0F0D0A !important}
.card{background:#1A1610 !important;border-color:#3A3020 !important}
.text{color:#F8F2E7 !important}
.muted{color:#ADA291 !important}
.code{background:#241D12 !important;border-color:#4A3B22 !important;color:#F8F2E7 !important}
.callout{background:#241D12 !important}
.warn{background:#2A1712 !important;border-left-color:#FF6B5E !important}
.rule{background:#3A3020 !important}
.link{color:#FFC35C !important}
}
@media (max-width:620px){.card{padding:24px !important}}
</style>
</head>
<body class="page" style="margin:0;padding:0;background:#FFFBF3;font-family:%s">
<div style="display:none;max-height:0;overflow:hidden;opacity:0">%s</div>
<table role="presentation" class="page" width="100%%" cellpadding="0" cellspacing="0" border="0" style="background:#FFFBF3">
<tr><td align="center" style="padding:32px 16px 28px">
<table role="presentation" width="600" cellpadding="0" cellspacing="0" border="0" style="width:100%%;max-width:600px;font-family:%s">
<tr><td style="padding:0 4px 18px">
<table role="presentation" cellpadding="0" cellspacing="0" border="0"><tr>
<td style="vertical-align:middle"><img src="cid:logo" width="30" height="30" alt="" style="display:block;border:0"></td>
<td class="text" style="vertical-align:middle;padding-left:10px;font-size:17px;font-weight:600;color:#231E17">Cross Copy Paste</td>
</tr></table>
</td></tr>
<tr><td class="card" style="padding:32px;background:#FFFFFF;border:1px solid #F0E0BE;border-radius:16px">
<h1 class="text" style="margin:0;font-size:24px;line-height:1.25;font-weight:600;color:#231E17">%s</h1>
%s
</td></tr>
<tr><td class="muted" style="padding:18px 8px 0;font-size:12.5px;line-height:1.5;color:#6F6556;text-align:center">%s<br>%s · <a class="link" href="%s" style="color:#A35C00;text-decoration:none">%s</a></td></tr>
</table>
</td></tr>
</table>
</body>
</html>
`
