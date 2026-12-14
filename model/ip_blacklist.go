package model

import (
	"net/netip"
	"strings"
	"unicode"

	"github.com/QuantumNous/new-api/common"
)

const manualIPBlacklistKey = "RegistrationIPBlacklist"

// Published together with the editable option under OptionMapRWMutex.
var manualIPBlacklist map[netip.Addr]struct{}

func parseIPBlacklist(raw string) (map[netip.Addr]struct{}, error) {
	entries := strings.FieldsFunc(raw, func(r rune) bool { return r == ',' || unicode.IsSpace(r) })
	blocked := make(map[netip.Addr]struct{}, len(entries))
	for _, entry := range entries {
		addr, err := netip.ParseAddr(entry)
		if err != nil || addr.Zone() != "" {
			return nil, common.NewMessage("Invalid IP blacklist. Enter IPv4 or IPv6 addresses separated by commas or whitespace.")
		}
		blocked[addr.Unmap()] = struct{}{}
	}
	return blocked, nil
}

func IPBlocked(clientIP string) bool {
	addr, err := netip.ParseAddr(clientIP)
	if err != nil {
		return false
	}
	common.OptionMapRWMutex.RLock()
	addr = addr.WithZone("").Unmap()
	_, blocked := manualIPBlacklist[addr]
	common.OptionMapRWMutex.RUnlock()
	return blocked || autoIPBlocked(addr.String())
}
