package inventory

import (
	"errors"
	"fmt"
	"maps"
	"math"
	"slices"
	"strconv"
	"strings"
)

// Place is a point on the Earth, in degrees.
type Place struct {
	Lat float64 `json:"lat"`
	Lon float64 `json:"lon"`
}

// String is the form people paste into other maps, and ParsePlace reads back.
func (p Place) String() string {
	f := func(v float64) string { return strconv.FormatFloat(v, 'f', -1, 64) }
	return f(p.Lat) + ", " + f(p.Lon)
}

// ParsePlace reads "50.4501, 30.5234", also with decimal commas ("50,4501; 30,5234"). nil: nothing is written.
func ParsePlace(text string) (*Place, error) {
	text = strings.TrimSpace(strings.ReplaceAll(text, "°", ""))
	if text == "" {
		return nil, nil
	}
	parts := strings.Split(text, ";")
	if len(parts) == 1 {
		if parts = strings.Fields(text); len(parts) == 1 {
			parts = strings.Split(text, ",")
		}
	}
	bad := fmt.Errorf("“%s” is not a place like 50.4501, 30.5234", clip(text, 60))
	if len(parts) != 2 {
		return nil, bad
	}
	var v [2]float64
	for i, p := range parts {
		p = strings.TrimSpace(p)
		if i == 0 {
			p = strings.TrimSpace(strings.TrimSuffix(p, ","))
		}
		if !numberRe.MatchString(p) {
			return nil, bad
		}
		n, err := strconv.ParseFloat(strings.Replace(p, ",", ".", 1), 64)
		if err != nil {
			return nil, bad
		}
		v[i] = math.Round(n*1e6) / 1e6 // a tenth of a metre
	}
	switch p := (Place{v[0], v[1]}); {
	case math.Abs(p.Lat) > 90 && math.Abs(p.Lon) <= 90:
		return nil, errors.New("the latitude comes first, and it is between -90 and 90")
	case math.Abs(p.Lat) > 90:
		return nil, errors.New("the latitude is between -90 and 90")
	case math.Abs(p.Lon) > 180:
		return nil, errors.New("the longitude is between -180 and 180")
	default:
		return &p, nil
	}
}

func clip(s string, n int) string {
	if r := []rune(s); len(r) > n {
		return string(r[:n]) + "…"
	}
	return s
}

// Places says where the sites are. A site nobody belongs to any more is not told of, and its place waits.
func (s *Store) Places() map[string]Place {
	s.mu.RLock()
	defer s.mu.RUnlock()
	out := map[string]Place{}
	for _, d := range s.devices {
		if p, ok := s.places[d.Site]; ok {
			out[d.Site] = p
		}
	}
	return out
}

// PlaceSite puts a site on the map; nil takes it off.
func (s *Store) PlaceSite(site string, p *Place) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	if site == "" || !slices.ContainsFunc(s.devices, func(d Device) bool { return d.Site == site }) {
		return errors.New("there is no such site")
	}
	next := maps.Clone(s.places)
	if next == nil {
		next = map[string]Place{}
	}
	if p == nil {
		delete(next, site)
	} else {
		next[site] = *p
	}
	return s.commitAll(s.devices, s.fields, next)
}

// PlaceDevice gives a device a place of its own; nil: it is where its site is. UpdatedAt stays, as in Label.
func (s *Store) PlaceDevice(id string, p *Place) (Device, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	i := s.index(id)
	if i < 0 {
		return Device{}, ErrNotFound
	}
	next := slices.Clone(s.devices)
	next[i].Place = p
	return next[i], s.commit(next)
}
