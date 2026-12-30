// Package tiles brings the pictures a map of the land is made of. The browsers ask NetToolBox and never the
// map server itself; what was brought is kept, for as long as that server allows.
//
// OpenStreetMap lets programs use its tiles under rules (operations.osmfoundation.org/policies/tiles): a name of
// their own and somebody to turn to, the caching it asks for, only what somebody looks at right now, and the
// authors named on the map. So there is no loading ahead here, and no map for later.
package tiles

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"net/http"
	"net/url"
	"os"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"sync"
	"time"
	"unicode"

	"nettoolbox/internal/drivers/netx"
	"nettoolbox/internal/safefile"
	"nettoolbox/internal/secrets"
)

const (
	None = ""
	OSM  = "osm"
	Own  = "own" // a map server the administrator names

	osmURL   = "https://tile.openstreetmap.org/{z}/{x}/{y}.png"
	osmBy    = "© OpenStreetMap contributors"
	osmZoom  = 19
	topZoom  = 22
	keepFor  = 7 * 24 * time.Hour // when the server does not say
	maxTile  = 2 << 20
	maxCache = 300 << 20
	atOnce   = 4
)

var (
	ErrNone = errors.New("no such piece of the map")
	ErrAway = errors.New("the map server does not answer")
)

// Settings say where the map comes from.
type Settings struct {
	Source  string `json:"source"`
	URL     string `json:"url,omitempty"` // of an own server, with {z}, {x} and {y}; it may hold a key
	By      string `json:"by,omitempty"`  // the authors, named on the map
	MaxZoom int    `json:"maxZoom,omitempty"`
	Contact string `json:"contact,omitempty"` // whom OpenStreetMap can turn to: it is told with every request
}

func (c Settings) url() string {
	switch c.Source {
	case OSM:
		return osmURL
	case Own:
		return c.URL
	}
	return ""
}

func (c *Settings) check() error {
	line := func(s string) string {
		return strings.TrimSpace(strings.Map(func(r rune) rune {
			if unicode.IsControl(r) {
				return -1
			}
			return r
		}, s))
	}
	c.URL, c.By, c.Contact = line(c.URL), line(c.By), line(c.Contact)
	switch c.Source {
	case None:
	case OSM:
		if len(c.Contact) < 5 || len(c.Contact) > 200 || !strings.ContainsAny(c.Contact, "@.") || strings.ContainsAny(c.Contact, "()") ||
			strings.ContainsFunc(c.Contact, func(r rune) bool { return r > '~' }) {
			return errors.New("OpenStreetMap wants to know whom to turn to: an e-mail address or a web page")
		}
	case Own:
		for _, k := range []string{"{z}", "{x}", "{y}"} {
			if !strings.Contains(c.URL, k) {
				return fmt.Errorf("the address needs %s in it, like https://maps.example.com/{z}/{x}/{y}.png", k)
			}
		}
		u, err := url.Parse(fill(c.URL, 0, 0, 0))
		if err != nil || u.Host == "" || strings.ContainsAny(u.Host, "{}") || u.Scheme != "http" && u.Scheme != "https" {
			return errors.New("the address has to begin with http:// or https://")
		}
		if len(c.URL) > 1000 || len([]rune(c.By)) > 200 {
			return errors.New("that is too long")
		}
		if c.MaxZoom == 0 {
			c.MaxZoom = osmZoom
		}
		if c.MaxZoom < 1 || c.MaxZoom > topZoom {
			return fmt.Errorf("the nearest zoom is between 1 and %d", topZoom)
		}
	default:
		return errors.New("choose where the map comes from")
	}
	return nil
}

func fill(u string, z, x, y int) string {
	return strings.NewReplacer("{z}", strconv.Itoa(z), "{x}", strconv.Itoa(x), "{y}", strconv.Itoa(y)).Replace(u)
}

// Tile is a picture, and until when it may be shown without asking for a new one.
type Tile struct {
	Type  string
	Body  []byte
	Until time.Time
}

type flight struct {
	done chan struct{}
	tile Tile
	err  error
}

type Service struct {
	path, dir string
	box       *secrets.Box
	version   string
	http      *http.Client
	osm       string // the address of OpenStreetMap
	now       func() time.Time
	slots     chan struct{}

	mu      sync.Mutex
	conf    Settings
	flights map[string]*flight
	rest    time.Time // the server is left alone until then
	trouble string    // why the last request brought nothing

	sizeMu sync.Mutex
	size   int64 // of all that is kept; -1: not counted yet
	limit  int64
}

func New(dataDir string, box *secrets.Box, version string) (*Service, error) {
	s := &Service{path: filepath.Join(dataDir, "tiles.json"), dir: filepath.Join(dataDir, "tiles"), box: box, version: version, osm: osmURL,
		now: time.Now, slots: make(chan struct{}, atOnce), flights: map[string]*flight{}, size: -1, limit: maxCache,
		http: &http.Client{Timeout: 20 * time.Second, Transport: &http.Transport{Proxy: http.ProxyFromEnvironment, DialContext: netx.Dialer().DialContext,
			TLSHandshakeTimeout: 10 * time.Second, IdleConnTimeout: time.Minute, MaxIdleConnsPerHost: atOnce, ForceAttemptHTTP2: true}}}
	b, err := os.ReadFile(s.path)
	switch {
	case errors.Is(err, fs.ErrNotExist):
		return s, nil
	case err != nil:
		return nil, err
	}
	if err := json.Unmarshal(b, &s.conf); err != nil {
		return nil, fmt.Errorf("%s: %w", s.path, err)
	}
	if s.conf.URL != "" {
		if s.conf.URL, err = box.Unseal(s.conf.URL, "tiles/url"); err != nil {
			return nil, fmt.Errorf("%s: %w", s.path, err)
		}
	}
	return s, nil
}

// Base is what the page needs to draw the map.
type Base struct {
	Source  string `json:"source"`
	By      string `json:"by,omitempty"`
	MaxZoom int    `json:"maxZoom,omitempty"`
	Key     string `json:"key,omitempty"` // another one when the map comes from somewhere else
}

func (s *Service) Base() Base {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.base()
}

func (s *Service) base() Base {
	b := Base{Source: s.conf.Source}
	switch b.Source {
	case OSM:
		b.By, b.MaxZoom, b.Key = osmBy, osmZoom, keyOf(osmURL)
	case Own:
		b.By, b.MaxZoom, b.Key = s.conf.By, s.conf.MaxZoom, keyOf(s.conf.URL)
	}
	return b
}

func keyOf(u string) string {
	h := sha256.Sum256([]byte(u))
	return hex.EncodeToString(h[:6])
}

// Settings are for the administrator, with why the last request to the map server failed.
func (s *Service) Settings() (Settings, string) {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.conf, s.trouble
}

func (s *Service) Set(c Settings) error {
	if err := c.check(); err != nil {
		return err
	}
	file := c
	if c.URL != "" {
		sealed, err := s.box.Seal(c.URL, "tiles/url")
		if err != nil {
			return err
		}
		file.URL = sealed
	}
	b, err := json.MarshalIndent(file, "", "  ")
	if err != nil {
		return err
	}
	s.mu.Lock()
	if err := write(s.path, b); err != nil {
		s.mu.Unlock()
		return err
	}
	s.conf, s.rest, s.trouble = c, time.Time{}, ""
	key := s.base().Key
	s.mu.Unlock()

	// What another server gave is of no use any more.
	old, _ := os.ReadDir(s.dir)
	for _, e := range old {
		if e.Name() != key {
			os.RemoveAll(filepath.Join(s.dir, e.Name()))
		}
	}
	s.sizeMu.Lock()
	s.size = -1
	s.sizeMu.Unlock()
	return nil
}

func write(path string, b []byte) error {
	f, err := os.CreateTemp(filepath.Dir(path), ".new-*") // two may write the same one
	if err != nil {
		return err
	}
	_, err = f.Write(b)
	if e := f.Close(); err == nil {
		err = e
	}
	if err == nil {
		err = safefile.Rename(f.Name(), path)
	}
	if err != nil {
		os.Remove(f.Name())
	}
	return err
}

// Get is one piece of the map: the kept one while it is good, or a new one.
func (s *Service) Get(ctx context.Context, z, x, y int) (Tile, error) {
	for {
		s.mu.Lock()
		conf, base := s.conf, s.base()
		if base.Source == None || z < 0 || z > base.MaxZoom || x < 0 || y < 0 || x >= 1<<z || y >= 1<<z {
			s.mu.Unlock()
			return Tile{}, ErrNone
		}
		file := filepath.Join(s.dir, base.Key, strconv.Itoa(z), strconv.Itoa(x), strconv.Itoa(y))
		f, flying := s.flights[file]
		if !flying {
			f = &flight{done: make(chan struct{})}
			s.flights[file] = f
		}
		s.mu.Unlock()
		if flying {
			select {
			case <-f.done:
			case <-ctx.Done():
				return Tile{}, ctx.Err()
			}
			if errors.Is(f.err, context.Canceled) { // the one who asked first has left
				continue
			}
			return f.tile, f.err
		}
		f.tile, f.err = s.bring(ctx, conf, file, z, x, y)
		s.mu.Lock()
		delete(s.flights, file)
		s.mu.Unlock()
		close(f.done)
		return f.tile, f.err
	}
}

func (s *Service) bring(ctx context.Context, conf Settings, file string, z, x, y int) (Tile, error) {
	old, have := read(file)
	if have && s.now().Before(old.Until) {
		return old.Tile, nil
	}
	or := func(err error) (Tile, error) { // an old picture is better than none
		if have {
			old.Until = s.now().Add(time.Minute)
			return old.Tile, nil
		}
		return Tile{}, err
	}
	select {
	case s.slots <- struct{}{}:
		defer func() { <-s.slots }()
	case <-ctx.Done():
		return Tile{}, ctx.Err()
	}
	s.mu.Lock()
	resting := s.now().Before(s.rest)
	s.mu.Unlock()
	if resting {
		return or(ErrAway)
	}

	from, agent := conf.url(), "NetToolBox/"+s.version
	if conf.Source == OSM {
		from, agent = s.osm, agent+" (contact: "+conf.Contact+")"
	}
	r, err := http.NewRequestWithContext(ctx, http.MethodGet, fill(from, z, x, y), nil)
	if err != nil {
		return or(ErrAway)
	}
	r.Header.Set("User-Agent", agent)
	r.Header.Set("Accept", "image/*")
	if have && old.ETag != "" {
		r.Header.Set("If-None-Match", old.ETag)
	}
	if have && old.Modified != "" {
		r.Header.Set("If-Modified-Since", old.Modified)
	}
	res, err := s.http.Do(r)
	if err != nil {
		if ctx.Err() != nil {
			return Tile{}, ctx.Err()
		}
		var ue *url.Error // it tells the whole address, with the key in it
		if errors.As(err, &ue) {
			err = ue.Err
		}
		s.failed(15*time.Second, netx.Short(err))
		return or(ErrAway)
	}
	defer res.Body.Close()
	now := s.now()
	switch {
	case res.StatusCode == http.StatusNotModified && have:
		old.Until = until(res.Header, now)
		s.keep(file, old)
		s.worked()
		return old.Tile, nil
	case res.StatusCode == http.StatusNotFound || res.StatusCode == http.StatusNoContent: // an own server may have only a part of the world
		return Tile{}, ErrNone
	case res.StatusCode == http.StatusTooManyRequests || res.StatusCode == http.StatusForbidden || res.StatusCode >= 500:
		wait := time.Minute
		if n, err := strconv.Atoi(res.Header.Get("Retry-After")); err == nil && n > 0 {
			wait = min(time.Duration(n)*time.Second, time.Hour)
		}
		s.failed(wait, "it answered "+res.Status)
		return or(ErrAway)
	case res.StatusCode != http.StatusOK:
		s.failed(0, "it answered "+res.Status)
		return or(ErrAway)
	}
	body, err := io.ReadAll(io.LimitReader(res.Body, maxTile+1))
	if err != nil {
		if ctx.Err() != nil {
			return Tile{}, ctx.Err()
		}
		s.failed(0, "the answer broke off")
		return or(ErrAway)
	}
	kind := http.DetectContentType(body)
	if len(body) > maxTile || !slices.Contains([]string{"image/png", "image/jpeg", "image/webp", "image/gif"}, kind) {
		s.failed(0, "it sent something that is not a picture")
		return or(ErrAway)
	}
	k := kept{Tile: Tile{Type: kind, Body: body, Until: until(res.Header, now)}, ETag: res.Header.Get("Etag"), Modified: res.Header.Get("Last-Modified")}
	s.keep(file, k)
	s.worked()
	return k.Tile, nil
}

func (s *Service) failed(wait time.Duration, why string) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.trouble = why
	if t := s.now().Add(wait); wait > 0 && t.After(s.rest) {
		s.rest = t
	}
}

func (s *Service) worked() {
	s.mu.Lock()
	s.trouble = ""
	s.mu.Unlock()
}

// until: how long the server lets us keep it.
func until(h http.Header, now time.Time) time.Time {
	said := false
	for _, p := range strings.Split(strings.ToLower(strings.Join(h.Values("Cache-Control"), ",")), ",") {
		k, v, _ := strings.Cut(strings.TrimSpace(p), "=")
		switch k {
		case "no-store", "no-cache":
			return now
		case "max-age":
			if n, err := strconv.ParseInt(strings.Trim(v, `"`), 10, 64); err == nil && n >= 0 {
				age, _ := strconv.ParseInt(h.Get("Age"), 10, 64)
				return now.Add(time.Duration(min(max(n-max(age, 0), 0), 365*24*3600)) * time.Second)
			}
			said = true
		}
	}
	if t, err := http.ParseTime(h.Get("Expires")); err == nil {
		return t
	}
	if said {
		return now
	}
	return now.Add(keepFor)
}

// --- What is kept: a line that tells about the picture, and the picture ---

type kept struct {
	Tile
	ETag, Modified string
}

type headLine struct {
	Type     string    `json:"type"`
	Until    time.Time `json:"until"`
	ETag     string    `json:"etag,omitempty"`
	Modified string    `json:"modified,omitempty"`
}

func read(file string) (kept, bool) {
	b, err := os.ReadFile(file)
	if err != nil {
		return kept{}, false
	}
	line, body, ok := bytes.Cut(b, []byte("\n"))
	var h headLine
	if !ok || json.Unmarshal(line, &h) != nil || len(body) == 0 {
		return kept{}, false
	}
	return kept{Tile{h.Type, body, h.Until}, h.ETag, h.Modified}, true
}

// keep: a full disk is no reason not to show the map.
func (s *Service) keep(file string, k kept) {
	head, err := json.Marshal(headLine{k.Type, k.Until.UTC(), k.ETag, k.Modified})
	if err != nil || os.MkdirAll(filepath.Dir(file), 0o700) != nil {
		return
	}
	var was int64
	if i, err := os.Stat(file); err == nil {
		was = i.Size()
	}
	b := append(append(head, '\n'), k.Body...)
	if write(file, b) != nil {
		return
	}
	s.sizeMu.Lock()
	defer s.sizeMu.Unlock()
	if s.size < 0 {
		s.size = 0
		for _, f := range s.files() {
			s.size += f.size
		}
	} else {
		s.size += int64(len(b)) - was
	}
	if s.size > s.limit {
		s.clear()
	}
}

type onDisk struct {
	path string
	size int64
	at   time.Time
}

func (s *Service) files() (out []onDisk) {
	filepath.WalkDir(s.dir, func(p string, e fs.DirEntry, err error) error {
		if err != nil || e.IsDir() {
			return nil
		}
		if i, err := e.Info(); err == nil {
			out = append(out, onDisk{p, i.Size(), i.ModTime()})
		}
		return nil
	})
	return out
}

// clear makes room: what was brought longest ago goes, until a fifth is free.
func (s *Service) clear() {
	l := s.files()
	slices.SortFunc(l, func(a, b onDisk) int { return a.at.Compare(b.at) })
	s.size = 0
	for _, f := range l {
		s.size += f.size
	}
	for _, f := range l {
		if s.size <= s.limit/5*4 {
			break
		}
		if os.Remove(f.path) == nil {
			s.size -= f.size
		}
	}
}
