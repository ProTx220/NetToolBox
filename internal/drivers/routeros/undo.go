package routeros

import (
	"context"
	"crypto/rand"
	"encoding/hex"
	"errors"
	"fmt"
	"log"
	"slices"
	"strings"
	"time"

	"nettoolbox/internal/config"
	"nettoolbox/internal/driver"
	"nettoolbox/internal/drivers/routeros/api"
)

// The automatic undo. RouterOS has a safe mode, but only for a person at its console: the API cannot take
// it. So the router saves a backup and gets a scheduler entry that loads it a few minutes later. Once a
// new connection has shown that the router can still be reached, the entry and the backup are removed.
//
// The backup is saved before the entry is added, so the entry is not in it and does not come back with it.
// Loading a backup restarts the router.

var _ driver.Undoer = (*session)(nil)

const undoPrefix = "nettoolbox-undo"

// Variables, so that tests need not wait for minutes.
var (
	undoAfter    = 3 * time.Minute  // from arming to the return
	undoSettle   = 5 * time.Second  // from the change to the first try: see Keep
	undoPatience = 75 * time.Second // so long Keep tries to connect; a bridge may take 30 s to forward again
	undoMargin   = 15 * time.Second // too close to the return to rely on calling it off
	undoPause    = 3 * time.Second  // between two tries
	undoTidy     = 10 * time.Minute // so long after the return the router is waited for, to remove the backup
)

// harmless are the menus that cannot cut the router off. Users are among them on purpose: with a new
// password the saved login is refused, and that looks like a lockout but is what was asked for. The clock
// too: the entry goes by it, and a jump would set it off.
var harmless = []string{"system", "user", "snmp", "ip/dns", "ip/cloud", "ip/neighbor"}

func (s *session) CanCutOff(paths []string) bool {
	return len(paths) == 0 || slices.ContainsFunc(paths, func(p string) bool {
		p = strings.Trim(p, "/")
		return !slices.ContainsFunc(harmless, func(h string) bool { return p == h || strings.HasPrefix(p, h+"/") })
	})
}

type undo struct {
	s              *session
	file, password string
	entries        []string  // names of the scheduler entries; one, unless Extend was cut short
	due            time.Time // when the router returns, at the earliest
	asked          bool      // to remove the entries: they may be gone because of that
}

func (s *session) ArmUndo(ctx context.Context) (driver.Undo, error) {
	pw := make([]byte, 16)
	rand.Read(pw)
	u := &undo{s: s, file: tempName(undoPrefix), password: hex.EncodeToString(pw)}
	quit := func(err error) (driver.Undo, error) {
		u.clear(context.WithoutCancel(ctx))
		return nil, err
	}
	if _, err := s.run(ctx, "/system/backup/save", "=name="+u.file, "=password="+u.password); err != nil {
		return quit(writeError(err))
	}
	if _, err := s.waitFile(ctx, u.file+".backup"); err != nil {
		return quit(err)
	}
	if err := u.schedule(ctx); err != nil {
		return quit(err)
	}
	return u, nil
}

// schedule adds the entry. It first removes itself: should the backup not load, it is not tried for ever.
func (u *undo) schedule(ctx context.Context) error {
	name := tempName(undoPrefix)
	event := fmt.Sprintf(`/system scheduler remove [find name="%s"]; /system backup load name="%s" password="%s"`, name, u.file, u.password)
	due := time.Now().Add(undoAfter)
	_, err := u.s.run(ctx, "/system/scheduler/add", "=name="+name, "=interval="+fmt.Sprintf("%ds", int(undoAfter.Seconds())),
		"=on-event="+event, "=comment=NetToolBox: takes a change back unless it is confirmed")
	if err != nil {
		u.unschedule(context.WithoutCancel(ctx), name) // it may be there although the answer was lost
		return writeError(err)
	}
	it, err := u.find(ctx, u.s.run, name)
	switch {
	case err != nil:
	case it == nil:
		err = &config.WriteError{Message: "the router did not keep the scheduler entry"}
	case it["policy"] != "":
		// The entry may do what the user may who added it.
		have := strings.Split(it["policy"], ",")
		var lacks []string
		for _, p := range []string{"read", "write", "policy", "reboot", "sensitive"} {
			if !slices.Contains(have, p) {
				lacks = append(lacks, p)
			}
		}
		if len(lacks) > 0 {
			err = &config.WriteError{Message: "the user of this router has no right to " + strings.Join(lacks, ", ")}
		}
	}
	if err != nil {
		u.unschedule(context.WithoutCancel(ctx), name)
		return err
	}
	if u.entries = append(u.entries, name); len(u.entries) == 1 {
		u.due = due
	}
	return nil
}

type runner func(ctx context.Context, cmd string, args ...string) ([]map[string]string, error)

func (u *undo) find(ctx context.Context, run runner, name string) (map[string]string, error) {
	items, err := run(ctx, "/system/scheduler/print", "?name="+name)
	if err != nil || len(items) == 0 {
		return nil, err
	}
	return items[0], nil
}

func (u *undo) remove(ctx context.Context, run runner, name string) error {
	it, err := u.find(ctx, run, name)
	if err != nil || it == nil {
		return err
	}
	_, err = run(ctx, "/system/scheduler/remove", "=.id="+it[".id"])
	return err
}

func (u *undo) unschedule(ctx context.Context, name string) {
	ctx, cancel := context.WithTimeout(ctx, 5*time.Second)
	defer cancel()
	if err := u.remove(ctx, u.s.run, name); err != nil {
		log.Printf("%s: the scheduler entry %s could not be removed: %v", u.s.o.Address, name, err)
	}
}

// clear removes the backup.
func (u *undo) clear(ctx context.Context) { u.s.removeNamed(ctx, u.file+".backup") }

func (u *undo) Extend(ctx context.Context) error {
	if time.Until(u.due) > undoPatience+2*undoMargin {
		return nil
	}
	// A new entry first: at no moment is there none.
	due := time.Now().Add(undoAfter)
	if err := u.schedule(ctx); err != nil {
		return err
	}
	for len(u.entries) > 1 {
		if err := u.remove(ctx, u.s.run, u.entries[0]); err != nil {
			return writeError(err)
		}
		u.entries = u.entries[1:]
	}
	u.due = due
	return nil
}

func (u *undo) Keep(ctx context.Context) error {
	ctx = context.WithoutCancel(ctx) // a page that is closed now must not cost the changes
	// What was changed does not have to be in force yet: on a real router a connection made in the first
	// tenth of a second after the rule that forbids it still got through, and the undo was called off.
	time.Sleep(undoSettle)
	until := time.Now().Add(undoPatience)
	if last := u.due.Add(-undoMargin); last.Before(until) {
		until = last
	}
	var err error
	for first := true; first || time.Now().Add(undoPause).Before(until); first = false {
		if !first {
			time.Sleep(undoPause)
		}
		err = u.confirm(ctx, until)
		if err == nil {
			u.s.dropDead(ctx)
			u.clear(ctx)
			return nil
		}
		if errors.Is(err, errReturned) {
			u.clear(ctx)
			return &driver.UndoneError{}
		}
	}
	go u.tidy()
	return &driver.UndoneError{In: time.Until(u.due), Reason: err}
}

var errReturned = errors.New("the entry is gone")

// confirm removes the entries over a new connection. The one that is open proves nothing: a firewall lets
// established connections through and refuses the next one.
func (u *undo) confirm(ctx context.Context, until time.Time) error {
	left := time.Until(until)
	if left <= 0 {
		return fmt.Errorf("%w: no time left", driver.ErrUnreachable)
	}
	ctx, cancel := context.WithTimeout(ctx, min(left, 10*time.Second))
	defer cancel()
	c, err := api.Dial(ctx, u.s.o)
	if err != nil {
		return u.s.dialError(err)
	}
	defer c.Close()
	for _, name := range u.entries {
		var it map[string]string
		if it, err = u.find(ctx, c.Run, name); err != nil {
			break
		}
		if it == nil {
			if !u.asked { // nobody but the entry itself has removed it
				return errReturned
			}
			continue
		}
		u.asked = true
		if _, err = c.Run(ctx, "/system/scheduler/remove", "=.id="+it[".id"]); err != nil {
			break
		}
	}
	var te *api.Error
	if err != nil && !errors.As(err, &te) {
		return fmt.Errorf("%w: %s", driver.ErrUnreachable, driver.Describe(err))
	}
	return writeError(err)
}

// dropDead gives up the connection of the session when it did not survive the change.
func (s *session) dropDead(ctx context.Context) {
	s.mu.Lock()
	c := s.conn
	s.mu.Unlock()
	if c == nil || c.Err() != nil {
		return
	}
	ctx, cancel := context.WithTimeout(ctx, 5*time.Second)
	defer cancel()
	if _, err := c.Run(ctx, "/system/identity/print"); err != nil {
		c.Close()
	}
}

// tidy waits for the router to be back with its former settings and removes the backup.
func (u *undo) tidy() {
	u.s = &session{o: u.s.o} // the other one may be closed by then
	defer u.s.Close()
	time.Sleep(time.Until(u.due.Add(undoMargin))) // the backup must not go while it is being loaded
	for end := u.due.Add(undoTidy); time.Now().Before(end); time.Sleep(undoPause) {
		ctx, cancel := context.WithTimeout(context.Background(), 15*time.Second)
		it, err := u.find(ctx, u.s.run, u.entries[0])
		if err == nil && it == nil {
			log.Printf("%s: is back with the settings from before the last change", u.s.o.Address)
			u.clear(ctx)
			cancel()
			return
		}
		cancel()
	}
	log.Printf("%s: could not be reached again; it may still have the file %s.backup", u.s.o.Address, u.file)
}
