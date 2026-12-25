// Command linux packs the desktop build for Linux: a .deb for Debian and Ubuntu, an .rpm for
// Fedora and openSUSE, and an archive with an install script for the rest. It needs no tools of Linux, so it also runs on Windows.
//
//	go run ./packaging/linux -version 1.2.3 -arch amd64 -bin PROGRAM -out dist
package main

import (
	"archive/tar"
	"bytes"
	"compress/gzip"
	"crypto/md5"
	"flag"
	"fmt"
	"log"
	"os"
	"path"
	"path/filepath"
	"strings"
	"time"
)

type file struct {
	name string // where it goes, without a slash in front
	mode int64
	data []byte
}

var now = time.Now().Truncate(time.Second)

func main() {
	log.SetFlags(0)
	version := flag.String("version", "", "version")
	arch := flag.String("arch", "amd64", "amd64 or arm64")
	bin := flag.String("bin", "", "the program, built with the tag desktop")
	out := flag.String("out", "dist", "folder for the packages")
	flag.Parse()
	if *version == "" || *bin == "" {
		flag.Usage()
		os.Exit(2)
	}

	program := read(*bin)
	entry := text("packaging/linux/nettoolbox.desktop")
	license, others := text("LICENSE"), text("THIRD_PARTY_LICENSES.txt")
	icons := [][2]string{
		{"16x16/apps/nettoolbox.png", "branding/export/symbol/favicon-16.png"},
		{"32x32/apps/nettoolbox.png", "branding/export/symbol/favicon-32.png"},
		{"48x48/apps/nettoolbox.png", "branding/export/symbol/favicon-48.png"},
		{"192x192/apps/nettoolbox.png", "branding/export/symbol/icon-192.png"},
		{"512x512/apps/nettoolbox.png", "branding/export/symbol/icon-512.png"},
		{"scalable/apps/nettoolbox.svg", "branding/nettoolbox-app-icon.svg"},
	}

	system := []file{
		{"usr/bin/nettoolbox", 0o755, program},
		{"usr/share/applications/nettoolbox.desktop", 0o644, entry},
	}
	top := fmt.Sprintf("nettoolbox-%s/", *version)
	archive := []file{
		{top + "nettoolbox", 0o755, program},
		{top + "install.sh", 0o755, text("packaging/linux/install.sh")},
		{top + "nettoolbox.desktop", 0o644, entry},
		{top + "LICENSE", 0o644, license},
		{top + "THIRD_PARTY_LICENSES.txt", 0o644, others},
	}
	for _, i := range icons {
		system = append(system, file{"usr/share/icons/hicolor/" + i[0], 0o644, read(i[1])})
		archive = append(archive, file{top + "icons/" + i[0], 0o644, read(i[1])})
	}

	write(filepath.Join(*out, fmt.Sprintf("nettoolbox-%s-linux-%s-desktop.tar.gz", *version, *arch)), pack(archive, ""))
	write(filepath.Join(*out, fmt.Sprintf("nettoolbox_%s_%s.deb", debVersion(*version), *arch)),
		debian(*version, *arch, append(system[:len(system):len(system)],
			file{"usr/share/doc/nettoolbox/copyright", 0o644, license},
			file{"usr/share/doc/nettoolbox/THIRD_PARTY_LICENSES.txt", 0o644, others})))
	write(filepath.Join(*out, fmt.Sprintf("nettoolbox-%s-%s.%s.rpm", debVersion(*version), rpmRelease, rpmArch[*arch])),
		rpm(*version, *arch, append(system[:len(system):len(system)],
			file{"usr/share/licenses/nettoolbox/LICENSE", 0o644, license},
			file{"usr/share/licenses/nettoolbox/THIRD_PARTY_LICENSES.txt", 0o644, others})))
}

// debVersion: 1.2.3-rc1 comes before 1.2.3, which Debian and Fedora write with a tilde.
func debVersion(v string) string { return strings.Replace(v, "-", "~", 1) }

func debian(version, arch string, files []file) []byte {
	var size int
	var sums strings.Builder
	for _, f := range files {
		size += (len(f.data) + 1023) / 1024
		fmt.Fprintf(&sums, "%x  %s\n", md5.Sum(f.data), f.name)
	}
	control := fmt.Sprintf(`Package: nettoolbox
Version: %s
Architecture: %s
Maintainer: NetToolBox contributors <nettoolbox@localhost>
Installed-Size: %d
Depends: libc6, libwebkit2gtk-4.1-0 | libwebkit2gtk-4.0-37
Recommends: xdg-utils
Section: net
Priority: optional
Description: monitor and manage networks of different vendors
 One window for routers, switches and access points of Teltonika, MikroTik
 and Ubiquiti, and for anything that speaks SNMP.
`, debVersion(version), arch, size)

	var b bytes.Buffer
	b.WriteString("!<arch>\n")
	for _, m := range []file{
		{name: "debian-binary", data: []byte("2.0\n")},
		{name: "control.tar.gz", data: pack([]file{{"control", 0o644, []byte(control)}, {"md5sums", 0o644, []byte(sums.String())}}, "./")},
		{name: "data.tar.gz", data: pack(files, "./")},
	} {
		fmt.Fprintf(&b, "%-16s%-12d%-6d%-6d%-8o%-10d`\n", m.name, now.Unix(), 0, 0, 0o100644, len(m.data))
		b.Write(m.data)
		if len(m.data)%2 == 1 {
			b.WriteByte('\n')
		}
	}
	return b.Bytes()
}

// pack makes a .tar.gz with every folder in it, all owned by root.
func pack(files []file, prefix string) []byte {
	var b bytes.Buffer
	z, _ := gzip.NewWriterLevel(&b, gzip.BestCompression)
	t := tar.NewWriter(z)
	put := func(h tar.Header, data []byte) {
		h.ModTime, h.Uname, h.Gname, h.Format = now, "root", "root", tar.FormatGNU
		check(t.WriteHeader(&h))
		_, err := t.Write(data)
		check(err)
	}
	seen := map[string]bool{".": true}
	if prefix != "" {
		put(tar.Header{Typeflag: tar.TypeDir, Name: prefix, Mode: 0o755}, nil)
	}
	var folder func(string)
	folder = func(dir string) {
		if seen[dir] {
			return
		}
		seen[dir] = true
		folder(path.Dir(dir))
		put(tar.Header{Typeflag: tar.TypeDir, Name: prefix + dir + "/", Mode: 0o755}, nil)
	}
	for _, f := range files {
		folder(path.Dir(f.name))
		put(tar.Header{Typeflag: tar.TypeReg, Name: prefix + f.name, Mode: f.mode, Size: int64(len(f.data))}, f.data)
	}
	check(t.Close())
	check(z.Close())
	return b.Bytes()
}

func read(name string) []byte {
	b, err := os.ReadFile(name)
	check(err)
	return b
}

// text: git on Windows may have given the file Windows line ends, with which a script does not start.
func text(name string) []byte { return bytes.ReplaceAll(read(name), []byte("\r\n"), []byte("\n")) }

func write(name string, data []byte) {
	check(os.WriteFile(name, data, 0o644))
}

func check(err error) {
	if err != nil {
		log.Fatal(err)
	}
}
