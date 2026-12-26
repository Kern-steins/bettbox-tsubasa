package convert

import (
	"net/netip"
	"testing"
)

func TestTsubasaSubscription(t *testing.T) {
	const raw = "tsubasa://test@vpn.example:15300?ip=10.9.0.0%2F24#Mobile\n" +
		"tsubasa://test@[2001:db8::1]:15300?ip=10.9.0.10%2F24#Mobile"
	nodes, err := ConvertsV2Ray([]byte(raw))
	if err != nil || len(nodes) != 2 || nodes[1]["name"] == nodes[0]["name"] {
		t.Fatalf("subscription: %v", err)
	}
	p := netip.MustParsePrefix(nodes[0]["tun-addr"].(string))
	if p.Masked().String() != "10.9.0.0/24" || p.Addr().As4()[3] < 2 || p.Addr().As4()[3] == 255 {
		t.Fatal("invalid address for -multi")
	}
	if nodes[1]["server"] != "2001:db8::1" || nodes[1]["tun-addr"] != "10.9.0.10/24" {
		t.Fatal("unexpected address conversion")
	}
}
