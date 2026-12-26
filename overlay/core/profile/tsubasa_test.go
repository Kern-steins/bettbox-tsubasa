package profile

import (
	"encoding/base64"
	"os"
	"strings"
	"testing"

	"github.com/metacubex/mihomo/adapter"
	"github.com/metacubex/mihomo/config"
	C "github.com/metacubex/mihomo/constant"
)

func TestTsubasaExampleProfile(t *testing.T) {
	data, err := os.ReadFile("testdata/tsubasa.yaml")
	if err != nil {
		t.Fatal(err)
	}
	cfg, err := config.Parse(data)
	if err != nil {
		t.Fatal(err)
	}
	for _, proxy := range cfg.Proxies {
		defer proxy.Close()
	}
	group := cfg.Proxies["Proxy"]
	if group == nil || group.Type() != C.Selector || !group.SupportUDP() {
		t.Fatal("example group missing or UDP disabled")
	}
	selected := group.Unwrap(&C.Metadata{NetWork: C.TCP}, false)
	if selected == nil || selected.Type() != C.Tsubasa || len(cfg.Rules) != 1 || cfg.Rules[0].Adapter() != group.Name() {
		t.Fatal("example must route MATCH to Tsubasa via the selector")
	}
}

func TestTsubasaImports(t *testing.T) {
	const link = "tsubasa://a%3Ab%40c@vpn.example:15300?ip=10.9.0.8%2F24&obfs=tls#Test"
	for _, text := range []string{link, base64.StdEncoding.EncodeToString([]byte(link)),
		"proxies:\n  - {name: Test, type: tsubasa-tun, server: vpn.example, port: 15300, password: 'a:b@c', tun-addr: 10.9.0.8/24, obfs: tls}"} {
		nodes, invalid, err := parseNodes(text)
		if err != nil || invalid != 0 || len(nodes) != 1 {
			t.Fatalf("import: invalid=%d err=%v", invalid, err)
		}
		m := nodes[0]
		if m["password"] != "a:b@c" || m["tun-addr"] != "10.9.0.8/24" || m["name"] != "Test" || m["obfs"] != "tls" {
			t.Fatal("incorrect field conversion")
		}
		p, err := adapter.ParseProxy(m)
		if err != nil {
			t.Fatal(err)
		}
		if !p.SupportUDP() || p.Type() != C.Tsubasa || p.Type().String() != "Tsubasa" {
			t.Fatal("incorrect proxy registration")
		}
		_ = p.Close()
	}
}

func TestTsubasaRejectInvalidShare(t *testing.T) {
	for _, link := range []string{"tsubasa://redacted@example.com:99999",
		"tsubasa://redacted@example.com:15300?via=another", "tsubasa://redacted@example.com:15300?transport=faketcp"} {
		_, _, err := parseNodes(link)
		if err == nil || strings.Contains(err.Error(), "redacted") {
			t.Fatal("invalid share link accepted or credential disclosed")
		}
	}
}
