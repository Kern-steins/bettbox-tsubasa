package convert

import (
	"crypto/rand"
	"encoding/binary"
	"math/big"
	"net"
	"net/netip"
	"strconv"

	"github.com/AFK-in-RL/tsubasa/subscribe"
)

// A -multi link may contain a whole subnet. Pick once on import, reserving
// the network, the default gateway (.1) and broadcast addresses. A static
// per-device address in the profile is preferable on shared servers.
func tsubasaAddress(ip string) (string, bool) {
	p, err := netip.ParsePrefix(ip)
	if err != nil || !p.Addr().Is4() || p.Bits() >= 31 || p != p.Masked() {
		return ip, true
	}
	available := (int64(1) << (32 - p.Bits())) - 3
	offset, err := rand.Int(rand.Reader, big.NewInt(available))
	if err != nil {
		return "", false
	}
	raw := p.Addr().As4()
	binary.BigEndian.PutUint32(raw[:], binary.BigEndian.Uint32(raw[:])+2+uint32(offset.Int64()))
	return netip.PrefixFrom(netip.AddrFrom4(raw), p.Bits()).String(), true
}

func parseTsubasaShareLine(line string, names map[string]int) (map[string]any, bool) {
	n, err := subscribe.ParseURI(line)
	// Upstream parse errors can contain the entire link, including its password.
	if err != nil || n.Password == "" || n.Transport != "udp" || n.Via != "" || n.Also != "" {
		return nil, false
	}
	host, port, err := net.SplitHostPort(n.Server)
	if err != nil {
		return nil, false
	}
	pn, err := strconv.Atoi(port)
	if err != nil {
		return nil, false
	}
	addr, ok := tsubasaAddress(n.IP)
	if !ok {
		return nil, false
	}
	proxy := map[string]any{
		"type": "tsubasa", "name": uniqueName(names, n.Name),
		"server": host, "port": pn, "password": n.Password, "udp": true,
	}
	if addr != "" {
		proxy["tun-addr"] = addr
	}
	if n.Obfs {
		proxy["obfs"] = n.ObfsPrefix
	}
	if n.Look != "" {
		proxy["look"], proxy["sni"] = n.Look, n.SNI
	}
	return proxy, true
}
