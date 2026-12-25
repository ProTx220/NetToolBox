package snmp

import (
	"net"
	"unsafe"

	"golang.org/x/sys/windows"
)

// hearRefusal: Go tells Windows to keep quiet about closed ports (SIO_UDP_CONNRESET). Here the difference between
// "nothing listens" and "no answer" is worth knowing.
func hearRefusal(c net.Conn) {
	u, ok := c.(*net.UDPConn)
	if !ok {
		return
	}
	raw, err := u.SyscallConn()
	if err != nil {
		return
	}
	const connReset = 0x9800000c
	_ = raw.Control(func(fd uintptr) {
		on, n := uint32(1), uint32(0)
		_ = windows.WSAIoctl(windows.Handle(fd), connReset, (*byte)(unsafe.Pointer(&on)), 4, nil, 0, &n, nil, 0)
	})
}
