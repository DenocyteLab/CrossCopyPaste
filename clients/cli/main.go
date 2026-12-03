// ccopy sends and receives Cross Copy Paste clips from a terminal: Linux,
// macOS, SSH sessions, and Unraid itself. Clips are encrypted here before
// they're sent, and decrypted here when they arrive (docs/protocol.md).
package main

import (
	"bufio"
	"bytes"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"strings"
	"time"
)

// version is set by scripts/bump-version.sh.
var version = "0.2.0"

const usage = `usage: ccopy <command>

  push [text...]   encrypt and send text from stdin, e.g. ` + "`cat file | ccopy push`" + `
                   (arguments work too, but other users can see them in ` + "`ps`" + `)
  pull             print the waiting clip, e.g. ` + "`ccopy pull > file`" + `
  status           show what's waiting and who sent it, without printing it
  clear            delete the clip from the server
  login [email]    sign in to Cross Copy Paste Cloud
  logout           sign out, removing this machine from your devices
  signup           create a Cross Copy Paste Cloud account (in your browser)
  setup [--ca FILE] [--yes]
                   set this machine up with a setup code from a web UI
                   (your own server, or the Cloud's Add device). If it's set up
                   already, it asks before changing that (not with --yes)
  name [new name]  show this device's name, or rename it
  update           update ccopy to the latest release
  version          print the version

Exit codes: 0 ok, 1 error, 3 nothing waiting (pull).
`

// exitNothing: `ccopy pull` found nothing waiting.
const exitNothing = 3

type app struct {
	stdin          *os.File
	lines          *bufio.Reader // piped stdin, read a line at a time
	stdout, stderr io.Writer
	config         string
	// stdinTTY and stderrTTY: talking to a person (then ccopy says what it did).
	stdinTTY, stdoutTTY, stderrTTY bool
	now                            func() time.Time
	// Asks the person a yes-or-no question; nil: on the terminal.
	confirm func(question string) (bool, error)
	// For tests of `ccopy update`: the releases page, the binary it replaces
	// (default: this one) and Unraid's copy on the flash drive.
	releases, self, flashCopy string
}

func main() {
	a := &app{
		stdin: os.Stdin, stdout: os.Stdout, stderr: os.Stderr,
		config:   configPath(),
		stdinTTY: isTerminal(os.Stdin), stdoutTTY: isTerminal(os.Stdout), stderrTTY: isTerminal(os.Stderr),
		now: time.Now,
	}
	os.Exit(a.run(os.Args[1:]))
}

func (a *app) run(args []string) int {
	cmd := ""
	if len(args) > 0 {
		cmd, args = args[0], args[1:]
	}
	var err error
	switch cmd {
	case "push", "send":
		err = a.push(args)
	case "pull", "receive":
		return a.exit(a.pull())
	case "status":
		err = a.status()
	case "clear":
		err = a.clear()
	case "login", "signin":
		err = a.login(args)
	case "logout", "signout":
		err = a.logout()
	case "signup":
		err = a.signup()
	case "setup":
		err = a.setup(args)
	case "name":
		err = a.name(args)
	case "update":
		err = a.update(args)
	case "version", "--version", "-v":
		fmt.Fprintf(a.stdout, "ccopy %s\n", version)
	case "help", "--help", "-h", "":
		fmt.Fprint(a.stdout, usage)
	default:
		fmt.Fprintf(a.stderr, "ccopy: unknown command %q\n\n%s", cmd, usage)
		return 2
	}
	return a.exit(err)
}

var errNothing = errors.New("nothing waiting (no clip, or it expired)")

func (a *app) exit(err error) int {
	switch {
	case err == nil:
		return 0
	case errors.Is(err, errNothing):
		fmt.Fprintf(a.stderr, "ccopy: %v\n", err)
		return exitNothing
	default:
		fmt.Fprintf(a.stderr, "ccopy: %v\n", err)
		return 1
	}
}

// say tells a person what happened; scripts (stderr redirected) don't get it.
func (a *app) say(format string, args ...any) {
	if a.stderrTTY {
		fmt.Fprintf(a.stderr, "ccopy: "+format+"\n", args...)
	}
}

func (a *app) client() (*client, error) {
	c, err := loadConfig(a.config)
	if err != nil {
		return nil, err
	}
	return c.client()
}

func (a *app) push(args []string) error {
	var text string
	switch {
	case len(args) > 0:
		text = strings.Join(args, " ")
	case a.stdinTTY:
		return errors.New("nothing to send: pipe text in, e.g. `cat file | ccopy push`, or give it as arguments")
	default:
		b, err := io.ReadAll(io.LimitReader(a.stdin, maxClip+1))
		if err != nil {
			return err
		}
		if len(b) > maxClip {
			return errors.New("that's more than ccopy sends at once")
		}
		text = string(b)
	}
	if text == "" {
		return errors.New("nothing to send: the text is empty")
	}
	c, err := a.client()
	if err != nil {
		return err
	}
	s, err := c.send(text)
	if err != nil {
		return err
	}
	a.say("sent %s", chars(s.Chars))
	return nil
}

func (a *app) pull() error {
	c, err := a.client()
	if err != nil {
		return err
	}
	text, k, err := c.receive()
	if err != nil {
		return err
	}
	if k == nil {
		return errNothing
	}
	fmt.Fprint(a.stdout, text)
	if a.stdoutTTY && !strings.HasSuffix(text, "\n") {
		fmt.Fprintln(a.stdout)
	}
	return nil
}

func (a *app) status() error {
	c, err := a.client()
	if err != nil {
		return err
	}
	k, err := c.peek()
	if err != nil {
		return err
	}
	if k == nil {
		fmt.Fprintln(a.stdout, "nothing waiting")
		return nil
	}
	fmt.Fprintln(a.stdout, describeClip(k))
	return nil
}

// describeClip: "clip waiting: 87 characters from Windows desktop (Windows app),
// sent 2 min ago, expires in 8 min".
func describeClip(k *clip) string {
	var b strings.Builder
	b.WriteString("clip waiting")
	if k.Chars > 0 {
		b.WriteString(": " + chars(k.Chars))
	}
	if k.From != "" {
		b.WriteString(" from " + k.From)
		if app := appLabel(k.FromApp); app != "" {
			b.WriteString(" (" + app + ")")
		}
	}
	b.WriteString(", sent " + ago(time.Duration(k.Age*float64(time.Second))))
	if k.ExpiresIn > 0 {
		b.WriteString(", expires in " + span(time.Duration(k.ExpiresIn*float64(time.Second))))
	}
	return b.String()
}

func (a *app) clear() error {
	c, err := a.client()
	if err != nil {
		return err
	}
	if err := c.clear(); err != nil {
		return err
	}
	a.say("cleared")
	return nil
}

func (a *app) name(args []string) error {
	c, err := a.client()
	if err != nil {
		return err
	}
	if len(args) == 0 {
		d, err := c.device()
		if err != nil {
			return err
		}
		fmt.Fprintln(a.stdout, d.Name)
		return nil
	}
	d, err := c.rename(strings.Join(args, " "))
	if err != nil {
		return err
	}
	a.say("renamed to %s", d.Name)
	return nil
}

// setup reads a setup code (argument, piped in, or typed hidden), connects
// once with it, and saves the config. Directly on your network, where the
// server uses its own certificate, it offers to trust that certificate after
// you've compared its fingerprint with the server log; --ca FILE gives it.
// A code can be somebody else's, so it asks before leaving another setup.
func (a *app) setup(args []string) error {
	var code, caFile string
	yes := false
	for i := 0; i < len(args); i++ {
		switch {
		case args[i] == "--ca" && i+1 < len(args):
			caFile = args[i+1]
			i++
		case strings.HasPrefix(args[i], "--ca="):
			caFile = strings.TrimPrefix(args[i], "--ca=")
		case args[i] == "--yes" || args[i] == "-y":
			yes = true
		case strings.HasPrefix(args[i], "-"):
			return fmt.Errorf("unknown option %s. Usage: ccopy setup [--ca FILE] [--yes] [code]", args[i])
		default:
			code = args[i]
		}
	}
	if code == "" {
		var err error
		if code, err = a.readCode(); err != nil {
			return err
		}
	}
	sc, err := parseSetupCode(code)
	if err != nil {
		return err
	}
	if !sc.Expires.After(a.now()) {
		return errors.New("this setup code expired. Setup codes work for 10 minutes: add the device again in the web UI for a new one")
	}

	var ca []byte
	if caFile != "" {
		if ca, err = os.ReadFile(caFile); err != nil {
			return fmt.Errorf("can't read %s: %v", caFile, err)
		}
		if _, err := fingerprint(ca); err != nil {
			return fmt.Errorf("%s: %v", caFile, err)
		}
	}
	// On the same server of your own, nothing changes but the keys.
	old, err := loadConfig(a.config)
	asks := err == nil && !yes && (old.URL != sc.URL || sc.URL == cloudAddress)
	if asks && a.confirm == nil {
		tty, err := os.OpenFile("/dev/tty", os.O_RDWR, 0)
		if err != nil {
			return fmt.Errorf("this machine is set up already, on %s. To replace that, run this in a terminal, or add --yes", hostOf(old.URL))
		}
		defer tty.Close()
		a.confirm = func(question string) (bool, error) {
			fmt.Fprint(tty, question)
			answer, err := readLine(tty)
			answer = strings.TrimSpace(answer)
			return strings.EqualFold(answer, "y") || strings.EqualFold(answer, "yes"), err
		}
	}
	me, token, ca, err := a.connect(sc, ca)
	if err != nil {
		return err
	}
	where := hostOf(sc.URL)
	if sc.URL == cloudAddress && me.Email != "" { // another server could claim any
		where = me.Email + " on " + where
	}
	if asks {
		leaves := oldPlace(old)
		if leaves != where {
			ok, err := a.confirm(fmt.Sprintf("This machine joins  %s\n        and leaves  %s\n"+
				"Only continue if you just chose Add device yourself: whoever made this code can read what this machine sends.\n"+
				"Join? [y/N] ", where, leaves))
			if err != nil || !ok {
				if c, err := newClient(sc.URL, token, sc.Key, ca); err == nil {
					c.call("DELETE", "/device", nil) //nolint:errcheck // the owner sees it, and can remove it
				}
				return errors.New("not set up: nothing changed")
			}
		}
	}

	cfg := config{URL: sc.URL, Token: token, Key: b64(sc.Key)}
	if len(ca) > 0 {
		cfg.CA = "ca.crt"
		if err := os.MkdirAll(filepath.Dir(a.config), 0o700); err != nil {
			return err
		}
		if err := os.WriteFile(filepath.Join(filepath.Dir(a.config), "ca.crt"), ca, 0o644); err != nil {
			return err
		}
	}
	if err := cfg.save(a.config); err != nil {
		return fmt.Errorf("couldn't save %s: %v", a.config, err)
	}
	fmt.Fprintf(a.stdout, "Set up as %q: %s. Settings saved in %s.\nTry it: echo hello | ccopy push\n", me.Name, where, a.config)
	return nil
}

func hostOf(url string) string { return strings.TrimPrefix(url, "https://") }

// oldPlace is what this machine is set up with: the Cloud account, if it can
// still be asked for, or the server.
func oldPlace(cfg config) string {
	if cfg.URL == cloudAddress {
		if c, err := cfg.client(); err == nil {
			if me, err := c.device(); err == nil && me.Email != "" {
				return me.Email + " on " + hostOf(cfg.URL)
			}
		}
	}
	return hostOf(cfg.URL)
}

// connect swaps the setup code's token for this device's own, and uses that
// once, which completes its setup on the server (the code then stops working).
func (a *app) connect(sc setupCode, ca []byte) (me device, token string, _ []byte, err error) {
	c, err := newClient(sc.URL, sc.Token, sc.Key, ca)
	if err != nil {
		return device{}, "", nil, err
	}
	_, token, err = c.claim()
	if err == nil {
		c.token = token
		me, err = c.device()
	}
	var untrusted errUntrusted
	switch {
	case err == nil:
		return me, token, ca, nil
	case errors.Is(err, errRemoved):
		return device{}, "", nil, errors.New("the server doesn't know this setup code. It was used already, or it expired: add the device again in the web UI")
	case errors.As(err, &untrusted) && len(ca) == 0 && sc.URL != cloudAddress:
		if sc.CA != nil {
			ca, err = knownServerCA(sc.URL, c.host, sc.CA)
		} else {
			ca, err = a.trustServerCA(sc.URL, c.host)
		}
		if err != nil {
			return device{}, "", nil, err
		}
		return a.connect(sc, ca)
	}
	return device{}, "", nil, err
}

// knownServerCA downloads the server's own CA, and checks that it's the one
// the setup code is about.
func knownServerCA(base, host string, sum []byte) ([]byte, error) {
	ca, err := fetchCA(base)
	if err != nil {
		return nil, fmt.Errorf("%s uses its own certificate, and getting it failed: %v", host, err)
	}
	if got, err := certSum(ca); err != nil || !bytes.Equal(got, sum) {
		return nil, fmt.Errorf("the certificate at %s isn't your server's: something else may be answering there. Nothing was set up", host)
	}
	return ca, nil
}

// trustServerCA downloads the server's own CA and asks the person to check it
// (for a setup code from an older server, which doesn't say which it is).
func (a *app) trustServerCA(base, host string) ([]byte, error) {
	tty, err := os.OpenFile("/dev/tty", os.O_RDWR, 0)
	if err != nil {
		return nil, fmt.Errorf("%s uses its own certificate. Give it with --ca: ccopy setup --ca /path/to/ca.crt (from the server's data folder)", host)
	}
	defer tty.Close()
	ca, err := fetchCA(base)
	if err != nil {
		return nil, fmt.Errorf("%s uses its own certificate, and getting it failed: %v. Give it with --ca", host, err)
	}
	fp, _ := fingerprint(ca)
	fmt.Fprintf(tty, "%s uses its own certificate (you're reaching it directly, not through a tunnel).\n"+
		"Its SHA-256 fingerprint:\n  %s\n"+
		"Check that it matches the fingerprint in the server log. Trust it? [y/N] ", host, fp)
	answer, err := readLine(tty)
	if err != nil || !strings.EqualFold(strings.TrimSpace(answer), "y") && !strings.EqualFold(strings.TrimSpace(answer), "yes") {
		return nil, errors.New("not set up: the certificate wasn't trusted")
	}
	return ca, nil
}

// readCode: piped in, or typed (hidden: it holds the key to your clips).
func (a *app) readCode() (string, error) {
	if !a.stdinTTY {
		b, err := io.ReadAll(io.LimitReader(a.stdin, 16<<10))
		return strings.TrimSpace(string(b)), err
	}
	fmt.Fprint(a.stderr, "In your server's web UI, choose Add device, name this machine, and copy its setup code.\nSetup code (hidden): ")
	code, err := readHidden(a.stdin)
	if err != nil {
		return "", errors.New("no setup code given")
	}
	return strings.TrimSpace(code), nil
}

// chars: "1 character", "1,204 characters".
func chars(n int) string {
	if n == 1 {
		return "1 character"
	}
	return thousands(int64(n)) + " characters"
}

// appLabel: "windows/0.2.0" → "Windows app", as the web UI words it.
func appLabel(app string) string {
	name, _, _ := strings.Cut(app, "/")
	switch name {
	case "":
		return ""
	case "android":
		return "Android app"
	case "ios":
		return "iPhone app"
	case "windows":
		return "Windows app"
	case "ccopy", "linux":
		return "Linux app"
	case "macos":
		return "Mac app"
	}
	return name
}

func ago(d time.Duration) string {
	if d < time.Minute {
		return "just now"
	}
	return span(d) + " ago"
}

// span: "45 s", "8 min", "1 h 20 min".
func span(d time.Duration) string {
	s := int(d.Round(time.Second) / time.Second)
	switch {
	case s < 60:
		return fmt.Sprintf("%d s", s)
	case s < 3600:
		return fmt.Sprintf("%d min", s/60)
	case s%3600/60 == 0:
		return fmt.Sprintf("%d h", s/3600)
	}
	return fmt.Sprintf("%d h %d min", s/3600, s%3600/60)
}
