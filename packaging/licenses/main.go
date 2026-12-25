// Command licenses writes THIRD_PARTY_LICENSES.txt: the licenses of everything that ends up in the program.
// Run it after a dependency was added, removed or updated. The web UI has to be built before
// (npm run build in ui/), because the build notes which packages it took.
//
//	go run ./packaging/licenses          writes the file
//	go run ./packaging/licenses -check   only says whether it is up to date (GitHub does this)
package main

import (
	"bytes"
	"encoding/json"
	"flag"
	"fmt"
	"log"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"sort"
	"strings"
)

const (
	output  = "THIRD_PARTY_LICENSES.txt"
	bundled = "ui/node_modules/.bundled.json" // written by ui/vite.config.ts
	line    = "================================================================================"
)

// What people download: system, tags.
var builds = [][2]string{{"windows", ""}, {"linux", ""}, {"linux", "desktop"}}

var (
	names  = map[string][]string{} // text of a license -> what is under it
	isText = regexp.MustCompile(`(?i)^(licen[sc]e|copying|notice)(\..+)?$`)
)

func main() {
	log.SetFlags(0)
	only := flag.Bool("check", false, "write nothing, fail when the file is out of date")
	flag.Parse()

	goroot := strings.TrimSpace(string(run(nil, "go", "env", "GOROOT")))
	add("Go, its standard library", read(filepath.Join(goroot, "LICENSE")))
	modules()
	packages()

	var texts []string
	for t := range names {
		sort.Strings(names[t])
		texts = append(texts, t)
	}
	sort.Slice(texts, func(i, j int) bool { return names[texts[i]][0] < names[texts[j]][0] })

	var b strings.Builder
	b.WriteString("NetToolBox contains the work of others. This file has their licenses.\n" +
		"It is made by packaging/licenses, do not edit it by hand.\n")
	for _, t := range texts {
		fmt.Fprintf(&b, "\n%s\n%s\n%s\n\n%s\n", line, strings.Join(names[t], "\n"), line, t)
	}

	if *only {
		if have, _ := os.ReadFile(output); string(have) != b.String() {
			log.Fatalf("%s is out of date: run go run ./packaging/licenses", output)
		}
		return
	}
	check(os.WriteFile(output, []byte(b.String()), 0o644))
}

// modules adds the Go modules the program is linked with.
func modules() {
	seen := map[string]bool{}
	for _, b := range builds {
		out := run([]string{"GOOS=" + b[0], "GOARCH=amd64", "CGO_ENABLED=0"}, "go", "list", "-deps", "-tags", b[1],
			"-f", "{{with .Module}}{{if not .Main}}{{.Path}}|{{.Version}}|{{.Dir}}{{end}}{{end}}", "./cmd/nettoolbox")
		for _, l := range strings.Split(strings.TrimSpace(string(out)), "\n") {
			if l = strings.TrimSpace(l); l == "" || seen[l] {
				continue
			}
			seen[l] = true
			m := strings.Split(l, "|")
			folder(m[0]+" "+m[1], m[2])
		}
	}

	// Parts of go-webview2 that others wrote.
	const webview = "third_party/go-webview2/"
	add("WebView2 loader by Microsoft (in go-webview2)", read(webview+"webviewloader/sdk/LICENSE.txt"))
	_, guid, _ := strings.Cut(read(webview+"pkg/edge/guid.go"), "/*")
	guid, _, ok := strings.Cut(guid, "*/")
	if !ok || !strings.Contains(guid, "Copyright") {
		log.Fatal("pkg/edge/guid.go of go-webview2 has no license in it any more")
	}
	add("go-ole, a part of it (in go-webview2)", guid)
}

// packages adds the npm packages the web UI is built from.
func packages() {
	var list []string
	data, err := os.ReadFile(bundled)
	if err != nil {
		log.Fatal("build the web UI first (npm run build in ui/): ", err)
	}
	check(json.Unmarshal(data, &list))
	if len(list) == 0 {
		log.Fatal(bundled, " is empty")
	}
	for _, name := range list {
		dir := "ui/node_modules/" + name
		var p struct{ Version string }
		check(json.Unmarshal([]byte(read(dir+"/package.json")), &p))
		folder(name+" "+p.Version, dir)
	}
}

// folder adds all the texts of licenses in the folder of a package.
func folder(name, dir string) {
	files, err := os.ReadDir(dir)
	check(err)
	found := false
	for _, f := range files {
		if !f.IsDir() && isText.MatchString(f.Name()) {
			found = true
			add(name, read(filepath.Join(dir, f.Name())))
		}
	}
	if !found {
		log.Fatalf("%s has no license in %s: find out which it has and add it here", name, dir)
	}
}

func add(name, text string) {
	var lines []string
	for _, l := range strings.Split(strings.ReplaceAll(text, "\r\n", "\n"), "\n") {
		lines = append(lines, strings.TrimRight(l, " \t\f"))
	}
	text = strings.Trim(strings.Join(lines, "\n"), "\n")
	names[text] = append(names[text], name)
}

func read(name string) string {
	b, err := os.ReadFile(name)
	check(err)
	return string(bytes.TrimPrefix(b, []byte("\ufeff")))
}

func run(env []string, name string, args ...string) []byte {
	c := exec.Command(name, args...)
	c.Env, c.Stderr = append(os.Environ(), env...), os.Stderr
	out, err := c.Output()
	check(err)
	return out
}

func check(err error) {
	if err != nil {
		log.Fatal(err)
	}
}
