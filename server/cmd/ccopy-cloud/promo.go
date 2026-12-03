package main

import (
	"errors"
	"flag"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"strings"
	"text/tabwriter"
	"time"

	"crosscopypaste/server/internal/db"
)

const promoUsage = `usage, on the server:
  sudo -u ccopy-cloud ccopy-cloud promo new [-percent 100] [-count 1] [-until 2027-01-31] [-note "who it's for"]
  sudo -u ccopy-cloud ccopy-cloud promo list
  sudo -u ccopy-cloud ccopy-cloud promo cancel CODE`

// promo makes, lists and cancels promo codes, until the admin portal does.
// It works on the database directly, next to the running server.
func promo(args []string, getenv func(string) string, out io.Writer) error {
	if len(args) == 0 {
		return errors.New(promoUsage)
	}
	if os.Geteuid() == 0 {
		// Files root makes in the data folder would be out of the server's reach.
		return errors.New("run it as the server's user: sudo -u ccopy-cloud ccopy-cloud promo …")
	}
	path := filepath.Join(or(getenv("CCOPY_DATA_DIR"), "/var/lib/ccopy-cloud"), db.FileName)
	if _, err := os.Stat(path); err != nil {
		return fmt.Errorf("there's no database to work on: %w", err)
	}
	open := func() (*db.DB, error) { return db.Open(path, time.Now) }

	switch args[0] {
	case "new":
		f := flag.NewFlagSet("promo new", flag.ContinueOnError)
		f.SetOutput(io.Discard)
		percent := f.Int("percent", 100, "")
		count := f.Int("count", 1, "")
		until := f.String("until", "", "")
		note := f.String("note", "", "")
		if err := f.Parse(args[1:]); err != nil || f.NArg() > 0 {
			return errors.New(promoUsage)
		}
		if *count < 1 || *count > 1000 {
			return errors.New("-count is 1 to 1000")
		}
		var expires time.Time
		if *until != "" {
			day, err := time.Parse(time.DateOnly, *until)
			if err != nil {
				return errors.New("-until is the last day the code works, like 2027-01-31")
			}
			expires = day.AddDate(0, 0, 1) // to the end of that day, UTC
		}
		d, err := open()
		if err != nil {
			return err
		}
		defer d.Close()
		for range *count {
			p, err := d.AddPromo(*percent, expires, *note)
			if err != nil {
				return err
			}
			fmt.Fprintln(out, p.Code)
		}
		return nil

	case "list":
		if len(args) != 1 {
			return errors.New(promoUsage)
		}
		d, err := open()
		if err != nil {
			return err
		}
		defer d.Close()
		all, err := d.Promos()
		if err != nil {
			return err
		}
		t := tabwriter.NewWriter(out, 0, 4, 2, ' ', 0)
		fmt.Fprintln(t, "CODE\tOFF\tSTATE\tUSED BY\tUSED (UTC)\tLAST DAY\tNOTE")
		for _, p := range all {
			state, by, used, last := "unused", "", "", ""
			if !p.Expires.IsZero() {
				last = p.Expires.AddDate(0, 0, -1).Format(time.DateOnly)
				if !time.Now().Before(p.Expires) {
					state = "expired"
				}
			}
			if !p.Used.IsZero() {
				state, by, used = "used", or(p.Email, "(deleted account)"), p.Used.Format("2006-01-02 15:04")
			}
			fmt.Fprintf(t, "%s\t%d%%\t%s\t%s\t%s\t%s\t%s\n", p.Code, p.Percent, state, by, used, last, strings.Join(strings.Fields(p.Note), " "))
		}
		return t.Flush()

	case "cancel":
		if len(args) != 2 {
			return errors.New(promoUsage)
		}
		d, err := open()
		if err != nil {
			return err
		}
		defer d.Close()
		code := db.CleanPromo(args[1])
		if err := d.RemovePromo(code); errors.Is(err, db.ErrNotFound) {
			return errors.New("there's no unused code like that")
		} else if err != nil {
			return err
		}
		fmt.Fprintln(out, "Cancelled", code)
		return nil
	}
	return errors.New(promoUsage)
}
