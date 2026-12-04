package main

import (
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"text/tabwriter"
	"time"

	"crosscopypaste/server/internal/db"
	"crosscopypaste/server/internal/settings"
)

const settingsUsage = `usage, on the server:
  sudo -u ccopy-cloud ccopy-cloud settings                  list them, with what's set in the database
  sudo -u ccopy-cloud ccopy-cloud settings set NAME VALUE   set one: the server uses it within a minute
  sudo -u ccopy-cloud ccopy-cloud settings unset NAME       back to the env file's value (or the default)`

// settingsCmd lists, sets and unsets the settings kept in the database,
// which win over the env file's (internal/settings). Like promo, it works on
// the database directly, next to the running server.
func settingsCmd(args []string, getenv func(string) string, out io.Writer) error {
	if os.Geteuid() == 0 {
		// Files root makes in the data folder would be out of the server's reach.
		return errors.New("run it as the server's user: sudo -u ccopy-cloud ccopy-cloud settings …")
	}
	path := filepath.Join(or(getenv("CCOPY_DATA_DIR"), "/var/lib/ccopy-cloud"), db.FileName)
	if _, err := os.Stat(path); err != nil {
		return fmt.Errorf("there's no database to work on: %w", err)
	}
	open := func() (*db.DB, error) { return db.Open(path, time.Now) }

	switch {
	case len(args) == 0:
		d, err := open()
		if err != nil {
			return err
		}
		defer d.Close()
		stored, err := d.Settings()
		if err != nil {
			return err
		}
		t := tabwriter.NewWriter(out, 0, 4, 2, ' ', 0)
		fmt.Fprintln(t, "NAME\tIN THE DATABASE\tWHAT IT IS")
		for _, s := range settings.All {
			value, ok := stored[s.Name]
			switch {
			case !ok:
				value = "-"
			case value == "":
				value = `""`
			}
			fmt.Fprintf(t, "%s\t%s\t%s\n", s.Name, value, s.About)
		}
		if err := t.Flush(); err != nil {
			return err
		}
		fmt.Fprintln(out, "\nA value in the database wins over the env file's. Without one (-), the env file's is used, or the default.")
		return nil

	case len(args) == 3 && args[0] == "set":
		if err := settings.Check(args[1], args[2]); err != nil {
			return err
		}
		d, err := open()
		if err != nil {
			return err
		}
		defer d.Close()
		if err := d.SetSetting(args[1], args[2]); err != nil {
			return err
		}
		fmt.Fprintf(out, "Set %s. The server uses it within a minute.\n", args[1])
		return nil

	case len(args) == 2 && args[0] == "unset":
		if _, ok := settings.Find(args[1]); !ok {
			return fmt.Errorf("there's no setting called %s", args[1])
		}
		d, err := open()
		if err != nil {
			return err
		}
		defer d.Close()
		if err := d.UnsetSetting(args[1]); errors.Is(err, db.ErrNotFound) {
			return fmt.Errorf("%s isn't set in the database", args[1])
		} else if err != nil {
			return err
		}
		fmt.Fprintf(out, "Removed %s. Within a minute, the server uses the env file's value (or the default).\n", args[1])
		return nil
	}
	return errors.New(settingsUsage)
}
