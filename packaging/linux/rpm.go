package main

import (
	"bytes"
	"compress/gzip"
	"crypto/sha256"
	"encoding/binary"
	"fmt"
	"path"
	"sort"
	"strings"
)

// The .rpm for Fedora and openSUSE, in the format of version 4, which every rpm of today reads:
// a lead (only its first bytes still matter), a header with checksums, the header with everything about
// the package, and the files as a compressed cpio archive.

var rpmArch = map[string]string{"amd64": "x86_64", "arm64": "aarch64"}

const rpmRelease = "1"

// Types of values in a header.
const (
	rpmInt16   = 3
	rpmInt32   = 4
	rpmString  = 6
	rpmBin     = 7
	rpmStrings = 8
	rpmI18n    = 9
)

// Flags of dependencies.
const (
	rpmLess  = 1 << 1
	rpmEqual = 1 << 3
	rpmLib   = 1 << 24 // something rpm itself has to be able to do
)

type rpmEntry struct {
	kind, count int
	data        []byte
}

type rpmHeader map[int]rpmEntry

func (h rpmHeader) text(tag int, s string)     { h[tag] = rpmEntry{rpmString, 1, []byte(s + "\x00")} }
func (h rpmHeader) i18n(tag int, s string)     { h[tag] = rpmEntry{rpmI18n, 1, []byte(s + "\x00")} }
func (h rpmHeader) numbers(tag int, v []int32) { h[tag] = rpmEntry{rpmInt32, len(v), bigEndian(v)} }
func (h rpmHeader) shorts(tag int, v []int16)  { h[tag] = rpmEntry{rpmInt16, len(v), bigEndian(v)} }
func (h rpmHeader) texts(tag int, v []string) {
	h[tag] = rpmEntry{rpmStrings, len(v), []byte(strings.Join(v, "\x00") + "\x00")}
}

// needs writes a list of dependencies into its three tags.
func (h rpmHeader) needs(name, flags, version int, list []rpmNeed) {
	var n, v []string
	var f []int32
	for _, d := range list {
		n, v, f = append(n, d.name), append(v, d.version), append(f, d.flags)
	}
	h.texts(name, n)
	h.numbers(flags, f)
	h.texts(version, v)
}

type rpmNeed struct {
	name    string
	flags   int32
	version string
}

func bigEndian(v any) []byte {
	var b bytes.Buffer
	check(binary.Write(&b, binary.BigEndian, v))
	return b.Bytes()
}

// bytes: region is the tag that says that everything in here belongs together.
func (h rpmHeader) bytes(region int32) []byte {
	var tags []int
	for t := range h {
		tags = append(tags, t)
	}
	sort.Ints(tags)

	var index, store bytes.Buffer
	for _, t := range tags {
		e := h[t]
		if size := map[int]int{rpmInt16: 2, rpmInt32: 4}[e.kind]; size > 0 {
			for store.Len()%size != 0 {
				store.WriteByte(0)
			}
		}
		index.Write(bigEndian([]int32{int32(t), int32(e.kind), int32(store.Len()), int32(e.count)}))
		store.Write(e.data)
	}
	entries := int32(len(tags) + 1)
	first := bigEndian([]int32{region, rpmBin, int32(store.Len()), 16})
	store.Write(bigEndian([]int32{region, rpmBin, -entries * 16, 16}))

	out := []byte{0x8e, 0xad, 0xe8, 1, 0, 0, 0, 0}
	out = append(out, bigEndian([]int32{entries, int32(store.Len())})...)
	out = append(out, first...)
	out = append(out, index.Bytes()...)
	return append(out, store.Bytes()...)
}

func rpm(version, arch string, files []file) []byte {
	const dirMode, fileMode = 0o040000, 0o100000
	version = debVersion(version) // the tilde means the same here
	machine := rpmArch[arch]
	if machine == "" {
		check(fmt.Errorf("no name for %s in rpm", arch))
	}

	// The folders of others (/usr/bin, the icons) belong to their packages; only our own is listed.
	list := append([]file{{"usr/share/licenses/nettoolbox", dirMode | 0o755, nil}}, files...)
	sort.Slice(list, func(i, j int) bool { return list[i].name < list[j].name })

	var archive bytes.Buffer
	cpio := func(name string, inode, mode, links int, data []byte) {
		mtime := now.Unix()
		if inode == 0 {
			mtime = 0
		}
		fmt.Fprintf(&archive, "070701%08x%08x%08x%08x%08x%08x%08x%08x%08x%08x%08x%08x%08x%s\x00",
			inode, mode, 0, 0, links, mtime, len(data), 0, 0, 0, 0, len(name)+1, 0, name)
		pad4(&archive)
		archive.Write(data)
		pad4(&archive)
	}

	var size int
	var sizes, times, flags, verify, devices, inodes, dirIndex []int32
	var modes, rdevs []int16
	var digests, links, owners, langs, bases, dirs []string
	dirAt := map[string]int32{}
	for i, f := range list {
		mode, n, digest := int(f.mode), 1, ""
		if mode&dirMode != 0 && mode&fileMode == 0 {
			n = 2
			sizes = append(sizes, 4096)
		} else {
			mode |= fileMode
			digest = fmt.Sprintf("%x", sha256.Sum256(f.data))
			sizes = append(sizes, int32(len(f.data)))
			size += len(f.data)
		}
		cpio("./"+f.name, i+1, mode, n, f.data)

		var flag int32
		if strings.HasPrefix(f.name, "usr/share/licenses/") && n == 1 {
			flag = 1 << 7 // a license: installed even by those who want no documentation
		}
		dir := "/" + path.Dir(f.name) + "/"
		if _, ok := dirAt[dir]; !ok {
			dirAt[dir] = int32(len(dirs))
			dirs = append(dirs, dir)
		}
		dirIndex = append(dirIndex, dirAt[dir])
		bases = append(bases, path.Base(f.name))
		modes = append(modes, int16(uint16(mode)))
		rdevs = append(rdevs, 0)
		times = append(times, int32(now.Unix()))
		digests = append(digests, digest)
		links = append(links, "")
		flags = append(flags, flag)
		verify = append(verify, -1)
		owners = append(owners, "root")
		langs = append(langs, "")
		devices = append(devices, 1)
		inodes = append(inodes, int32(i+1))
	}
	cpio("TRAILER!!!", 0, 0, 1, nil)

	var payload bytes.Buffer
	z, _ := gzip.NewWriterLevel(&payload, gzip.BestCompression)
	_, err := z.Write(archive.Bytes())
	check(err)
	check(z.Close())

	h := rpmHeader{}
	h.texts(100, []string{"C"}) // languages of the texts
	h.text(1000, "nettoolbox")
	h.text(1001, version)
	h.text(1002, rpmRelease)
	h.i18n(1004, "Monitor and manage networks of different vendors")
	h.i18n(1005, "One window for routers, switches and access points of Teltonika, MikroTik\nand Ubiquiti, and for anything that speaks SNMP.")
	h.numbers(1006, []int32{int32(now.Unix())})
	h.text(1007, "localhost")
	h.numbers(1009, []int32{int32(size)})
	h.text(1014, "MIT")
	h.i18n(1016, "Applications/Internet")
	h.text(1021, "linux")
	h.text(1022, machine)
	h.numbers(1028, sizes)
	h.shorts(1030, modes)
	h.shorts(1033, rdevs)
	h.numbers(1034, times)
	h.texts(1035, digests)
	h.texts(1036, links)
	h.numbers(1037, flags)
	h.texts(1039, owners)
	h.texts(1040, owners)
	h.text(1044, fmt.Sprintf("nettoolbox-%s-%s.src.rpm", version, rpmRelease)) // without it rpm takes this for a source package
	h.numbers(1045, verify)
	h.needs(1047, 1112, 1113, []rpmNeed{{"nettoolbox", rpmEqual, version + "-" + rpmRelease}})
	// By the library and not by the package: that is called differently in Fedora and openSUSE.
	h.needs(1049, 1048, 1050, []rpmNeed{
		{"libc.so.6()(64bit)", 0, ""},
		{"libwebkit2gtk-4.1.so.0()(64bit)", 0, ""},
		{"rpmlib(CompressedFileNames)", rpmLib | rpmLess | rpmEqual, "3.0.4-1"},
		{"rpmlib(FileDigests)", rpmLib | rpmLess | rpmEqual, "4.6.0-1"},
		{"rpmlib(PayloadFilesHavePrefix)", rpmLib | rpmLess | rpmEqual, "4.0-1"},
	})
	h.needs(5046, 5048, 5047, []rpmNeed{{"xdg-utils", 0, ""}}) // recommended
	h.numbers(1095, devices)
	h.numbers(1096, inodes)
	h.texts(1097, langs)
	h.numbers(1116, dirIndex)
	h.texts(1117, bases)
	h.texts(1118, dirs)
	h.text(1124, "cpio")
	h.text(1125, "gzip")
	h.text(1126, "9")
	h.numbers(5011, []int32{8}) // checksums of the files are SHA-256
	h.texts(5092, []string{fmt.Sprintf("%x", sha256.Sum256(payload.Bytes()))})
	h.numbers(5093, []int32{8})
	main := h.bytes(63)

	sums := rpmHeader{}
	sums.text(273, fmt.Sprintf("%x", sha256.Sum256(main)))
	sums.numbers(1000, []int32{int32(len(main) + payload.Len())})
	sums.numbers(1007, []int32{int32(archive.Len())})

	var out bytes.Buffer
	lead := make([]byte, 96)
	copy(lead, []byte{0xed, 0xab, 0xee, 0xdb, 3, 0, 0, 0, 0, map[string]byte{"amd64": 1, "arm64": 19}[arch]})
	copy(lead[10:75], fmt.Sprintf("nettoolbox-%s-%s", version, rpmRelease))
	lead[77], lead[79] = 1, 5 // Linux; checksums come as a header
	out.Write(lead)
	out.Write(sums.bytes(62))
	for out.Len()%8 != 0 {
		out.WriteByte(0)
	}
	out.Write(main)
	out.Write(payload.Bytes())
	return out.Bytes()
}

func pad4(b *bytes.Buffer) {
	for b.Len()%4 != 0 {
		b.WriteByte(0)
	}
}
