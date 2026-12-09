package detect

import (
	"fmt"
	"net"
	"strconv"
	"time"
)

var Common = []int{3000, 8080, 4096, 8000, 5173, 5000, 3333, 11434, 4000}

func ParsePort(s string) (int, error) {
	p, err := strconv.Atoi(s)
	if err != nil || p < 1 || p > 65535 {
		return 0, fmt.Errorf("invalid port %q", s)
	}
	if !Open(p) {
		return 0, fmt.Errorf("nothing listening on 127.0.0.1:%d", p)
	}
	return p, nil
}

func ScanCommon() (int, error) {
	for _, p := range Common {
		if Open(p) {
			return p, nil
		}
	}
	return 0, fmt.Errorf("no common localhost port open (tried %v), pass port explicitly", Common)
}

func Open(port int) bool {
	for _, host := range []string{"127.0.0.1", "::1"} {
		if OpenOn(host, port) {
			return true
		}
	}
	return false
}

// OpenOn reports whether something accepts TCP on host:port.
func OpenOn(host string, port int) bool {
	c, err := net.DialTimeout("tcp", net.JoinHostPort(host, strconv.Itoa(port)), 300*time.Millisecond)
	if err != nil {
		return false
	}
	c.Close()
	return true
}

// LANIP returns the IPv4 the machine uses for its default route, falling
// back to the first usable private IPv4. Used by tier 4/5.
func LANIP() (string, error) {
	// UDP dial sends no packets; it only asks the OS which local address
	// would route to the internet, which skips WSL/Hyper-V/VPN adapters.
	if c, err := net.Dial("udp", "8.8.8.8:80"); err == nil {
		if ua, ok := c.LocalAddr().(*net.UDPAddr); ok {
			if v4 := ua.IP.To4(); v4 != nil && !ua.IP.IsLoopback() && !ua.IP.IsLinkLocalUnicast() && !isCGNAT(v4) {
				c.Close()
				return v4.String(), nil
			}
		}
		c.Close()
	}

	ifaces, err := net.Interfaces()
	if err != nil {
		return "", err
	}
	var fallback string
	for _, iface := range ifaces {
		if iface.Flags&net.FlagUp == 0 || iface.Flags&net.FlagLoopback != 0 {
			continue
		}
		addrs, err := iface.Addrs()
		if err != nil {
			continue
		}
		for _, a := range addrs {
			var ip net.IP
			switch v := a.(type) {
			case *net.IPNet:
				ip = v.IP
			case *net.IPAddr:
				ip = v.IP
			}
			if ip == nil || ip.IsLoopback() || ip.To4() == nil || ip.IsLinkLocalUnicast() || isCGNAT(ip) {
				continue
			}
			v4 := ip.To4().String()
			if isPrivateV4(ip) {
				return v4, nil
			}
			if fallback == "" {
				fallback = v4
			}
		}
	}
	if fallback != "" {
		return fallback, nil
	}
	return "", fmt.Errorf("no LAN IPv4 found (are you offline?)")
}

func isPrivateV4(ip net.IP) bool {
	ip = ip.To4()
	if ip == nil {
		return false
	}
	return ip[0] == 10 ||
		(ip[0] == 172 && ip[1] >= 16 && ip[1] <= 31) ||
		(ip[0] == 192 && ip[1] == 168)
}

// IsPrivate reports whether s is an RFC1918 IPv4 address.
func IsPrivate(s string) bool {
	ip := net.ParseIP(s)
	return ip != nil && isPrivateV4(ip)
}

// isCGNAT covers 100.64.0.0/10, which Tailscale uses. It is not a LAN
// address, so a phone on the same Wi-Fi cannot reach it.
func isCGNAT(ip net.IP) bool {
	ip = ip.To4()
	if ip == nil {
		return false
	}
	return ip[0] == 100 && ip[1] >= 64 && ip[1] <= 127
}
