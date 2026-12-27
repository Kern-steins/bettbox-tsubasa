package main

import (
	"testing"

	"github.com/metacubex/mihomo/adapter/outbound"
	"github.com/metacubex/mihomo/config"
	C "github.com/metacubex/mihomo/constant"
	"github.com/metacubex/mihomo/tunnel"
)

func TestTsubasaMobileSelection(t *testing.T) {
	cfg, err := config.Parse([]byte(`
proxies:
  - {name: Cold, type: tsubasa, server: 127.0.0.1, port: 15300, password: local}
  - {name: Warm, type: tsubasa, server: 127.0.0.1, port: 15301, password: local, preconnect: true}
proxy-groups:
  - {name: Choice, type: select, proxies: [Warm, Cold, DIRECT]}
  - {name: Main, type: select, proxies: [Choice, DIRECT]}
  - {name: Other, type: select, proxies: [DIRECT, Warm]}
rules:
  - DOMAIN,unused.invalid,Other
  - MATCH,Main
`))
	if err != nil {
		t.Fatal(err)
	}
	for _, p := range cfg.Proxies {
		defer p.Close()
	}
	cfg.Proxies["GLOBAL"] = cfg.Proxies["Other"]
	for _, test := range []struct {
		mode  tunnel.TunnelMode
		group string
		want  bool
	}{
		{tunnel.Rule, "", true},
		{tunnel.Rule, "Main", true},
		{tunnel.Rule, "Choice", true},
		{tunnel.Rule, "Cold", false},
		{tunnel.Rule, "Other", false},
		{tunnel.Rule, "missing", false},
		{tunnel.Global, "Main", false},
		{tunnel.Direct, "Main", false},
	} {
		choice := tsubasaSelected(test.mode, test.group, cfg.Proxies, cfg.Rules)
		if (outbound.TsubasaPreconnector(choice) != nil) != test.want {
			t.Fatalf("wrong preconnect decision for mode %v, group %q", test.mode, test.group)
		}
	}
	if tsubasaSelected(tunnel.Rule, "", cfg.Proxies, nil) != nil {
		t.Error("a profile without a default must not be scanned for preconnect")
	}
	if cfg.Proxies["Warm"].Type() != C.Tsubasa {
		t.Error("wrong adapter")
	}
	var w tsubasaWarmup
	w.suspend(true)
	w.setVPN(true)
	w.update("Main", false)
	if w.selected != nil || w.cancel != nil {
		t.Fatal("scheduled preconnect while suspended")
	}
	w.setVPN(false)
	w.suspend(false)
	w.update("Main", false)
	if w.selected != nil || w.cancel != nil {
		t.Fatal("scheduled preconnect without an active VPN")
	}
}
