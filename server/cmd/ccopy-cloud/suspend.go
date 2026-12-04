package main

import (
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"time"

	"crosscopypaste/server/internal/db"
	"crosscopypaste/server/internal/relay"
)

const suspendUsage = `usage, on the server:
  sudo -u ccopy-cloud ccopy-cloud suspend EMAIL     its devices and browsers stop working
  sudo -u ccopy-cloud ccopy-cloud unsuspend EMAIL   they work again
  sudo -u ccopy-cloud ccopy-cloud bar EMAIL         the address can't sign up
  sudo -u ccopy-cloud ccopy-cloud unbar EMAIL       it can again`

// suspend suspends and unsuspends accounts, and bars and unbars addresses.
// Like promo, it works on the database directly, next to the running server,
// which sees the change at once.
func suspend(cmd string, args []string, getenv func(string) string, out io.Writer) error {
	if len(args) != 1 {
		return errors.New(suspendUsage)
	}
	if os.Geteuid() == 0 {
		// Files root makes in the data folder would be out of the server's reach.
		return fmt.Errorf("run it as the server's user: sudo -u ccopy-cloud ccopy-cloud %s …", cmd)
	}
	email, err := relay.CleanEmail(args[0])
	if err != nil {
		return err
	}
	path := filepath.Join(or(getenv("CCOPY_DATA_DIR"), "/var/lib/ccopy-cloud"), db.FileName)
	if _, err := os.Stat(path); err != nil {
		return fmt.Errorf("there's no database to work on: %w", err)
	}
	d, err := db.Open(path, time.Now)
	if err != nil {
		return err
	}
	defer d.Close()

	switch cmd {
	case "suspend", "unsuspend":
		acct, err := d.AccountByEmail(email)
		if errors.Is(err, db.ErrNotFound) {
			return errors.New("there's no account with that address")
		} else if err != nil {
			return err
		}
		if cmd == "suspend" {
			if err := d.SuspendAccount(acct.ID); err != nil {
				return err
			}
			fmt.Fprintf(out, "Suspended %s. Its devices and browsers stop working now. Its owner can still delete it, and then the address can't sign up again.\n", email)
			return nil
		}
		if err := d.UnsuspendAccount(acct.ID); err != nil {
			return err
		}
		fmt.Fprintf(out, "%s works again.\n", email)
		return nil

	case "bar":
		if err := d.Bar(email); err != nil {
			return err
		}
		fmt.Fprintf(out, "Barred %s: it can't be used to sign up.\n", email)
		if _, err := d.AccountByEmail(email); err == nil {
			fmt.Fprintln(out, "It has an account, which keeps working: suspend it to stop that.")
		}
		return nil

	case "unbar":
		if err := d.Unbar(email); errors.Is(err, db.ErrNotFound) {
			return errors.New("that address isn't barred")
		} else if err != nil {
			return err
		}
		fmt.Fprintf(out, "%s can sign up again.\n", email)
		return nil
	}
	return errors.New(suspendUsage)
}
