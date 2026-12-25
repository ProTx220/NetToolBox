package rutos

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"os"
	"path/filepath"
	"regexp"
	"runtime"
	"sort"
	"strconv"
	"strings"
	"sync"
	"time"

	"nettoolbox/internal/safefile"
)

// Teltonika publishes the API specification of every model and firmware:
// available-docs.json (family -> device -> firmware version -> spec files) next to the spec files.
const specBase = "https://developers.teltonika-networks.com/docs/"

var (
	specMu    sync.Mutex
	specDir   string
	specCache = map[string]*Spec{} // file path -> parsed spec (a spec is a few MB of JSON)
	specHTTP  = &http.Client{Timeout: 90 * time.Second, Transport: &http.Transport{Proxy: http.ProxyFromEnvironment}}
)

// SetSpecDir sets where downloaded specifications are kept (<data>/specs).
func SetSpecDir(dir string) {
	specMu.Lock()
	defer specMu.Unlock()
	specDir = dir
}

// Specs TeltoBox already downloaded are used as they are (no second 4 MB download).
func teltoboxSpecDirs() []string {
	var dirs []string
	if runtime.GOOS == "windows" {
		if a := os.Getenv("APPDATA"); a != "" {
			dirs = append(dirs, filepath.Join(a, "TeltoBox", "TeltoBox", "specs"))
		}
	} else if h, err := os.UserHomeDir(); err == nil {
		dirs = append(dirs, filepath.Join(h, ".local", "share", "TeltoBox", "TeltoBox", "specs"))
	}
	return dirs
}

var digitsRe = regexp.MustCompile(`\d+`)

// firmwareVersion: "RUTX_R_00.07.12.3" -> "7.12.3"; "7.12" stays "7.12".
func firmwareVersion(fw string) string {
	tail := fw
	if i := strings.LastIndex(fw, "_"); i >= 0 {
		tail = fw[i+1:]
	}
	var parts []string
	for _, d := range digitsRe.FindAllString(tail, -1) {
		n, _ := strconv.Atoi(d)
		parts = append(parts, strconv.Itoa(n))
	}
	if len(parts) > 2 && parts[0] == "0" {
		parts = parts[1:]
	}
	return strings.Join(parts, ".")
}

func versionLess(a, b string) bool {
	pa, pb := strings.Split(a, "."), strings.Split(b, ".")
	for i := 0; i < len(pa) || i < len(pb); i++ {
		var x, y int
		if i < len(pa) {
			x, _ = strconv.Atoi(pa[i])
		}
		if i < len(pb) {
			y, _ = strconv.Atoi(pb[i])
		}
		if x != y {
			return x < y
		}
	}
	return false
}

type docIndex []struct {
	Devices []struct {
		DeviceName string                             `json:"deviceName"`
		Versions   map[string][]struct{ Name string } `json:"versions"`
	} `json:"devices"`
}

// loadSpec finds, downloads once and parses the specification for a model and firmware.
func loadSpec(ctx context.Context, model, firmware string) (*Spec, error) {
	specMu.Lock()
	dir := specDir
	specMu.Unlock()
	if dir == "" {
		dir = filepath.Join(os.TempDir(), "nettoolbox-specs")
	}
	if err := os.MkdirAll(dir, 0o755); err != nil {
		return nil, err
	}

	idx, err := loadIndex(ctx, dir)
	if err != nil {
		return nil, err
	}
	file, err := chooseSpec(idx, model, firmwareVersion(firmware))
	if err != nil {
		return nil, err
	}

	path := ""
	for _, d := range append([]string{dir}, teltoboxSpecDirs()...) {
		if _, err := os.Stat(filepath.Join(d, file)); err == nil {
			path = filepath.Join(d, file)
			break
		}
	}
	if path == "" {
		path = filepath.Join(dir, file)
		if err := download(ctx, specBase+file, path); err != nil {
			return nil, fmt.Errorf("download the API specification %s: %w", file, err)
		}
	}

	specMu.Lock()
	defer specMu.Unlock()
	if s, ok := specCache[path]; ok {
		return s, nil
	}
	raw, err := os.ReadFile(path)
	if err != nil {
		return nil, err
	}
	s, err := ParseSpec(raw, file)
	if err != nil {
		return nil, fmt.Errorf("%s: %w", file, err)
	}
	specCache[path] = s
	return s, nil
}

func loadIndex(ctx context.Context, dir string) (docIndex, error) {
	path := filepath.Join(dir, "available-docs.json")
	fresh := false
	if st, err := os.Stat(path); err == nil && time.Since(st.ModTime()) < 7*24*time.Hour {
		fresh = true
	}
	if !fresh {
		if err := download(ctx, specBase+"available-docs.json", path); err != nil {
			// Offline: an older index, ours or TeltoBox's, is good enough.
			found := false
			for _, d := range append([]string{dir}, teltoboxSpecDirs()...) {
				if _, err := os.Stat(filepath.Join(d, "available-docs.json")); err == nil {
					path, found = filepath.Join(d, "available-docs.json"), true
					break
				}
			}
			if !found {
				return nil, fmt.Errorf("download the API index from Teltonika (needs internet once): %w", err)
			}
		}
	}
	raw, err := os.ReadFile(path)
	if err != nil {
		return nil, err
	}
	var idx docIndex
	if err := json.Unmarshal(raw, &idx); err != nil {
		return nil, fmt.Errorf("API index: %w", err)
	}
	return idx, nil
}

// chooseSpec: the exact firmware, else the newest one not newer than the router, else the oldest;
// the highest API revision of that firmware.
func chooseSpec(idx docIndex, model, fw string) (string, error) {
	mine := map[string][]string{}
	any := map[string][]string{}
	for _, fam := range idx {
		for _, d := range fam.Devices {
			target := any
			if model != "" && strings.HasPrefix(strings.ToUpper(model), strings.ToUpper(d.DeviceName)) {
				target = mine
			}
			for v, files := range d.Versions {
				for _, f := range files {
					target[v] = append(target[v], f.Name)
				}
			}
		}
	}
	if len(mine) == 0 {
		mine = any
	}
	if len(mine) == 0 {
		return "", errors.New("the API index lists no specifications")
	}
	versions := make([]string, 0, len(mine))
	for v := range mine {
		versions = append(versions, v)
	}
	sort.Slice(versions, func(i, j int) bool { return versionLess(versions[i], versions[j]) })
	pick := versions[0]
	if _, ok := mine[fw]; ok {
		pick = fw
	} else {
		for _, v := range versions {
			if !versionLess(fw, v) {
				pick = v
			}
		}
	}
	files := mine[pick]
	// Highest API revision: "7.20_v1.12.1.json" after "7.20_v1.12.json" (compared as numbers).
	rev := func(f string) string {
		if i := strings.LastIndex(f, "_v"); i >= 0 {
			return strings.TrimSuffix(f[i+2:], ".json")
		}
		return f
	}
	sort.Slice(files, func(i, j int) bool { return versionLess(rev(files[j]), rev(files[i])) })
	return files[0], nil
}

func download(ctx context.Context, url, path string) error {
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, url, nil)
	if err != nil {
		return err
	}
	resp, err := specHTTP.Do(req)
	if err != nil {
		return err
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		return fmt.Errorf("HTTP %d", resp.StatusCode)
	}
	tmp := path + ".part"
	f, err := os.Create(tmp)
	if err != nil {
		return err
	}
	if _, err := io.Copy(f, io.LimitReader(resp.Body, 64<<20)); err != nil {
		f.Close()
		os.Remove(tmp)
		return err
	}
	if err := f.Close(); err != nil {
		return err
	}
	return safefile.Rename(tmp, path)
}
