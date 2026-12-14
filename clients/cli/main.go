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
	"strconv"
	"strings"
	"time"
	"unicode/utf8"
)

// version is set by scripts/bump-version.sh.
var version = "0.5.10"

const usage = `usage: ccopy <command>

  push [text...]   encrypt and send text from stdin, e.g. ` + "`cat file | ccopy push`" + `
                   (arguments work too, but other users can see them in ` + "`ps`" + `)
  pull             print the waiting clip, e.g. ` + "`ccopy pull > file`" + `
  status           show what's waiting and who sent it, without printing it
  clear            delete the clip from the server
  login [email]    sign in to Cross Copy Paste Cloud
  logout           sign out, removing this machine from your devices
  signup           create a Cross Copy Paste Cloud account (in your browser)
  setup [--yes]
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
	// configErr: where the settings are couldn't be found (configPath).
	configErr error
	// stdinTTY and stderrTTY: talking to a person (then ccopy says what it did).
	stdinTTY, stdoutTTY, stderrTTY bool
	now                            func() time.Time
	// Asks the person a yes-or-no question; nil: on the terminal.
	confirm func(question string) (bool, error)
	// For tests of `ccopy update`: the releases page, the binary it replaces
	// (default: this one), Unraid's copy on the flash drive, and what releases
	// are signed with.
	releases, self, flashCopy string
	releaseKeys               [][]byte
}

func main() {
	path, pathErr := configPath()
	a := &app{
		stdin: os.Stdin, stdout: os.Stdout, stderr: os.Stderr,
		config: path, configErr: pathErr,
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
	switch cmd {
	case "push", "send", "pull", "receive", "status", "clear", "login", "signin", "logout", "signout", "setup", "name":
		// These use the settings, which then have nowhere safe to be.
		if a.configErr != nil {
			return a.exit(a.configErr)
		}
	}
	var err error
	switch cmd {
	case "push", "send":
		err = a.push(args)
	case "pull", "receive":
		err = a.pull()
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
	if err == nil && a.hints(cmd) {
		a.hintUpdate()
	}
	return a.exit(err)
}

// hints says whether a command that went well is followed by the update hint
// (hintUpdate): the ones that reach the server. Not a pull whose clip goes to
// a terminal: under a pty (ssh -t, docker exec -t) stdout and stderr are one
// stream, so a redirect there would catch the hint with the clip.
func (a *app) hints(cmd string) bool {
	switch cmd {
	case "pull", "receive":
		return !a.stdoutTTY
	case "push", "send", "status", "clear", "name":
		return true
	}
	return false
}

// updateHintEvery is how often ccopy, used in a terminal, looks for a newer
// version of itself.
const updateHintEvery = 6 * time.Hour

// hintUpdate says, after a command that went well, when the server knows a
// newer ccopy: "ccopy 0.5.9 is out: run ccopy update". Only to a person (in a
// terminal; scripts never get it), and at most every six hours: when it last
// looked is kept next to the settings, in config-update.
func (a *app) hintUpdate() {
	if !a.stderrTTY || a.config == "" {
		return
	}
	mark := a.config + "-update"
	if b, err := os.ReadFile(mark); err == nil {
		// A time in the future (a clock put right since) counts as due.
		if last, err := strconv.ParseInt(strings.TrimSpace(string(b)), 10, 64); err == nil {
			if age := a.now().Sub(time.Unix(last, 0)); age >= 0 && age < updateHintEvery {
				return
			}
		}
	}
	c, err := a.client()
	if err != nil {
		return
	}
	_ = os.WriteFile(mark, []byte(strconv.FormatInt(a.now().Unix(), 10)+"\n"), 0o600)
	// newer accepts only plain versions, so nothing else from the server is printed.
	if latest := c.newestApps()["cli"]; newer(latest, version) {
		fmt.Fprintf(a.stderr, "ccopy %s is out: run ccopy update\n", latest)
	}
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
	cl, err := c.client()
	if err == nil {
		cl.offlineMark = a.config + "-offline"
	}
	return cl, err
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
	// Every reader refuses a clip that isn't UTF-8: sent, it would replace the
	// waiting clip with one that no device can open.
	if !utf8.ValidString(text) {
		return errors.New("that isn't text: ccopy sends UTF-8 text. Nothing was sent")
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
	k, ok, err := c.receive()
	if errors.Is(err, errDecrypt) {
		c.report("decrypt-failed")
	}
	if err != nil {
		return err
	}
	if !ok {
		return errNothing
	}
	// A clip that couldn't be written all (a full disk) is an error: a script
	// would otherwise go on with what's there.
	if _, err := io.WriteString(a.stdout, k.Text); err != nil {
		return err
	}
	if a.stdoutTTY && !strings.HasSuffix(k.Text, "\n") {
		if _, err := fmt.Fprintln(a.stdout); err != nil {
			return err
		}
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
	o, err := c.open(k)
	if err != nil {
		return err
	}
	fmt.Fprintln(a.stdout, describeClip(o, time.Now(), k.ExpiresIn))
	return nil
}

// describeClip: "clip waiting: 87 characters from Windows desktop (Windows app),
// sent 2 min ago, expires in 8 min".
func describeClip(o opened, now time.Time, expiresIn float64) string {
	var b strings.Builder
	b.WriteString("clip waiting: " + chars(utf8.RuneCountInString(o.Text)))
	if o.From != "" {
		b.WriteString(" from " + o.From)
		if app := appLabel(o.App); app != "" {
			b.WriteString(" (" + app + ")")
		}
	}
	b.WriteString(", sent " + ago(max(0, now.Sub(time.UnixMilli(o.At)))))
	b.WriteString(", expires in " + span(time.Duration(expiresIn*float64(time.Second))))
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
		fmt.Fprintln(a.stdout, printable(d.Name))
		return a.keepName(d.Name)
	}
	d, err := c.rename(strings.Join(args, " "))
	if err != nil {
		return err
	}
	a.say("renamed to %s", printable(d.Name))
	return a.keepName(d.Name)
}

// keepName keeps this device's name, which its clips say they're from.
func (a *app) keepName(name string) error {
	cfg, err := loadConfig(a.config)
	if err != nil || cfg.Name == cleanName(name) {
		return err
	}
	cfg.Name = name
	return cfg.save(a.config)
}

// setup reads a setup code (piped in, or typed hidden: an argument would show in
// `ps`), connects once with it, and saves the config. Directly on your network,
// where the server uses its own certificate, the code says which one that is.
// A code can be somebody else's, so it asks before leaving another setup.
func (a *app) setup(args []string) error {
	yes := false
	for _, arg := range args {
		if arg != "--yes" && arg != "-y" {
			return fmt.Errorf("setup doesn't take %q. Run ccopy setup, and paste the code when it asks", arg)
		}
		yes = true
	}
	code, err := a.readCode()
	if err != nil {
		return err
	}
	sc, err := parseSetupCode(code)
	if err != nil {
		return err
	}
	if !sc.Expires.After(a.now()) {
		return errors.New("this setup code expired. Setup codes work for 10 minutes: add the device again in the web UI for a new one")
	}

	// On the same server of your own, nothing changes but the keys. Another
	// certificate there is asked about once it's known (below): somebody else
	// may be answering at that address.
	old, err := loadConfig(a.config)
	isSetUp := err == nil
	asks := isSetUp && !yes && (old.URL != sc.URL || sc.URL == cloudAddress)
	var tty *os.File
	defer func() {
		if tty != nil {
			tty.Close()
		}
	}()
	askOnTerminal := func() error {
		if a.confirm != nil {
			return nil
		}
		var err error
		if tty, err = os.OpenFile("/dev/tty", os.O_RDWR, 0); err != nil {
			return fmt.Errorf("this machine is set up already, on %s. To replace that, run this in a terminal, or add --yes", hostOf(old.URL))
		}
		a.confirm = func(question string) (bool, error) {
			fmt.Fprint(tty, question)
			answer, err := readLine(tty)
			answer = strings.TrimSpace(answer)
			return strings.EqualFold(answer, "y") || strings.EqualFold(answer, "yes"), err
		}
		return nil
	}
	if asks {
		if err := askOnTerminal(); err != nil {
			return err
		}
	}
	me, token, key, ca, err := a.connect(sc, nil)
	if err != nil {
		return err
	}
	where := hostOf(sc.URL)
	if email := printable(me.Email); sc.URL == cloudAddress && email != "" { // another server could claim any
		where = email + " on " + where
	}
	// The device is on the server now. If the setup goes no further, it leaves
	// again, rather than stay there with a token nobody has.
	undo := func() {
		if c, err := newClient(sc.URL, token, key, ca); err == nil {
			c.leave()
		}
	}
	certChanged := isSetUp && !yes && old.URL == sc.URL && !sameCertificate(old, ca)
	if certChanged && !asks {
		if err := askOnTerminal(); err != nil {
			undo()
			return err
		}
	}
	if asks || certChanged {
		leaves := oldPlace(old)
		if leaves != where || certChanged {
			change := "        and leaves  " + leaves + "\n"
			if certChanged {
				change = "This server's certificate changed. Join only if you set it up again.\n"
			}
			ok, err := a.confirm(fmt.Sprintf("This machine joins  %s\n%s"+
				"Only continue if you just chose Add device yourself: whoever made this code can read what this machine sends.\n"+
				"Join? [y/N] ", where, change))
			if err != nil || !ok {
				undo()
				return errors.New("not set up: nothing changed")
			}
		}
	}

	var leaving *client
	if isSetUp {
		leaving, _ = old.client() // its certificate may be about to be replaced
	}
	cfg := config{URL: sc.URL, Token: token, Key: b64(key), Name: me.Name}
	// The server's own certificate is written aside, and takes the old one's
	// place only once the settings are saved: until then the old setup stays
	// as it was.
	var caAside string
	if len(ca) > 0 {
		cfg.CA = "ca.crt"
		if caAside, err = writeAside(filepath.Dir(a.config), ca); err != nil {
			undo()
			return err
		}
		defer os.Remove(caAside) // if it's still there
	}
	before, readErr := os.ReadFile(a.config) // put back if the certificate can't follow
	if err := cfg.save(a.config); err != nil {
		undo()
		return fmt.Errorf("couldn't save %s: %v", a.config, err)
	}
	if caAside != "" {
		if err := os.Rename(caAside, filepath.Join(filepath.Dir(a.config), "ca.crt")); err != nil {
			undo()
			if readErr == nil {
				os.WriteFile(a.config, before, 0o600)
			} else {
				os.Remove(a.config)
			}
			return fmt.Errorf("couldn't save %s: %v", filepath.Join(filepath.Dir(a.config), "ca.crt"), err)
		}
	}
	if leaving != nil {
		leaving.leave()
	}
	fmt.Fprintf(a.stdout, "Set up as %q: %s. Settings saved in %s.\nTry it: echo hello | ccopy push\n", me.Name, where, a.config)
	return nil
}

// writeAside writes the server's certificate to a new file in dir, and
// returns its name.
func writeAside(dir string, ca []byte) (string, error) {
	if err := os.MkdirAll(dir, 0o700); err != nil {
		return "", err
	}
	f, err := os.CreateTemp(dir, ".ca.crt-*")
	if err != nil {
		return "", err
	}
	_, err = f.Write(ca)
	// Readable by all, as before: it isn't a secret. Best effort: Unraid's
	// flash drive (FAT) keeps its own mode.
	_ = f.Chmod(0o644)
	if cerr := f.Close(); err == nil {
		err = cerr
	}
	if err != nil {
		os.Remove(f.Name())
		return "", err
	}
	return f.Name(), nil
}

func hostOf(url string) string { return strings.TrimPrefix(url, "https://") }

// oldPlace is what this machine is set up with: the Cloud account, if it can
// still be asked for, or the server.
func oldPlace(cfg config) string {
	if cfg.URL == cloudAddress {
		if c, err := cfg.client(); err == nil {
			if me, err := c.device(); err == nil && printable(me.Email) != "" {
				return printable(me.Email) + " on " + hostOf(cfg.URL)
			}
		}
	}
	return hostOf(cfg.URL)
}

// sameCertificate: whether the server's own certificate that a setup code
// brought (ca, none if the system's are used) is the one this machine trusts
// there now. One it can't read counts as another.
func sameCertificate(cfg config, ca []byte) bool {
	if cfg.CA == "" || len(ca) == 0 {
		return cfg.CA == "" && len(ca) == 0
	}
	trusted, err := os.ReadFile(cfg.CA)
	if err != nil {
		return false
	}
	was, err := certSum(trusted)
	if err != nil {
		return false
	}
	now, err := certSum(ca)
	return err == nil && bytes.Equal(was, now)
}

// connect swaps the setup code's token for this device's own and the content
// key, and uses the token once, which completes its setup on the server (the
// code then stops working).
func (a *app) connect(sc setupCode, ca []byte) (me device, token string, key, _ []byte, err error) {
	fail := func(err error) (device, string, []byte, []byte, error) { return device{}, "", nil, nil, err }
	c, err := newClient(sc.URL, sc.Token, nil, ca)
	if err != nil {
		return fail(err)
	}
	_, token, wrapped, err := c.claim(claimKey(a.config))
	if err == nil {
		if key, err = setupKey(sc.Secret, wrapped); err != nil {
			return fail(err)
		}
		c.token = token
		me, err = c.device()
	}
	var untrusted errUntrusted
	switch {
	case err == nil:
		return me, token, key, ca, nil
	case errors.Is(err, errRemoved), errors.Is(err, errSignedOut):
		return fail(errors.New("the server doesn't know this setup code. It was used already, or it expired: add the device again in the web UI"))
	case errors.As(err, &untrusted) && len(ca) == 0 && sc.CA != nil:
		if ca, err = knownServerCA(sc.URL, c.host, sc.CA); err != nil {
			return fail(err)
		}
		return a.connect(sc, ca)
	}
	return fail(err)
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
	case "cli":
		return "Command line"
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
