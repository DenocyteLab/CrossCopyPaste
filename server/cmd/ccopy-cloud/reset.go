package main

import (
	"bufio"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"strings"
	"time"

	"crosscopypaste/server/internal/db"
)

const resetUsage = `usage, on the server:
  sudo -u ccopy-cloud ccopy-cloud reset`

// reset deletes everything in the database, after making a copy of it, and
// only if the person types the word. It works next to the running server.
func reset(args []string, getenv func(string) string, in io.Reader, out io.Writer) error {
	if len(args) != 0 {
		return errors.New(resetUsage)
	}
	if os.Geteuid() == 0 {
		// Files root makes in the data folder would be out of the server's reach.
		return errors.New("run it as the server's user: sudo -u ccopy-cloud ccopy-cloud reset")
	}
	dir := or(getenv("CCOPY_DATA_DIR"), "/var/lib/ccopy-cloud")
	path := filepath.Join(dir, db.FileName)
	if _, err := os.Stat(path); err != nil {
		return fmt.Errorf("there's no database to work on: %w", err)
	}
	d, err := db.Open(path, time.Now)
	if err != nil {
		return err
	}
	defer d.Close()
	c, err := d.Count()
	if err != nil {
		return err
	}
	fmt.Fprintf(out, `This deletes everything in %s:
  accounts:    %d
  devices:     %d
  passkeys:    %d
  promo codes: %d
Everyone is signed out, and the plans go back to their defaults.
A backup is made first.

Type "reset" to go on: `, path, c.Accounts, c.Devices, c.Passkeys, c.Promos)
	line, err := bufio.NewReader(in).ReadString('\n')
	if err != nil && !errors.Is(err, io.EOF) {
		return err
	}
	if strings.TrimSpace(line) != "reset" {
		return errors.New("nothing was deleted")
	}
	backup := filepath.Join(dir, "before-reset-"+time.Now().UTC().Format("20060102-150405")+".db")
	if err := d.Backup(backup); err != nil {
		return fmt.Errorf("nothing was deleted, because the backup failed: %w", err)
	}
	if err := d.Reset(); err != nil {
		return err
	}
	fmt.Fprintf(out, `
Done. Everything is deleted. Now restart the server, so the clips it's holding go too:
  sudo systemctl restart ccopy-cloud

The backup is %[1]s
It still has everyone's data. When you don't need it any more:
  sudo rm %[1]s
`, backup)
	return nil
}
