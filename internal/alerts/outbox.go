package alerts

import (
	"context"
	"log"
	"slices"
	"time"

	"nettoolbox/internal/inventory"
)

const (
	settle  = 10 * time.Second // a message waits until nothing new came for this long,
	atMost  = 40 * time.Second // but not longer than this
	giveUp  = 24 * time.Hour
	sendFor = 40 * time.Second
)

var backoff = []time.Duration{15 * time.Second, 30 * time.Second, time.Minute, 2 * time.Minute, 5 * time.Minute, 10 * time.Minute, 30 * time.Minute}

// delivery is one alert on its way to one channel.
type delivery struct {
	Channel string    `json:"channel"`
	Alert   int64     `json:"alert"`
	Over    bool      `json:"over,omitempty"`
	Born    time.Time `json:"born"`
	Next    time.Time `json:"next,omitzero"` // after a failure: not before
	Tries   int       `json:"tries,omitempty"`
}

// Health is how a channel does.
type Health struct {
	SentAt  time.Time `json:"sentAt,omitzero"`
	Error   string    `json:"error,omitempty"` // of the last try
	ErrorAt time.Time `json:"errorAt,omitzero"`
	Waiting int       `json:"waiting"`
}

// tell puts an alert, or its end, into the outbox of every channel that wants it.
func (s *Service) tell(a *Alert, d inventory.Device, over bool, now time.Time) {
	a.Told = true
	for _, c := range s.channels {
		if c.On && c.wants(a, d) && (!over || c.Recovery) {
			s.outbox = append(s.outbox, &delivery{Channel: c.ID, Alert: a.ID, Over: over, Born: now})
			s.dirty = true
		}
	}
}

// deliver sends what is due, one message at a time for each channel and without waiting for it.
func (s *Service) deliver(ctx context.Context, now time.Time) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if len(s.outbox) == 0 {
		return
	}
	s.outbox = slices.DeleteFunc(s.outbox, func(d *delivery) bool {
		i := slices.IndexFunc(s.channels, func(c Channel) bool { return c.ID == d.Channel })
		drop := i < 0 || !s.channels[i].On || now.Sub(d.Born) > giveUp || s.byID(d.Alert) == nil
		if drop {
			if i >= 0 && now.Sub(d.Born) > giveUp {
				log.Printf("alerts: gave up on a message for %s after a day", s.channels[i].Name)
			}
			s.dirty = true
		}
		return drop
	})
	for _, c := range s.channels {
		if s.busy[c.ID] {
			continue
		}
		var batch []*delivery
		var first, last, next time.Time
		for _, d := range s.outbox {
			if d.Channel != c.ID {
				continue
			}
			batch = append(batch, d)
			if first.IsZero() || d.Born.Before(first) {
				first = d.Born
			}
			if d.Born.After(last) {
				last = d.Born
			}
			if d.Next.After(next) {
				next = d.Next
			}
		}
		if len(batch) == 0 || now.Before(next) || now.Sub(last) < settle && now.Sub(first) < atMost {
			continue
		}
		msg := compose(s.lines(batch), now)
		s.busy[c.ID] = true
		go func() {
			sctx, cancel := context.WithTimeout(ctx, sendFor)
			defer cancel()
			err := s.send(sctx, c, msg)
			s.sent(c, batch, err, ctx.Err() != nil)
		}()
	}
}

// lines of a message: the beginning and the end of the same alert make one.
func (s *Service) lines(batch []*delivery) []line {
	var out []line
	for _, d := range batch {
		a := s.byID(d.Alert)
		if a == nil {
			continue
		}
		i := slices.IndexFunc(out, func(l line) bool { return l.ID == a.ID })
		if i < 0 {
			out = append(out, line{Alert: *a})
			i = len(out) - 1
		}
		if d.Over {
			out[i].over = true
		} else {
			out[i].begun = true
		}
	}
	return out
}

func (s *Service) sent(c Channel, batch []*delivery, err error, stopping bool) {
	s.mu.Lock()
	defer s.mu.Unlock()
	delete(s.busy, c.ID)
	now := time.Now().UTC()
	h := s.health[c.ID]
	if err == nil {
		s.outbox = slices.DeleteFunc(s.outbox, func(d *delivery) bool { return slices.Contains(batch, d) })
		h.SentAt, h.Error = now, ""
	} else if !stopping {
		h.Error, h.ErrorAt = err.Error(), now
		wait := time.Duration(0)
		for _, d := range batch {
			wait = max(wait, backoff[min(d.Tries, len(backoff)-1)])
			d.Tries++
		}
		wait = max(wait, retryAfter(err))
		for _, d := range batch {
			d.Next = now.Add(wait)
		}
		log.Printf("alerts: %s: %v", c.Name, err)
	}
	s.health[c.ID] = h
	s.dirty = true
}

func (s *Service) byID(id int64) *Alert {
	i, ok := slices.BinarySearchFunc(s.alerts, id, func(a *Alert, id int64) int { return int(a.ID - id) })
	if !ok {
		return nil
	}
	return s.alerts[i]
}
