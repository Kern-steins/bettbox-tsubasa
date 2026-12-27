package main

import (
	"context"
	"sync"

	"github.com/metacubex/mihomo/adapter/outbound"
	C "github.com/metacubex/mihomo/constant"
	"github.com/metacubex/mihomo/tunnel"
)

// Only the Android hook that has already installed VpnService.protect turns
// this on. A reload, suspend or stopped VPN invalidates queued selections.
var mobileTsubasa tsubasaWarmup

type tsubasaWarmup struct {
	mu          sync.Mutex
	vpn, paused bool
	generation  uint64
	selected    C.ProxyAdapter
	cancel      context.CancelFunc
}

// Follow only an explicit selection or the default route. Never evaluate
// a URL test, load balancer or every proxy from a subscription in advance.
func tsubasaSelected(mode tunnel.TunnelMode, group string, proxies map[string]C.Proxy, rules []C.Rule) C.ProxyAdapter {
	switch mode {
	case tunnel.Global:
		group = "GLOBAL"
	case tunnel.Rule:
		if group == "" {
			for _, rule := range rules {
				if rule.RuleType() == C.MATCH {
					group = rule.Adapter()
					break
				}
			}
		}
	default:
		return nil
	}
	p := proxies[group]
	for depth := 0; p != nil && depth < 16; depth++ {
		switch p.Type() {
		case C.Tsubasa:
			return p.Adapter()
		case C.Selector:
			p = p.Unwrap(&C.Metadata{NetWork: C.TCP}, false)
		default:
			return nil
		}
	}
	return nil
}

func (w *tsubasaWarmup) clearLocked() {
	if w.cancel != nil {
		w.cancel()
		w.cancel = nil
	}
	if closer, ok := w.selected.(outbound.IdleCloser); ok {
		closer.CloseIdle()
	}
	w.selected = nil
}

func (w *tsubasaWarmup) setVPN(active bool) {
	w.mu.Lock()
	defer w.mu.Unlock()
	w.vpn = active
	w.scheduleLocked("", true)
}

func (w *tsubasaWarmup) suspend(paused bool) {
	w.mu.Lock()
	defer w.mu.Unlock()
	w.paused = paused
	w.scheduleLocked("", true)
}

func (w *tsubasaWarmup) update(group string, reset bool) {
	w.mu.Lock()
	defer w.mu.Unlock()
	w.scheduleLocked(group, reset)
}

func (w *tsubasaWarmup) scheduleLocked(group string, reset bool) {
	w.generation++
	if reset || !w.vpn || w.paused {
		w.clearLocked()
	}
	if !w.vpn || w.paused {
		return
	}
	go w.prepare(w.generation, group)
}

func (w *tsubasaWarmup) prepare(generation uint64, group string) {
	// read settings under the same lock as setupConfig and handleChangeProxy,
	// but never wait for the network under that lock.
	runLock.Lock()
	node := tsubasaSelected(tunnel.Mode(), group, tunnel.Proxies(), tunnel.Rules())
	runLock.Unlock()
	w.mu.Lock()
	if w.generation != generation || node == w.selected {
		w.mu.Unlock()
		return
	}
	w.clearLocked()
	warm := outbound.TsubasaPreconnector(node)
	if warm == nil {
		w.mu.Unlock()
		return
	}
	ctx, cancel := context.WithCancel(context.Background())
	w.selected, w.cancel = node, cancel
	w.mu.Unlock()
	warm(ctx)
}
