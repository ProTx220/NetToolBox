// airos-mock is a pretend airMAX radio for trying NetToolBox without one: airOS 8, or airOS 6 with --old.
// With --discovery it also answers Ubiquiti discovery on that UDP port (NetToolBox asks it when
// NTB_UBNT_TARGETS=127.0.0.1:<port>), for itself and for a few devices of other kinds.
//
//	go run ./cmd/airos-mock --port 20446 --discovery 20001
//	go run ./cmd/airos-mock --port 20447 --old --mode sta
package main

import (
	"flag"
	"fmt"
	"log"
	"net"
	"net/http/httptest"
	"time"

	"nettoolbox/internal/discovery"
	"nettoolbox/internal/drivers/airos/airostest"
)

func main() {
	port := flag.Int("port", 20446, "TCP port")
	user := flag.String("user", "ubnt", "user name")
	pass := flag.String("password", "ubnt", "password")
	name := flag.String("name", "roof-west", "host name")
	mode := flag.String("mode", "", "ap-ptmp, ap-ptp, sta-ptp, sta-ptmp; with --old: ap, sta")
	old := flag.Bool("old", false, "answer like airOS 6")
	bare := flag.Bool("bare", false, "with --old: without the pages for stations and byte counters")
	stations := flag.Int("stations", 12, "clients of the access point")
	udp := flag.Int("discovery", 0, "UDP port to answer discovery on (0 = none)")
	flag.Parse()

	s := &airostest.Server{User: *user, Password: *pass, Name: *name, Mode: *mode, Old: *old, Bare: *bare, Stations: *stations, Away: 40 * time.Second}
	ln, err := net.Listen("tcp", fmt.Sprintf("127.0.0.1:%d", *port))
	if err != nil {
		log.Fatal(err)
	}
	srv := httptest.NewUnstartedServer(s)
	_ = srv.Listener.Close()
	srv.Listener = ln
	srv.StartTLS()
	log.Printf("airOS on https://%s, login %s / %s", ln.Addr(), *user, *pass)
	if *udp != 0 {
		pc, err := net.ListenPacket("udp4", fmt.Sprintf("127.0.0.1:%d", *udp))
		if err != nil {
			log.Fatal(err)
		}
		log.Printf("discovery on udp %s", pc.LocalAddr())
		go func() {
			log.Fatal(discovery.RespondUbiquiti(pc, func() []discovery.Device {
				return []discovery.Device{
					{MAC: "80:2A:A8:64:A7:12", Identity: *name, Platform: "LOCO5AC", Board: "NanoStation 5AC loco", SSID: "roof-5g", IPv4: "127.0.0.1", UptimeSec: 262800, Image: "WA.ar934x.v8.7.17.48152.250620.2132"},
					{MAC: "80:2A:A8:64:A7:30", Identity: "barn", Platform: "LM5", Board: "NanoStation loco M5", SSID: "barn", IPv4: "10.20.30.9", UptimeSec: 86000, Image: "XM.ar7240.v6.3.16.33429.241004.1620"},
					{MAC: "74:AC:B9:00:02:01", Identity: "U6-Pro", Platform: "U6P", Board: "U6-Pro", IPv4: "10.10.0.20", UptimeSec: 7200, Image: "BZ.mt7622.v6.6.77"},
					{MAC: "74:AC:B9:00:00:01", Identity: "Office gateway", Platform: "UDMPRO", Board: "Dream Machine Pro", IPv4: "10.10.0.1", UptimeSec: 520000, Image: "UDMPRO.al324.v4.3.6"},
					{MAC: "04:18:D6:83:F8:EC", Identity: "edge", Platform: "ERLite-3", IPv4: "10.30.0.1", UptimeSec: 99000, Image: "EdgeRouter.ER-e100.v2.0.9"},
				}
			}))
		}()
	}
	select {}
}
