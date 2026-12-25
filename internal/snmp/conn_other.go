//go:build !windows

package snmp

import "net"

func hearRefusal(net.Conn) {} // it is heard anyway
