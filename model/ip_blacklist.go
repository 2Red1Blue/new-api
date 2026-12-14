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

// Both lists are published by replacement. A page uses the same immutable
// snapshot for its address badges and its historical login matches.
type ipBlockSnapshot struct {
	manual    map[netip.Addr]struct{}
	automatic map[string]LoginIPBlock
}

func currentIPBlocks() ipBlockSnapshot {
	common.OptionMapRWMutex.RLock()
	blocks := ipBlockSnapshot{manual: manualIPBlacklist}
	common.OptionMapRWMutex.RUnlock()
	if current := loginIPs.blocked.Load(); current != nil {
		blocks.automatic = *current
	}
	return blocks
}

func (blocks ipBlockSnapshot) match(raw string) (string, bool) {
	addr, err := netip.ParseAddr(raw)
	if err != nil {
		return "", false
	}
	addr = addr.WithZone("").Unmap()
	ip := addr.String()
	_, manual := blocks.manual[addr]
	_, automatic := blocks.automatic[ip]
	return ip, manual || automatic
}

func IPBlocked(clientIP string) bool {
	_, blocked := currentIPBlocks().match(clientIP)
	return blocked
}
