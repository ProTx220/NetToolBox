// Package netx holds what every driver needs for talking to devices on the network: a dialer that keeps
// away from cloud metadata addresses, and short sentences for network errors.
package netx

import (
	"errors"
	"io"
	"net"
	"net/netip"
	"slices"
	"strings"
	"syscall"
	"time"
)

// Dialer refuses cloud metadata addresses: in server mode, device addresses come from users.
func Dialer() *net.Dialer {
	return &net.Dialer{
		Timeout:   5 * time.Second,
		KeepAlive: 30 * time.Second,
		Control: func(_, address string, _ syscall.RawConn) error {
			host, _, _ := net.SplitHostPort(address)
			if ip := net.ParseIP(host); ip != nil && isMetadata(ip) {
				return errors.New("address not allowed")
			}
			return nil
		},
	}
}

func isMetadata(ip net.IP) bool {
	return ip.Equal(net.IPv4(169, 254, 169, 254)) || ip.Equal(net.ParseIP("fd00:ec2::254"))
}

// isErrno matches a socket error on Unix (errno) and on Windows (Winsock code).
func IsErrno(err error, unix syscall.Errno, winsock uintptr) bool {
	if errors.Is(err, unix) {
		return true
	}
	var en syscall.Errno
	return errors.As(err, &en) && uintptr(en) == winsock
}

func Short(err error) string {
	var ne net.Error
	switch {
	case errors.As(err, &ne) && ne.Timeout():
		return "timed out"
	case IsErrno(err, syscall.ECONNREFUSED, 10061): // WSAECONNREFUSED
		return "connection refused"
	case IsErrno(err, syscall.EHOSTUNREACH, 10065), IsErrno(err, syscall.ENETUNREACH, 10051):
		return "no route to the device"
	case IsErrno(err, syscall.ECONNRESET, 10054):
		return "connection reset"
	case errors.Is(err, io.EOF), errors.Is(err, io.ErrUnexpectedEOF):
		return "the device closed the connection"
	}
	var dnsErr *net.DNSError
	if errors.As(err, &dnsErr) {
		return "unknown host name " + dnsErr.Name
	}
	var certErr interface{ Unwrap() error }
	if strings.Contains(err.Error(), "certificate") && errors.As(err, &certErr) {
		return "the certificate is not trusted (turn off “Check the certificate” for a self-signed one)"
	}
	var oe *net.OpError
	if errors.As(err, &oe) && oe.Err != nil {
		return oe.Err.Error()
	}
	return err.Error()
}

var shared = []netip.Prefix{netip.MustParsePrefix("100.64.0.0/10"), netip.MustParsePrefix("198.18.0.0/15"),
	netip.MustParsePrefix("192.0.0.0/24"), netip.MustParsePrefix("0.0.0.0/8"), netip.MustParsePrefix("240.0.0.0/4")}

// Public: the internet can send something to this address. Providers' shared addresses (100.64/10) are not.
func Public(a netip.Addr) bool {
	a = a.Unmap()
	return a.IsValid() && a.IsGlobalUnicast() && !a.IsPrivate() &&
		!slices.ContainsFunc(shared, func(p netip.Prefix) bool { return p.Contains(a) }) &&
		(a.Is4() || a.As16()[0]>>5 == 1) // 2000::/3
}
