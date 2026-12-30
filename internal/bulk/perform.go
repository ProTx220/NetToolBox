package bulk

import (
	"context"
	"errors"
	"fmt"
	"strings"
	"time"

	"nettoolbox/internal/driver"
	"nettoolbox/internal/inventory"
	"nettoolbox/internal/model"
	"nettoolbox/internal/terminal"
	"nettoolbox/internal/updates"
)

const (
	rebootLimit   = 10 * time.Minute
	upgradeLimit  = 20 * time.Minute
	downloadLimit = 30 * time.Minute
)

func skipped(text string) result { return result{state: Skipped, text: text} }
func failed(err error) result {
	text := driver.Describe(err)
	if errors.Is(err, context.DeadlineExceeded) {
		text = "The device took too long to answer"
	}
	return result{state: Failed, text: text}
}

// perform does the job on one device. stop ends when the job is stopped, ctx when the app closes.
func (s *Service) perform(ctx, stop context.Context, j *Job, d inventory.Device, say func(string)) result {
	switch s.Monitor.Last(d.ID).State {
	case model.StateOnline:
	case model.StateAuthFailed:
		return skipped("The saved login does not work")
	case model.StateNoController:
		return skipped("Its controller is not answering")
	default:
		return skipped("Not answering")
	}
	sess, err := s.Monitor.Session(d.ID)
	if err != nil {
		return failed(err)
	}
	backup := func() error {
		if !j.BackupFirst || d.Parent != "" { // the settings of these are on their controller
			return nil
		}
		say("Making a backup")
		if err := s.Backup(stop, d.ID); err != nil {
			return fmt.Errorf("nothing was done, because the backup failed: %w", err)
		}
		return nil
	}
	switch j.Kind {
	case Command:
		return s.command(ctx, j, d, sess, backup, say)
	case Reboot:
		rb, ok := sess.(driver.Rebooter)
		if !ok {
			return skipped("Cannot be restarted from here")
		}
		if err := backup(); err != nil {
			return s.broken(stop, err)
		}
		return s.reboot(ctx, d, sess, rb, say)
	case Firmware:
		fw, ok := sess.(driver.Firmware)
		if !ok {
			return skipped("Cannot be updated from here")
		}
		return s.firmware(ctx, stop, j, d, sess, fw, backup, say)
	case Template:
		text, out, skip, err := s.Templates.Apply(ctx, stop, j.Template, j.Rev, d, j.Undo, backup, say)
		switch {
		case err != nil && stop.Err() != nil && errors.Is(err, context.Canceled):
			return s.broken(stop, err)
		case err != nil:
			r := failed(err)
			r.output = out
			return r
		case skip:
			return result{state: Skipped, text: text, output: out}
		}
		return result{state: Done, text: text, output: out}
	}
	return failed(errors.New("unknown kind of job"))
}

// broken: an error, unless it only came from stopping the job.
func (s *Service) broken(stop context.Context, err error) result {
	if stop.Err() != nil {
		return result{state: Left, text: "Stopped before anything was changed"}
	}
	return failed(err)
}

func (s *Service) command(ctx context.Context, j *Job, d inventory.Device, sess driver.Session, backup func() error, say func(string)) result {
	sh, ok := sess.(driver.Shell)
	if !ok {
		return skipped("Takes no commands")
	}
	text, err := expand(s.Store.Filler(), j.Command, d)
	if err != nil {
		return failed(err)
	}
	if err := backup(); err != nil {
		return failed(err)
	}
	var undo driver.Undo
	if j.Undo {
		say("Preparing the undo")
		uctx, cancel := context.WithTimeout(ctx, time.Minute)
		undo, err = driver.Arm(uctx, sess, nil)
		cancel()
		if err != nil {
			return failed(err)
		}
	}
	t := sh.ShellTarget()
	say("Running")
	release := func() {}
	if undo != nil {
		release = driver.Hold(ctx, undo)
	}
	cctx, cancel := context.WithTimeout(ctx, time.Duration(j.Timeout)*time.Second)
	defer cancel()
	out, code, err := terminal.Exec(cctx, s.Keys, terminal.Options{Host: t.Host, Port: t.Port, User: t.User, Password: t.Password}, text)
	release()
	r := result{output: out}
	var changed *terminal.KeyChangedError
	switch {
	case errors.As(err, &changed):
		r.text = "The device's SSH key has changed; open its terminal to look at it"
	case errors.Is(err, context.DeadlineExceeded):
		r.text = fmt.Sprintf("Not finished in %d s; it may still be running on the device", j.Timeout)
	case err != nil:
		r.text = driver.Describe(err)
	case code != 0:
		r.text = fmt.Sprintf("Ended with code %d", code)
	}
	// Some devices tell of a mistake only in words.
	if c, ok := sess.(driver.ShellChecker); ok && (r.text == "" || code != 0) {
		if e := c.ShellError(out); e != "" {
			r.text = e
		}
	}
	if r.state = Done; r.text != "" {
		r.state = Failed
	}
	if undo != nil {
		say("Checking")
		if err := undo.Keep(ctx); err != nil {
			r.state, r.text = Failed, driver.Describe(err)
		}
	}
	return r
}

// unsafe characters would end the string the field stands in, or start a command of their own.
const unsafe = "\"'`$;\\|&<>[]{}()\n\r"

func expand(f inventory.Filler, text string, d inventory.Device) (string, error) {
	return f.Fill(d, text, func(field, value string) error {
		if strings.ContainsAny(value, unsafe) {
			return fmt.Errorf("the %s of the device has characters that are not safe in a command", field)
		}
		return nil
	})
}

func (s *Service) reboot(ctx context.Context, d inventory.Device, sess driver.Session, rb driver.Rebooter, say func(string)) result {
	before := uptime(ctx, sess)
	say("Restarting")
	s.expect(d.ID)
	rctx, cancel := context.WithTimeout(ctx, 30*time.Second)
	defer cancel()
	if err := rb.Reboot(rctx); err != nil {
		return failed(err)
	}
	took, err := s.back(ctx, d.ID, before, rebootLimit)
	if err != nil {
		return failed(err)
	}
	return result{state: Done, text: "Back after " + seconds(took)}
}

// expect tells the alerts that the device goes away now, and whatever is behind it.
func (s *Service) expect(id string) {
	s.Alerts.ExpectRestart(id)
	if s.Tree != nil {
		for _, b := range s.Tree().Behind(id) {
			s.Alerts.ExpectRestart(b)
		}
	}
}

func seconds(d time.Duration) string {
	if d < 2*time.Minute {
		return fmt.Sprintf("%d s", int(d.Seconds()))
	}
	return fmt.Sprintf("%d min", int(d.Minutes()))
}

func uptime(ctx context.Context, sess driver.Session) int64 {
	c, cancel := context.WithTimeout(ctx, 15*time.Second)
	defer cancel()
	h, _ := sess.Health(c)
	return h.UptimeSec
}

// back waits until the device has restarted and answers. before: its uptime until now, 0 when unknown.
func (s *Service) back(ctx context.Context, id string, before int64, limit time.Duration) (time.Duration, error) {
	defer s.Monitor.Watch(id)()
	begun := time.Now()
	away, gone := false, false // at any time; now
	t := time.NewTicker(s.pace)
	defer t.Stop()
	for time.Since(begun) < limit {
		select {
		case <-ctx.Done():
			return 0, ctx.Err()
		case <-t.C:
		}
		sn := s.Monitor.Last(id)
		if !sn.CheckedAt.After(begun) {
			continue
		}
		if sn.State != model.StateOnline || sn.Misses > 0 {
			away, gone = true, true
			continue
		}
		gone = false
		took := time.Since(begun)
		up := int64(-1)
		if sn.Health != nil && sn.Health.UptimeSec > 0 {
			up = sn.Health.UptimeSec
		}
		fresh := up < 0 || up <= int64(took.Seconds())+30 // it cannot have been up longer than since we asked
		if fresh && (away || up >= 0 && before > 0 && up < before) {
			return took, nil
		}
	}
	switch {
	case gone:
		return 0, fmt.Errorf("it has not come back in %d minutes", int(limit.Minutes()))
	case away: // the network, most likely
		return 0, errors.New("it was away for a while and answers again, but has not restarted")
	}
	return 0, errors.New("it took the restart, but has not restarted")
}

func (s *Service) firmware(ctx, stop context.Context, j *Job, d inventory.Device, sess driver.Session, fw driver.Firmware, backup func() error, say func(string)) result {
	say("Asking for updates")
	c, cancel := context.WithTimeout(stop, time.Minute)
	info, err := fw.FirmwareInfo(c, true)
	cancel()
	switch {
	case err != nil:
		return s.broken(stop, err)
	case info.ServerError != "":
		return failed(fmt.Errorf("the update server: %s", info.ServerError))
	case !info.UpdateAvailable:
		return skipped("Up to date (" + info.Installed + ")")
	case updates.Older(info.Latest, info.Installed):
		return skipped(fmt.Sprintf("The server offers %s, which is older than %s", info.Latest, info.Installed))
	}
	if err := backup(); err != nil {
		return s.broken(stop, err)
	}

	say("Downloading " + info.Latest)
	if err := s.download(stop, fw, info.Latest, say); err != nil {
		u, cancel := context.WithTimeout(context.WithoutCancel(stop), 30*time.Second)
		defer cancel()
		fw.FirmwareCancel(u)
		return s.broken(stop, err)
	}
	say("Checking the image")
	c, cancel = context.WithTimeout(stop, 2*time.Minute)
	img, err := fw.FirmwareVerify(c)
	cancel()
	if err == nil && !img.Installable() {
		text := img.Message
		if text == "" {
			text = "it is damaged or for another device"
		}
		err = fmt.Errorf("the device did not take the image: %s", text)
	}
	if err == nil && j.KeepSettings && !img.KeepSettings {
		err = errors.New("this image cannot keep the settings")
	}
	if err == nil {
		err = stop.Err()
	}
	late := err == nil && j.Windowed && !s.Windows.Within(d.Site, s.now())
	if late || err != nil {
		u, cancel := context.WithTimeout(context.WithoutCancel(stop), 30*time.Second)
		defer cancel()
		fw.FirmwareDiscard(u)
		if late {
			return result{state: Waiting, text: "The window ended before the download did; the next one it is"}
		}
		return s.broken(stop, err)
	}

	// From here on there is no way back: stopping the job does not cut it off.
	before := uptime(ctx, sess)
	say("Installing " + info.Latest)
	s.expect(d.ID)
	c, cancel = context.WithTimeout(ctx, 3*time.Minute)
	err = fw.FirmwareUpgrade(c, j.KeepSettings)
	cancel()
	if err != nil {
		return failed(err)
	}
	took, err := s.back(ctx, d.ID, before, upgradeLimit)
	if err != nil {
		return failed(err)
	}
	say("Checking the version")
	var now driver.FirmwareInfo
	for try := 0; ; try++ { // it may answer before everything on it is up
		c, cancel := context.WithTimeout(ctx, 30*time.Second)
		now, err = s.version(c, d.ID)
		cancel()
		if err == nil || try == 5 || ctx.Err() != nil {
			break
		}
		time.Sleep(s.pace)
	}
	switch {
	case err != nil:
		return failed(fmt.Errorf("it is back, but its version cannot be read: %w", err))
	case now.Installed == info.Installed:
		return failed(fmt.Errorf("it is back with the old version %s", info.Installed))
	}
	return result{state: Done, text: fmt.Sprintf("%s → %s in %s", info.Installed, now.Installed, seconds(took))}
}

func (s *Service) version(ctx context.Context, id string) (driver.FirmwareInfo, error) {
	sess, err := s.Monitor.Session(id)
	if err != nil {
		return driver.FirmwareInfo{}, err
	}
	fw, ok := sess.(driver.Firmware)
	if !ok {
		return driver.FirmwareInfo{}, driver.ErrUnsupported
	}
	return fw.FirmwareInfo(ctx, false)
}

func (s *Service) download(ctx context.Context, fw driver.Firmware, version string, say func(string)) error {
	ctx, cancel := context.WithTimeout(ctx, downloadLimit)
	defer cancel()
	if err := fw.FirmwareFetch(ctx); err != nil {
		return err
	}
	idle, misses := 0, 0
	t := time.NewTicker(s.pace)
	defer t.Stop()
	for {
		select {
		case <-ctx.Done():
			if errors.Is(ctx.Err(), context.DeadlineExceeded) {
				return fmt.Errorf("the download took longer than %d minutes", int(downloadLimit.Minutes()))
			}
			return ctx.Err()
		case <-t.C:
		}
		p, err := fw.FirmwareProgress(ctx)
		if err != nil {
			if misses++; misses > 5 {
				return err
			}
			continue
		}
		misses = 0
		switch p.State {
		case "done":
			return nil
		case "failed":
			return fmt.Errorf("the download did not finish: %s", p.Text)
		case "running":
			idle = 0
			say(fmt.Sprintf("Downloading %s, %d%%", version, p.Percent))
		default:
			if idle++; idle > 10 {
				return errors.New("the download has not begun")
			}
		}
	}
}
