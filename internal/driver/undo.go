package driver

import (
	"context"
	"errors"
	"fmt"
	"time"
)

// Undoer: the device can take changes back by itself. That is for changes which cut it off, when nobody
// can reach it any more to put them right.
type Undoer interface {
	// CanCutOff says whether a change of these settings may make the device unreachable.
	CanCutOff(paths []string) bool
	// ArmUndo makes the device remember its settings as they are, and return to them after a few minutes
	// unless Undo.Keep is called.
	ArmUndo(ctx context.Context) (Undo, error)
}

// Undo is a return to former settings that the device has been told to make.
type Undo interface {
	// Extend is called before each further change: it puts the return off when it has come near.
	Extend(ctx context.Context) error
	// Keep connects to the device anew and calls the return off. When the device cannot be reached the
	// error is an *UndoneError.
	Keep(ctx context.Context) error
}

// UndoneError: the device does not answer after a change, and is about to take it back.
type UndoneError struct {
	In     time.Duration // so long until it does
	Reason error         // nil: it has done so already
}

func (e *UndoneError) Error() string {
	if e.Reason == nil {
		return "the device has gone back to its settings from before the change, before they could be confirmed"
	}
	when := "at any moment"
	if m := int((e.In + 30*time.Second).Minutes()); m > 0 {
		when = fmt.Sprintf("in about %d min", m)
	}
	return fmt.Sprintf("the device could not be reached after the change (%s). It takes the change back by itself %s, and restarts for that",
		Describe(e.Reason), when)
}

func (e *UndoneError) Unwrap() error { return e.Reason }

// ArmError: the device could not be told to take changes back, so nothing was changed.
type ArmError struct{ Reason error }

func (e *ArmError) Error() string {
	return "nothing was changed, because the automatic undo could not be prepared: " + Describe(e.Reason)
}

func (e *ArmError) Unwrap() error { return e.Reason }

// Arm prepares the undo. It gives nil when the device has none or a change of paths cannot cut it off;
// without paths anything may be changed.
func Arm(ctx context.Context, dev any, paths []string) (Undo, error) {
	u, ok := dev.(Undoer)
	if !ok || !u.CanCutOff(paths) {
		return nil, nil
	}
	a, err := u.ArmUndo(ctx)
	if err != nil {
		return nil, &ArmError{err}
	}
	return a, nil
}

// StepLimit is the longest a single change may take with an undo armed. One that cuts the connection may
// never be answered, and time has to be left to connect anew.
const StepLimit = 30 * time.Second

// Hold puts the return off for as long as something goes on that takes its time. stop waits until u may
// be used again.
func Hold(ctx context.Context, u Undo) (stop func()) {
	ctx, cancel := context.WithCancel(ctx)
	done := make(chan struct{})
	go func() {
		defer close(done)
		t := time.NewTicker(10 * time.Second)
		defer t.Stop()
		for {
			select {
			case <-ctx.Done():
				return
			case <-t.C:
				// Once started it is finished: half of it would leave two returns.
				ectx, end := context.WithTimeout(context.WithoutCancel(ctx), StepLimit)
				err := u.Extend(ectx)
				end()
				if err != nil { // cut off, most likely: the device will see to it
					return
				}
			}
		}
	}()
	return func() { cancel(); <-done }
}

// Undone tells whether the device takes the change back.
func Undone(err error) bool {
	var u *UndoneError
	return errors.As(err, &u)
}
