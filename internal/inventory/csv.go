package inventory

import (
	"encoding/csv"
	"errors"
	"fmt"
	"io"
	"net"
	"slices"
	"strconv"
	"strings"

	"nettoolbox/internal/driver"
)

// Import of a device list from a table (CSV as Excel, LibreOffice or our own export write it).
// The first line names the columns; columns we do not know are ignored, so an exported inventory with
// models and serial numbers can be edited and read back.

const maxRows = 5000

// ImportRow says what a line of the file does.
type ImportRow struct {
	Line   int    `json:"line"`
	Name   string `json:"name,omitempty"`
	Host   string `json:"host,omitempty"`
	Driver string `json:"driver,omitempty"`
	Site   string `json:"site,omitempty"`
	Action string `json:"action"` // add, update, skip (in the list already), error
	Error  string `json:"error,omitempty"`
	ID     string `json:"id,omitempty"`
}

type ImportResult struct {
	Rows    []ImportRow `json:"rows"`
	Ignored []string    `json:"ignored"` // columns that are not used
}

type ImportOptions struct {
	Driver string // for lines that do not say
	Update bool   // change devices that are in the list already; otherwise they are left alone
	DryRun bool
}

var columnNames = map[string]string{
	"name": "name", "device": "name",
	"address": "host", "host": "host", "ip": "host", "ip address": "host",
	"type": "driver", "driver": "driver", "vendor": "driver",
	"site": "site", "group": "group", "tags": "tags", "tag": "tags", "note": "note", "notes": "note", "comment": "note",
	"location": "place", "coordinates": "place", "gps": "place", "site location": "sitePlace",
	"latitude": "lat", "lat": "lat", "longitude": "lon", "lon": "lon", "lng": "lon",
	"controller": "controller",
	"username":   "username", "user": "username", "login": "username", "password": "password",
}

// ownCell begins the key of a cell for one of the administrator's fields; the id follows.
const ownCell = "field:"

func (s *Store) Import(text string, opt ImportOptions) (ImportResult, error) {
	res := ImportResult{Rows: []ImportRow{}, Ignored: []string{}}
	text = strings.TrimPrefix(text, "\ufeff")
	r := csv.NewReader(strings.NewReader(text))
	r.Comma = separator(text)
	r.FieldsPerRecord = -1
	r.LazyQuotes = true
	head, err := r.Read()
	if errors.Is(err, io.EOF) {
		return res, errors.New("the file is empty")
	}
	if err != nil {
		return res, err
	}

	// Columns: a known name, or a setting of a driver by its key or label ("tls", "API over TLS").
	settings := map[string][]string{} // lower-case key or label -> driver field keys
	for _, info := range driver.All() {
		for _, f := range info.Fields {
			for _, n := range []string{strings.ToLower(f.Key), strings.ToLower(f.Label)} {
				if !slices.Contains(settings[n], f.Key) {
					settings[n] = append(settings[n], f.Key)
				}
			}
		}
	}
	own := s.Fields()
	cols := make([][]string, len(head)) // what a column fills; several keys when drivers share a label
	hasHost := false
	for i, h := range head {
		n := strings.ToLower(strings.TrimSpace(h))
		if k, ok := columnNames[n]; ok {
			cols[i] = []string{k}
			hasHost = hasHost || k == "host"
		} else if keys := settings[n]; keys != nil {
			cols[i] = keys
		} else if at := slices.IndexFunc(own, func(f Field) bool { return strings.EqualFold(f.Name, n) }); at >= 0 {
			cols[i] = []string{ownCell + own[at].ID}
		} else if n != "" {
			res.Ignored = append(res.Ignored, strings.TrimSpace(h))
		}
	}
	if !hasHost {
		return res, errors.New(`the first line has to name the columns, and one of them has to be "Address"`)
	}

	known := map[string]Device{}
	names := map[string]string{}
	for _, d := range s.List() {
		names[d.ID] = d.Name
	}
	for _, d := range s.List() {
		known[rowKey(d.Host, names[d.Parent])] = d
	}
	seen := map[string]int{}
	var changes []Change
	var spots []*Place // for each change: where its site is
	var rowOf []int
	told := map[string]int{} // site -> the first change that says where it is
	for {
		rec, err := r.Read()
		if errors.Is(err, io.EOF) {
			break
		}
		if err != nil {
			return res, err
		}
		line, _ := r.FieldPos(0)
		cells := map[string]string{}
		for i, v := range rec {
			if i >= len(cols) {
				break
			}
			for _, k := range cols[i] {
				if k == "password" {
					cells[k] = v
				} else if v = strings.TrimSpace(v); v != "" || cells[k] == "" {
					cells[k] = unquote(v)
				}
			}
		}
		if allEmpty(rec) {
			continue
		}
		if len(res.Rows) == maxRows {
			return res, fmt.Errorf("more than %d devices in one file", maxRows)
		}
		row := ImportRow{Line: line, Name: cells["name"], Host: cells["host"], Site: cells["site"]}
		key := rowKey(row.Host, cells["controller"])
		old, exists := known[key]
		in, err := importInput(cells, old, exists, opt.Driver)
		row.Driver = in.Driver
		spot, spotErr := ParsePlace(cells["sitePlace"])
		if spotErr == nil && spot != nil && in.Site == "" {
			spotErr = errors.New("a site location, and no site")
		}
		if err == nil && spotErr != nil {
			err = fmt.Errorf("Site location: %w", spotErr)
		}
		switch first, twice := seen[key]; {
		case row.Host == "":
			row.Action, row.Error = "error", "No address"
		case cells["controller"] != "" && !exists:
			row.Action, row.Error = "error", "Comes from the controller "+cells["controller"]+"; add it on the controller's page"
		case twice:
			row.Action, row.Error = "error", fmt.Sprintf("Same address as line %d", first)
		case exists && !opt.Update:
			row.Action, row.ID = "skip", old.ID
		case err != nil:
			row.Action, row.Error = "error", driver.Describe(err)
		case exists:
			row.Action, row.ID = "update", old.ID
		default:
			row.Action = "add"
		}
		if row.Host != "" && seen[key] == 0 {
			seen[key] = line
		}
		if spot != nil && (row.Action == "add" || row.Action == "update") {
			if at, twice := told[in.Site]; !twice {
				told[in.Site] = len(changes)
			} else if *spots[at] != *spot {
				row.Action, row.Error = "error", fmt.Sprintf("%s is at another place in line %d", in.Site, res.Rows[rowOf[at]].Line)
			}
		}
		if row.Action == "add" || row.Action == "update" {
			changes = append(changes, Change{ID: row.ID, Input: in})
			spots = append(spots, spot)
			rowOf = append(rowOf, len(res.Rows))
		}
		res.Rows = append(res.Rows, row)
	}

	out, errs, err := s.batch(changes, spots, opt.DryRun)
	if err != nil {
		return res, err
	}
	for i, at := range rowOf {
		row := &res.Rows[at]
		if errs[i] != nil {
			row.Action, row.Error = "error", driver.Describe(errs[i])
			continue
		}
		row.Name = out[i].Name
		row.Site = out[i].Site
		if !opt.DryRun {
			row.ID = out[i].ID
		}
	}
	return res, nil
}

// importInput: a line as the add form would send it. For a device in the list, only the columns the
// file has change something, and an empty password keeps the saved one.
func importInput(cells map[string]string, old Device, exists bool, defDriver string) (Input, error) {
	in := Input{Config: map[string]any{}, Secrets: map[string]string{}}
	if exists {
		in = Input{Name: old.Name, Driver: old.Driver, Site: old.Site, Group: old.Group, Tags: old.Tags, Note: old.Note,
			Config: map[string]any{}, Secrets: map[string]string{}}
		for k, v := range old.Config {
			in.Config[k] = v
		}
	}
	in.Host = cells["host"]
	if v := cells["name"]; v != "" {
		in.Name = v
	}
	if v, ok := cells["site"]; ok {
		in.Site = v
	}
	if v, ok := cells["group"]; ok {
		in.Group = v
	}
	for k, v := range cells {
		if id, ok := strings.CutPrefix(k, ownCell); ok {
			if in.Fields == nil {
				in.Fields = map[string]string{}
			}
			in.Fields[id] = v
		}
	}
	if v, ok := cells["place"]; ok {
		in.Place = &v
	}
	if lat, ok := cells["lat"]; ok {
		if lon, ok := cells["lon"]; ok {
			v := lat + ";" + lon
			if lat+lon == "" {
				v = ""
			}
			in.Place = &v
		}
	}
	if v, ok := cells["note"]; ok {
		in.Note = v
	}
	if v, ok := cells["tags"]; ok {
		in.Tags = strings.FieldsFunc(v, func(r rune) bool { return r == ',' || r == ';' })
	}
	if v := cells["driver"]; v != "" {
		id, err := findDriver(v, old.Driver)
		if err != nil {
			in.Driver = v
			return in, err
		}
		in.Driver = id
	} else if in.Driver == "" {
		in.Driver = defDriver
	}
	drv, ok := driver.Get(in.Driver)
	if !ok {
		return in, errors.New("no type")
	}
	for _, f := range drv.Info().Fields {
		v := cells[f.Key]
		if v == "" {
			continue
		}
		switch {
		case f.Secret:
			in.Secrets[f.Key] = v
		case f.Type == "bool":
			b, ok := parseBool(v)
			if !ok {
				return in, fmt.Errorf("%s: %q is neither yes nor no", f.Label, v)
			}
			in.Config[f.Key] = b
		case f.Type == "number":
			n, err := strconv.ParseFloat(v, 64)
			if err != nil {
				return in, fmt.Errorf("%s: %q is not a number", f.Label, v)
			}
			in.Config[f.Key] = n
		default:
			in.Config[f.Key] = v
		}
	}
	return in, nil
}

// findDriver takes what the table shows, "Ubiquiti UISP", or a driver's id, or its vendor, or these two. was: the
// type of the device in the list, which decides when a vendor has several.
func findDriver(v, was string) (string, error) {
	var ids, names []string
	for _, i := range driver.All() {
		full := i.Vendor + " " + i.Name
		if strings.EqualFold(v, i.ID) || strings.EqualFold(v, full) || strings.EqualFold(v, i.Vendor+" "+i.ID) {
			return i.ID, nil
		}
		if strings.EqualFold(v, i.Vendor) {
			ids, names = append(ids, i.ID), append(names, full)
		}
	}
	switch {
	case len(ids) == 0:
		return "", fmt.Errorf("unknown type %q", v)
	case len(ids) == 1:
		return ids[0], nil
	case slices.Contains(ids, was):
		return was, nil
	}
	return "", fmt.Errorf("type %q can be %s", v, strings.Join(names, " or "))
}

func parseBool(v string) (value, ok bool) {
	switch strings.ToLower(v) {
	case "yes", "true", "1", "on":
		return true, true
	case "no", "false", "0", "off":
		return false, true
	}
	return false, false
}

// separator: Excel writes ";" where the comma is the decimal mark. The one the first line has most of.
func separator(text string) rune {
	head, _, _ := strings.Cut(text, "\n")
	best, most := ',', 0
	for _, c := range []rune{',', ';', '\t'} {
		if n := strings.Count(head, string(c)); n > most {
			best, most = c, n
		}
	}
	return best
}

// unquote takes away the apostrophe our export puts before a cell a spreadsheet would run as a formula.
func unquote(v string) string {
	if len(v) > 1 && v[0] == '\'' && strings.ContainsRune("=+-@", rune(v[1])) {
		return v[1:]
	}
	return v
}

func allEmpty(rec []string) bool {
	return !slices.ContainsFunc(rec, func(v string) bool { return strings.TrimSpace(v) != "" })
}

// rowKey: a console and the gateway inside it may have the same address, and are two devices.
func rowKey(host, controller string) string {
	return hostKey(host) + "|" + strings.ToLower(strings.TrimSpace(controller))
}

// hostKey: two spellings of an address that mean the same device.
func hostKey(h string) string {
	h = strings.ToLower(strings.TrimSpace(h))
	if host, port, err := net.SplitHostPort(h); err == nil {
		return net.JoinHostPort(host, port)
	}
	return strings.Trim(h, "[]")
}
