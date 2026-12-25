// routeros-mock is a pretend MikroTik router for trying NetToolBox without one: it answers the RouterOS
// API like RouterOS 7 on an RB5009 (or RouterOS 6 with --v6). With --mndp it also answers MNDP discovery
// probes on that UDP port (NetToolBox asks it when NTB_MNDP_TARGETS=127.0.0.1:<port>).
//
//	go run ./cmd/routeros-mock --port 20000 --count 200      a fleet
//	go run ./cmd/routeros-mock --count 40 --spread          the same with SSH, for bulk commands
//	go run ./cmd/routeros-mock --port 21000 --office        a small network for the map
//	go run ./cmd/routeros-mock --port 8728 --user admin --password admin --mndp 15678
package main

import (
	"flag"
	"fmt"
	"log"
	"net"
	"time"

	"nettoolbox/internal/discovery"
	"nettoolbox/internal/drivers/routeros/rostest"
)

func main() {
	port := flag.Int("port", 8728, "TCP port of the API")
	user := flag.String("user", "admin", "user name")
	pass := flag.String("password", "admin", "password")
	identity := flag.String("identity", "MikroTik", "router name (/system/identity)")
	v6 := flag.Bool("v6", false, "answer like RouterOS 6")
	uptime := flag.Duration("uptime", 9*24*time.Hour+4*time.Hour, "uptime at the start")
	mndp := flag.Int("mndp", 0, "UDP port to answer MNDP discovery on (0 = none)")
	mac := flag.String("mac", "48:A9:8A:10:00:02", "MAC address MNDP gives")
	count := flag.Int("count", 1, "this many routers, on ports from --port up, named <identity>-001 ... (a fleet to try lists with)")
	spread := flag.Bool("spread", false, "with --count: every router on an address of its own, 127.0.1.1 ..., with SSH on port 22")
	office := flag.Bool("office", false, "six routers of one network that hear each other, on ports from --port up (for the map)")
	flag.StringVar(&rostest.LatestVersion, "latest", rostest.LatestVersion, "the version the update server offers")
	flag.Parse()
	if *spread {
		log.Fatal(serveSpread(*count, *port, *user, *pass, *identity, *v6, *uptime))
	}

	if *office {
		for i, srv := range rostest.Office(*user, *pass, *uptime) {
			ln, err := net.Listen("tcp", fmt.Sprintf("127.0.0.1:%d", *port+i))
			if err != nil {
				log.Fatal(err)
			}
			log.Printf("%s on %s", srv.Name(), ln.Addr())
			go func() { log.Fatal(srv.Serve(ln)) }()
		}
		select {}
	}

	for i := 1; i < *count; i++ {
		ln, err := net.Listen("tcp", fmt.Sprintf("127.0.0.1:%d", *port+i))
		if err != nil {
			log.Fatal(err)
		}
		srv := &rostest.Server{User: *user, Password: *pass, V6: *v6, Identity: fmt.Sprintf("%s-%03d", *identity, i+1),
			Uptime: *uptime + time.Duration(i)*7*time.Hour}
		go func() { log.Fatal(srv.Serve(ln)) }()
	}
	if *count > 1 {
		*identity += "-001"
	}
	ln, err := net.Listen("tcp", fmt.Sprintf("127.0.0.1:%d", *port))
	if err != nil {
		log.Fatal(err)
	}
	log.Printf("RouterOS API on %s, login %s / %s", ln.Addr(), *user, *pass)
	srv := &rostest.Server{User: *user, Password: *pass, V6: *v6, Identity: *identity, Uptime: *uptime}
	if *mndp != 0 {
		pc, err := net.ListenPacket("udp4", fmt.Sprintf("127.0.0.1:%d", *mndp))
		if err != nil {
			log.Fatal(err)
		}
		log.Printf("MNDP on udp %s", pc.LocalAddr())
		begun := time.Now()
		version := "7.16.1 (stable)"
		if *v6 {
			version = "6.49.17 (long-term)"
		}
		go discovery.Respond(pc, func() discovery.Device {
			return discovery.Device{MAC: *mac, Identity: srv.Name(), Version: version, Platform: "MikroTik",
				Board: "RB5009UG+S+", SoftwareID: "HD40-87A8", Interface: "bridge", IPv4: "127.0.0.1",
				UptimeSec: int64((*uptime + time.Since(begun)).Seconds())}
		})
	}
	log.Fatal(srv.Serve(ln))
}
