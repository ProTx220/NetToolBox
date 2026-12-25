// snmp-mock is a few pretend devices with SNMP for trying NetToolBox without them: a switch (v2c, v3), a Linux
// server (v2c, v3) and an old printer (v1), each on a port of its own, and at an address of its own too
// (127.0.2.1 and on): a trap is told by the address it comes from.
//
//	go run ./cmd/snmp-mock --port 21161 --traps 127.0.0.1:162
package main

import (
	"cmp"
	"flag"
	"fmt"
	"log"
	"math/rand/v2"
	"net"
	"net/http"
	"strconv"
	"time"

	"nettoolbox/internal/snmp"
	"nettoolbox/internal/snmp/snmptest"
)

func number(s string) int { n, _ := strconv.Atoi(s); return n }

func main() {
	port := flag.Int("port", 21161, "UDP port of the first; the others follow")
	community := flag.String("community", "public", "community")
	user := flag.String("user", "monitor", "user of v3")
	auth := flag.String("auth", "mock-signature", "signature password of v3 (SHA)")
	priv := flag.String("priv", "mock-encryption", "encryption password of v3 (AES)")
	traps := flag.String("traps", "127.0.0.1:162", "where the traps go")
	flag.Parse()

	users := []snmp.Security{{User: *user, Auth: "SHA", AuthPassword: *auth, Priv: "AES", PrivPassword: *priv}}
	devices := []*snmptest.Device{
		snmptest.Switch("sw-rack2", "192.168.88.2",
			snmptest.Peer{Port: 1, Name: "gw-office", MAC: "48:A9:8A:00:00:01", Remote: "ether2", Address: "192.168.88.1", About: "MikroTik RouterOS 7.24.5", Caps: 0x28, CDP: true},
			snmptest.Peer{Port: 2, Name: "ap-hall", MAC: "78:8A:20:11:22:33", Remote: "eth0", Address: "192.168.88.20", About: "U6-Pro", Caps: 0x30}),
		snmptest.Host("backup", "192.168.88.30"),
		snmptest.Printer("BRN3055C1"),
	}
	agents := make([]*snmptest.Agent, len(devices))
	for i, d := range devices {
		a := &snmptest.Agent{Community: *community, Users: users, Objects: d.Objects, EngineID: []byte{0x80, 0, 0x1f, 0x88, 4, 'm', 'o', 'c', 'k', byte('0' + i)}}
		if i == 2 {
			a.Users, a.NoBulk = nil, true
		}
		pc, err := net.ListenPacket("udp4", fmt.Sprintf("127.0.0.1:%d", *port+i))
		if err != nil {
			log.Fatal(err)
		}
		agents[i] = a
		go a.Serve(pc)
		if pc, err = net.ListenPacket("udp4", fmt.Sprintf("127.0.2.%d:%d", i+1, *port+i)); err != nil {
			log.Fatal(err)
		}
		go a.Serve(pc)
	}
	// GET /mock/off?n=1&back=1 on the same number over TCP: the n-th device stops answering; /mock/reboot?n=1.
	which := func(r *http.Request) int {
		n := 1
		_, _ = fmt.Sscan(r.FormValue("n"), &n)
		return max(1, min(n, len(devices))) - 1
	}
	http.HandleFunc("/mock/off", func(w http.ResponseWriter, r *http.Request) { agents[which(r)].Silence(r.FormValue("back") == "") })
	http.HandleFunc("/mock/reboot", func(w http.ResponseWriter, r *http.Request) {
		devices[which(r)].Boot(5 * time.Second)
		agents[which(r)].Restart()
	})
	// GET /mock/trap?n=1&kind=down&port=1: down, up, start, login, text; &v3=1 as the user of v3 (or &user=); &inform=1.
	// down and up change the port too, unless &lie=1.
	http.HandleFunc("/mock/trap", func(w http.ResponseWriter, r *http.Request) {
		i := which(r)
		n := 1
		_, _ = fmt.Sscan(r.FormValue("port"), &n)
		var pdu snmp.PDU
		send := func(oid string, binds ...snmp.Bind) {
			pdu = snmp.NewTrap(snmp.TrapV2, rand.Int32(), oid, 100, binds...)
		}
		switch kind := r.FormValue("kind"); kind {
		case "down", "up":
			oid, state := snmp.LinkDown, 2
			if kind == "up" {
				oid, state = snmp.LinkUp, 1
			}
			row := devices[i].Row(n)
			if r.FormValue("lie") == "" {
				devices[i].Link(row, kind == "up")
			}
			const t = "1.3.6.1.2.1.2.2.1."
			send(oid, snmp.Bind{OID: t + "1." + row, Value: snmptest.Int(number(row))}, snmp.Bind{OID: t + "7." + row, Value: snmptest.Int(1)}, snmp.Bind{OID: t + "8." + row, Value: snmptest.Int(state)})
		case "start":
			send(snmp.ColdStart)
		case "login":
			send(snmp.AuthFailure, snmp.Bind{OID: "1.3.6.1.4.1.9.2.1.5.0", Value: snmptest.IP("192.168.88.66")})
		default:
			send("1.3.6.1.4.1.318.0.5", snmp.Bind{OID: "1.3.6.1.4.1.318.2.3.3.0", Value: snmptest.Text("On battery power in response to an input power problem.")})
		}
		m := &snmp.Message{Version: snmp.V2c, Community: *community, PDU: pdu}
		var k *snmp.Keys
		if r.FormValue("v3") != "" {
			m = &snmp.Message{Version: snmp.V3, ID: 1, Flags: 3, EngineID: agents[i].EngineID, ContextEngine: agents[i].EngineID, Boots: 3, Time: 100, User: cmp.Or(r.FormValue("user"), *user), PDU: pdu}
			k = users[0].Keys(agents[i].EngineID)
		}
		if r.FormValue("inform") != "" {
			m.PDU.Kind = snmp.Inform
		}
		b, err := m.Encode(k)
		if err != nil {
			http.Error(w, err.Error(), 400)
			return
		}
		to, err := net.ResolveUDPAddr("udp4", *traps)
		if err != nil {
			http.Error(w, err.Error(), 400)
			return
		}
		c, err := net.DialUDP("udp4", &net.UDPAddr{IP: net.IPv4(127, 0, 2, byte(i+1))}, to)
		if err != nil {
			http.Error(w, err.Error(), 400)
			return
		}
		defer c.Close()
		_, _ = c.Write(b)
		if m.PDU.Kind == snmp.Inform {
			_ = c.SetReadDeadline(time.Now().Add(time.Second))
			_, err := c.Read(make([]byte, 1500))
			fmt.Fprintln(w, "answered:", err == nil)
		}
	})
	log.Printf("switch, server and printer on UDP 127.0.0.1:%d to %d", *port, *port+2)
	// Windows keeps some TCP ports for itself: then there is no /mock.
	log.Print(http.ListenAndServe(fmt.Sprintf("127.0.0.1:%d", *port), nil))
	select {}
}
