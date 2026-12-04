package main

import (
	"context"
	"maps"
	"slices"
	"strings"
	"sync/atomic"
	"time"

	"crosscopypaste/server/internal/mail"
	"crosscopypaste/server/internal/settings"
)

// fromSender sends email from the address the settings name now.
type fromSender struct {
	smtp mail.SMTP
	from atomic.Pointer[string]
}

func (f *fromSender) Send(ctx context.Context, m mail.Message) error {
	s := f.smtp
	s.From = *f.from.Load()
	return s.Send(ctx, m)
}

// watcher keeps the settings that can change while the server runs up to
// date: from the database if it has a right value, else the env file, else
// the default (internal/settings).
type watcher struct {
	stored func() (map[string]string, error) // the database's
	getenv func(string) string
	apply  func(settings.Values)
	logf   func(string, ...any)

	last map[string]string // the database's values last time
	said map[string]bool   // problems already logged
}

// check reads the settings again and applies them. A bad value is logged
// once, and skipped.
func (w *watcher) check() {
	stored, err := w.stored()
	if err != nil {
		w.logf("error: reading the settings: %v", err)
		return
	}
	if w.last != nil {
		var changed []string
		for _, k := range slices.Sorted(maps.Keys(stored)) {
			if v, ok := w.last[k]; !ok || v != stored[k] {
				changed = append(changed, k)
			}
		}
		for k := range w.last {
			if _, ok := stored[k]; !ok {
				changed = append(changed, k+" (removed)")
			}
		}
		if len(changed) > 0 {
			w.logf("settings changed: %s", strings.Join(changed, ", "))
		}
	}
	w.last = stored
	v, errs := settings.Resolve(stored, w.getenv)
	said := map[string]bool{}
	for _, e := range errs {
		said[e.Error()] = true
		if !w.said[e.Error()] {
			w.logf("error: %v: until it's fixed, the env file's value (or the default) is used", e)
		}
	}
	w.said = said
	w.apply(v)
}

// run checks every so often until ctx is done.
func (w *watcher) run(ctx context.Context, every time.Duration) {
	t := time.NewTicker(every)
	defer t.Stop()
	for {
		select {
		case <-ctx.Done():
			return
		case <-t.C:
			w.check()
		}
	}
}
