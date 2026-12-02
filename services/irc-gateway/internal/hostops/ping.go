package hostops

import (
	"net/netip"
	"regexp"
	"strings"
)

var dnsLabel = regexp.MustCompile(`^[A-Za-z0-9]([A-Za-z0-9-]{0,61}[A-Za-z0-9])?$`)

func pingTarget(target string) bool {
	if addr, err := netip.ParseAddr(target); err == nil {
		return addr.Zone() == "" && !addr.IsMulticast() && !addr.IsUnspecified()
	}
	name := strings.TrimSuffix(target, ".")
	if len(name) > 253 {
		return false
	}
	for _, label := range strings.Split(name, ".") {
		if !dnsLabel.MatchString(label) {
			return false
		}
	}
	return true
}
