package outbound

import (
	"context"
	"errors"
	"fmt"
	"net"
	"net/netip"
	"strconv"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	tscrypto "github.com/AFK-in-RL/tsubasa/crypto"
	"github.com/AFK-in-RL/tsubasa/ferry"
	"github.com/AFK-in-RL/tsubasa/netcfg"
	"github.com/AFK-in-RL/tsubasa/relay"
	"github.com/metacubex/mihomo/component/dialer"
	C "github.com/metacubex/mihomo/constant"
	"github.com/metacubex/mihomo/log"
)

type TsubasaOption struct {
	BasicOption
	Name       string `proxy:"name"`
	Server     string `proxy:"server"`
	Port       int    `proxy:"port"`
	Password   string `proxy:"password"`
	TunAddr    string `proxy:"tun-addr,omitempty"`
	TunMTU     int    `proxy:"tun-mtu,omitempty"`
	Transport  string `proxy:"transport,omitempty"`
	UDP        bool   `proxy:"udp,omitempty"`
	Streams    bool   `proxy:"streams,omitempty"`
	Preconnect bool   `proxy:"preconnect,omitempty"`
	FEC        bool   `proxy:"fec,omitempty"`
	Paths      int    `proxy:"paths,omitempty"`
	Obfs       string `proxy:"obfs,omitempty"`
	Look       string `proxy:"look,omitempty"`
	SNI        string `proxy:"sni,omitempty"`
	Via        string `proxy:"via,omitempty"`
	Also       string `proxy:"also,omitempty"`
}

type Tsubasa struct {
	*Base
	cfg          relay.Config
	local        []netip.Prefix
	serverPrefer C.DNSPrefer
	mtu          uint32
	streams      bool
	key          func() []byte
	ctx          context.Context
	cancel       context.CancelFunc
	preconnect   bool
	mu           sync.Mutex
	opening      *tsubasaOpening
	session      *tsubasaSession
	idle         *idleCloser
}

type tsubasaSession struct {
	packets *tsubasaPackets
	client  *relay.Client
	cancel  context.CancelFunc
}

// A cancelled speculative browser request must not interrupt the handshake
// another request (or an explicit warm-up) is still waiting for.
type tsubasaOpening struct {
	done    chan struct{}
	cancel  context.CancelFunc
	waiters int
	session *tsubasaSession
	err     error
}

func NewTsubasa(o TsubasaOption) (*Tsubasa, error) {
	if o.Name == "" || strings.TrimSpace(o.Server) == "" || o.Port < 1 || o.Port > 65535 || o.Password == "" {
		return nil, errors.New("tsubasa: name, server, valid port and password required")
	}
	if o.DialerProxy != "" || o.DialerForAPI != nil || o.Interface != "" || o.RoutingMark != 0 {
		return nil, errors.New("tsubasa: custom dialer, dialer-proxy, interface and routing-mark are unsupported")
	}
	if (o.Transport != "" && o.Transport != "udp") || o.Via != "" || o.Also != "" {
		return nil, errors.New("tsubasa: only direct UDP transport is supported")
	}
	if o.TunMTU == 0 {
		o.TunMTU = 1380
	}
	if o.TunMTU < 576 || o.TunMTU > 1452 {
		return nil, errors.New("tsubasa: tun-mtu must be between 576 and 1452")
	}
	if o.TunAddr == "" {
		o.TunAddr = "10.9.0.2/24"
	}
	v4, v6, err := netcfg.TunAddrs(o.TunAddr)
	if err != nil || !v4.IsValid() || !v4.Addr().IsGlobalUnicast() || (v4.Bits() < 31 && v4 == v4.Masked()) {
		return nil, errors.New("tsubasa: tun-addr needs the client's IPv4 CIDR, optionally followed by an IPv6 CIDR")
	}
	if o.Look != "" && o.SNI == "" {
		return nil, errors.New("tsubasa: look requires sni")
	}
	cfg := relay.Config{
		Transport: "udp", MaxWire: 1452, Paths: o.Paths, Reorder: true,
		Rests: o.Streams && o.Look == "quic",
		FEC:   relay.FECConfig{Enabled: o.FEC, MaxGen: 16, ResidualTarget: 0.001, HARQ: true},
		Look:  o.Look, LookName: o.SNI, Calibrate: true,
	}
	cfg.Calib.DiscoverMTU = true
	switch o.Obfs {
	case "", "none", "false":
	case "tls", "true":
		cfg.Obfs, cfg.ObfsPrefix = true, "tls"
	default:
		return nil, errors.New("tsubasa: obfs must be none or tls")
	}
	local := []netip.Prefix{v4}
	prefer := C.IPv4Only
	if v6.IsValid() {
		if !v6.Addr().IsGlobalUnicast() || o.TunMTU < 1280 {
			return nil, errors.New("tsubasa: invalid IPv6 address or MTU below 1280")
		}
		local = append(local, v6)
		prefer = C.IPv4Prefer
	}
	for _, addr := range local {
		cfg.Inner = append(cfg.Inner, netip.PrefixFrom(addr.Addr(), addr.Addr().BitLen()))
	}
	// Validate sizes without deriving a memory-intensive key just to list a node.
	check := cfg
	check.PSK = make([]byte, tscrypto.PSKSize)
	if err := check.Validate(); err != nil {
		return nil, fmt.Errorf("tsubasa: %w", err)
	}
	t := &Tsubasa{
		Base: NewBase(BaseOption{Name: o.Name, Addr: net.JoinHostPort(o.Server, strconv.Itoa(o.Port)),
			Type: C.Tsubasa, ProviderName: o.ProviderName, UDP: o.UDP, Prefer: prefer}),
		cfg: cfg, local: local, serverPrefer: o.IPVersion, mtu: uint32(o.TunMTU), streams: o.Streams,
		preconnect: o.Preconnect,
	}
	password := o.Password
	t.key = sync.OnceValue(func() []byte { return tscrypto.DerivePSK(password) })
	t.ctx, t.cancel = context.WithCancel(context.Background())
	idle := quicIdleTimeout
	if o.Preconnect && cfg.Rests {
		// Allow a resting QUIC session to outlive a short gap in browsing.
		// Explicit suspend, network change and CloseIdle still take priority.
		idle = 5 * time.Minute
	}
	t.idle = newIdleCloser(idle, t.disconnect)
	return t, nil
}

// Native streams never need a userspace IP stack. Publish one only on the
// first UDP socket or IP fallback. The relay reader sleeps until then.
type tsubasaPackets struct {
	once  sync.Once
	stop  sync.Once
	ready chan struct{}
	local []netip.Prefix
	mtu   uint32
	stack ipStack
	buf   []byte
	err   error
}

func (p *tsubasaPackets) device() (ipStack, error) {
	p.once.Do(func() {
		stack, err := newIPStack(IPStackOption{Mode: ipStackMips}, p.local, p.mtu)
		if err == nil {
			if err = stack.Start(); err != nil {
				_ = stack.Close()
			}
		}
		if err != nil {
			p.err = err
			return
		}
		p.stack = stack
		p.buf = make([]byte, 65536)
		close(p.ready)
	})
	return p.stack, p.err
}

func (p *tsubasaPackets) Close() error {
	var err error
	p.stop.Do(func() {
		p.once.Do(func() { p.err = net.ErrClosed })
		if p.stack != nil {
			err = p.stack.Close()
		} else {
			// An initialization failure must not spin the relay's packet reader.
			close(p.ready)
		}
	})
	return err
}

func (p *tsubasaPackets) ReadPacket() ([]byte, error) {
	<-p.ready
	if p.err != nil {
		return nil, p.err
	}
	var sizes [1]int
	n, err := p.stack.Read([][]byte{p.buf}, sizes[:], 0)
	if err != nil {
		return nil, err
	}
	if n == 0 {
		return nil, relay.ErrNoPacket
	}
	return p.buf[:sizes[0]], nil
}

func (p *tsubasaPackets) WritePacket(pkt []byte) error {
	select {
	case <-p.ready:
		if p.err != nil {
			return p.err
		}
	default:
		return nil // No local IP socket exists to receive this packet.
	}
	_, err := p.stack.Write([][]byte{pkt}, 0)
	return err
}

func (t *Tsubasa) connect(ctx context.Context) (*tsubasaSession, error) {
	for {
		if err := ctx.Err(); err != nil {
			return nil, err
		}
		t.mu.Lock()
		if t.ctx.Err() != nil {
			t.mu.Unlock()
			return nil, net.ErrClosed
		}
		if s := t.session; s != nil {
			t.mu.Unlock()
			return s, nil
		}
		a := t.opening
		if a == nil {
			start, cancel := context.WithTimeout(t.ctx, 15*time.Second)
			a = &tsubasaOpening{done: make(chan struct{}), cancel: cancel}
			t.opening = a
			go t.open(start, a)
		} else if a.waiters == 0 {
			// The last caller abandoned this attempt. Drain its wire first.
			t.mu.Unlock()
			select {
			case <-a.done:
				continue
			case <-ctx.Done():
				return nil, ctx.Err()
			}
		}
		a.waiters++
		t.mu.Unlock()
		select {
		case <-a.done:
			if err := ctx.Err(); err != nil {
				return nil, err
			}
			return a.session, a.err
		case <-ctx.Done():
			t.mu.Lock()
			if t.opening == a {
				a.waiters--
				if a.waiters == 0 {
					a.cancel()
				}
			}
			t.mu.Unlock()
			return nil, ctx.Err()
		}
	}
}

func (t *Tsubasa) open(start context.Context, a *tsubasaOpening) {
	defer a.cancel()
	s, err := t.handshake(start)
	t.mu.Lock()
	if s != nil && start.Err() != nil {
		// No live waiters, timeout, or shutdown raced with Start.
		t.mu.Unlock()
		s.close()
		s, err = nil, start.Err()
		t.mu.Lock()
	}
	t.session, t.opening = s, nil
	a.session, a.err = s, err
	close(a.done)
	t.mu.Unlock()
}

func (t *Tsubasa) handshake(start context.Context) (*tsubasaSession, error) {
	begin := time.Now()
	server, err := resolveUDPAddr(start, "udp", t.addr, t.serverPrefer)
	if err != nil {
		return nil, fmt.Errorf("tsubasa: resolve server: %w", err)
	}
	cfg := t.cfg
	cfg.PSK = t.key()
	// Mihomo's ICMPControl is a generic RawConn callback for sockets made
	// outside its dialer. It uses Android's protect hook, or re-evaluates
	// the desktop TUN interface and Linux routing mark on every UDP dial.
	cfg.Control = dialer.ICMPControl(server.AddrPort().Addr().Unmap())
	if err := start.Err(); err != nil {
		return nil, err
	}
	packets := &tsubasaPackets{ready: make(chan struct{}), local: t.local, mtu: t.mtu}
	client := relay.NewPacketClient(packets, []*net.UDPAddr{server}, cfg, 15*time.Second)
	run, end := context.WithCancel(t.ctx)
	s := &tsubasaSession{packets: packets, client: client, cancel: end}
	detach := context.AfterFunc(start, end)
	handshake := time.Now()
	err = client.Start(run)
	if !detach() || err != nil || run.Err() != nil {
		s.close()
		if start.Err() != nil {
			err = start.Err()
		} else if err == nil {
			err = net.ErrClosed
		}
		return nil, fmt.Errorf("tsubasa: handshake: %w", err)
	}
	mode := "ip"
	if t.streams && client.StreamsAvailable() {
		mode = "streams"
	}
	log.Infoln("[Tsubasa] session ready in %dms (handshake=%dms TCP=%s)",
		time.Since(begin).Milliseconds(), time.Since(handshake).Milliseconds(), mode)
	return s, nil
}

func (s *tsubasaSession) close() {
	s.cancel()
	_ = s.packets.Close() // unblock the packet reader before waiting for relay
	s.client.Wait()
}

func (t *Tsubasa) disconnect() {
	t.mu.Lock()
	s, a := t.session, t.opening
	t.session = nil
	if a != nil {
		a.cancel()
	}
	t.mu.Unlock()
	if a != nil {
		<-a.done
	}
	if s != nil {
		s.close()
	}
}

func (t *Tsubasa) Close() error {
	t.cancel()
	t.disconnect()
	return nil
}

func (t *Tsubasa) CloseIdle() { t.idle.closeIdle() }

// TsubasaPreconnector returns a warm-up function only for an opted-in node.
// The Android VPN owns the adapter throughout the operation. Parsing profiles
// and displaying available nodes never starts a connection.
func TsubasaPreconnector(adapter C.ProxyAdapter) func(context.Context) {
	if wrapped, ok := adapter.(*autoCloseProxyAdapter); ok {
		adapter = wrapped.ProxyAdapter
	}
	t, ok := adapter.(*Tsubasa)
	if !ok || !t.preconnect {
		return nil
	}
	return t.prewarm
}

func (t *Tsubasa) prewarm(ctx context.Context) {
	if ctx.Err() != nil {
		return
	}
	t.idle.acquire()
	_, err := t.connect(ctx)
	t.idle.release()
	if ctx.Err() != nil {
		t.CloseIdle()
	} else if err != nil {
		log.Debugln("[Tsubasa] preconnect failed, next request can retry")
	}
}

// DNS dials must be resolved up front even if stream negotiation falls back to IP.
func (t *Tsubasa) IsL3Protocol(*C.Metadata) bool { return true }

// Expose the upstream stream's wait facility to sing's ReadWaiter. An idle
// tunnel then waits without keeping a relay buffer or deadline helper alive.
type tsubasaStreamConn struct {
	net.Conn
	waiter ferry.Waiter
}

func (c *tsubasaStreamConn) ReadWithBuffer(get func(int) []byte) (int, error) {
	c.waiter.WaitRead()
	return c.Read(get(0))
}

func (c *tsubasaStreamConn) Upstream() any { return c.Conn }

// Trace only in debug mode. Opening a stream returns before the exit has
// connected to the target. The first reply includes that work and whatever
// the application sends first (typically a TLS ClientHello).
type tsubasaTraceConn struct {
	net.Conn
	mode      string
	opened    time.Time
	dial      time.Duration
	firstSend atomic.Int64
	reported  atomic.Bool
}

// Preserve CloseWrite through the debug layer without skipping the counters.
func (c *tsubasaTraceConn) Upstream() any { return c.Conn }

func (c *tsubasaTraceConn) Write(p []byte) (int, error) {
	if len(p) > 0 && c.firstSend.Load() == 0 {
		c.firstSend.CompareAndSwap(0, time.Since(c.opened).Nanoseconds()+1)
	}
	return c.Conn.Write(p)
}

func (c *tsubasaTraceConn) Read(p []byte) (int, error) {
	n, err := c.Conn.Read(p)
	if n > 0 && c.reported.CompareAndSwap(false, true) {
		if sent := c.firstSend.Load(); sent > 0 {
			wait := time.Since(c.opened) - time.Duration(sent-1)
			log.Debugln("[Tsubasa] TCP=%s dial=%dms first-reply=%dms", c.mode,
				c.dial.Milliseconds(), wait.Milliseconds())
		}
	}
	return n, err
}

func (t *Tsubasa) ResolveUDP(ctx context.Context, m *C.Metadata) error {
	if m.Resolved() || log.Level() != log.DEBUG {
		return t.Base.ResolveUDP(ctx, m)
	}
	start := time.Now()
	err := t.Base.ResolveUDP(ctx, m)
	log.Debugln("[Tsubasa] destination lookup=%dms ok=%t", time.Since(start).Milliseconds(), err == nil)
	return err
}

func (t *Tsubasa) DialContext(ctx context.Context, m *C.Metadata) (_ C.Conn, err error) {
	t.idle.acquire()
	defer func() {
		if err != nil {
			t.idle.release()
		}
	}()
	start := time.Now()
	s, err := t.connect(ctx)
	if err != nil {
		return nil, err
	}
	var conn net.Conn
	mode := "ip"
	if t.streams && s.client.StreamsAvailable() {
		conn, err = s.client.OpenStream(m.RemoteAddress())
		if err == nil {
			mode = "streams"
		} else if !errors.Is(err, relay.ErrNoStreams) {
			return nil, err
		}
	}
	// A session can change between checking its capabilities and OpenStream.
	// Match Yamabiko's fallback only when no stream was opened.
	if mode == "ip" {
		dst := *m
		if err = t.ResolveUDP(ctx, &dst); err == nil {
			var stack ipStack
			if stack, err = s.packets.device(); err == nil {
				conn, err = stack.DialTCP(ctx, "tcp", netip.AddrPort{}, dst.AddrPort())
			}
		}
	}
	if err != nil {
		return nil, err
	}
	waiter, _ := conn.(ferry.Waiter)
	if log.Level() == log.DEBUG {
		now := time.Now()
		conn = &tsubasaTraceConn{Conn: conn, mode: mode, opened: now, dial: now.Sub(start)}
	}
	conn = t.idle.trackConn(conn)
	if waiter != nil {
		conn = &tsubasaStreamConn{Conn: conn, waiter: waiter}
	}
	return NewConn(conn, t), nil
}

func (t *Tsubasa) ListenPacketContext(ctx context.Context, m *C.Metadata) (_ C.PacketConn, err error) {
	if !t.SupportUDP() {
		return nil, C.ErrNotSupport
	}
	if err := t.ResolveUDP(ctx, m); err != nil {
		return nil, err
	}
	t.idle.acquire()
	defer func() {
		if err != nil {
			t.idle.release()
		}
	}()
	s, err := t.connect(ctx)
	if err != nil {
		return nil, err
	}
	stack, err := s.packets.device()
	if err != nil {
		return nil, err
	}
	pc, err := stack.ListenUDP(ctx, "udp", netip.AddrPort{})
	if err != nil {
		return nil, err
	}
	// mipstack implements native packet deadlines even through idle tracking.
	return newPacketConn(t.idle.trackPacketConn(pc), t, true), nil
}
