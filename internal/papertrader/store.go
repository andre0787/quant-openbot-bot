package papertrader

import (
	"context"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"sort"
	"time"

	"golang.org/x/sys/unix"
)

// LockPortfolio serializes CLI transactions across processes. Readers see
// either the old or new complete snapshot through the atomic rename.
func LockPortfolio(ctx context.Context, path string) (func() error, error) {
	if err := os.MkdirAll(filepath.Dir(path), 0700); err != nil {
		return nil, err
	}
	dir, err := filepath.EvalSymlinks(filepath.Dir(path))
	if err != nil {
		return nil, err
	}
	path = filepath.Join(dir, filepath.Base(path))
	if resolved, err := filepath.EvalSymlinks(path); err == nil {
		path = resolved
	}
	file, err := os.OpenFile(path+".lock", os.O_CREATE|os.O_RDWR, 0600)
	if err != nil {
		return nil, err
	}
	ticker := time.NewTicker(25 * time.Millisecond)
	defer ticker.Stop()
	for {
		err = unix.Flock(int(file.Fd()), unix.LOCK_EX|unix.LOCK_NB)
		if err == nil {
			return file.Close, nil
		}
		if !errors.Is(err, unix.EWOULDBLOCK) {
			return nil, errors.Join(err, file.Close())
		}
		select {
		case <-ctx.Done():
			return nil, errors.Join(ctx.Err(), file.Close())
		case <-ticker.C:
		}
	}
}

func writeState(path string, data []byte, createOnly bool) (err error) {
	if resolved, err := filepath.EvalSymlinks(path); err == nil && !createOnly {
		path = resolved
	}
	dir := filepath.Dir(path)
	if err := os.MkdirAll(dir, 0700); err != nil {
		return err
	}
	file, err := os.CreateTemp(dir, ".portfolio-*")
	if err != nil {
		return err
	}
	name := file.Name()
	defer func() {
		if removeErr := os.Remove(name); removeErr != nil && !os.IsNotExist(removeErr) {
			err = errors.Join(err, removeErr)
		}
	}()
	_, writeErr := file.Write(data)
	if err := errors.Join(writeErr, file.Sync(), file.Close()); err != nil {
		return err
	}
	if createOnly {
		err = os.Link(name, path)
	} else {
		err = os.Rename(name, path)
	}
	if err != nil {
		return err
	}
	parent, err := os.Open(dir)
	if err != nil {
		return err
	}
	return errors.Join(parent.Sync(), parent.Close())
}

func (p *Portfolio) QueueNotifications(notifications []Notification) []Notification {
	if p.Outbox == nil {
		p.Outbox = make(map[string]Notification)
	}
	if p.NotificationIDs == nil {
		p.NotificationIDs = make(map[string]bool)
	}
	var added []Notification
	p.OutboxOrder = p.pendingNotificationIDs()
	for _, n := range notifications {
		switch {
		case n.Type == NotifyDaily:
			n.ID = "daily/" + p.DailyStats.Date
		case n.ID != "":
			// Keep explicit stable ID provided by multi-leg strategies (e.g. StatArb pairs).
		case n.Trade != nil:
			n.ID = string(n.Type) + "/" + n.Trade.ID
		case n.Position != nil:
			n.ID = string(n.Type) + "/" + n.Position.ID
		default:
			continue
		}
		if p.NotificationIDs[n.ID] {
			continue
		}
		if n.Position != nil {
			position := *n.Position
			n.Position = &position
		}
		if n.Trade != nil {
			trade := *n.Trade
			n.Trade = &trade
		}
		p.Outbox[n.ID] = n
		p.OutboxOrder = append(p.OutboxOrder, n.ID)
		p.NotificationIDs[n.ID] = true
		added = append(added, n)
	}
	return added
}

func (p *Portfolio) pendingNotificationIDs() []string {
	missing := make(map[string]bool, len(p.Outbox))
	for id := range p.Outbox {
		missing[id] = true
	}
	var ordered []string
	for _, id := range p.OutboxOrder {
		if missing[id] {
			ordered = append(ordered, id)
			delete(missing, id)
		}
	}
	legacy := make([]string, 0, len(missing))
	for id := range missing {
		legacy = append(legacy, id)
	}
	sort.Strings(legacy)
	return append(legacy, ordered...)
}

func (p *Portfolio) PendingNotifications() []Notification {
	pending := make([]Notification, 0, len(p.Outbox))
	for _, id := range p.pendingNotificationIDs() {
		pending = append(pending, p.Outbox[id])
	}
	return pending
}

func (p *Portfolio) AckNotification(id string) error {
	if !p.NotificationIDs[id] {
		return fmt.Errorf("notificação desconhecida: %s", id)
	}
	delete(p.Outbox, id)
	p.OutboxOrder = p.pendingNotificationIDs()
	return nil
}

func DefaultStatePath() string {
	cwd, err := os.Getwd()
	if err == nil {
		unlazy := filepath.Join(cwd, ".unlazy", "cobertura-2026-11-19", "paper-portfolio.json")
		if _, err := os.Stat(filepath.Dir(unlazy)); err == nil {
			return unlazy
		}
	}
	home, _ := os.UserHomeDir()
	return filepath.Join(home, ".config", "quant", "paper-portfolio.json")
}
