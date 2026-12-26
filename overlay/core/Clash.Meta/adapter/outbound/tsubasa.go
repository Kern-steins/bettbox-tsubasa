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
	"github.com/AFK-in-RL/tsubasa/netcfg"
	"github.com/AFK-in-RL/tsubasa/relay"
	"github.com/metacubex/mihomo/component/dialer"
	C "github.com/metacubex/mihomo/constant"
	"github.com/metacubex/mihomo/log"
	"golang.org/x/sync/semaphore"
)

type TsubasaOption struct {
	BasicOption
	Name      string `proxy:"name"`
	Server    string `proxy:"server"`
	Port      int    `proxy:"port"`
	Password  string `proxy:"password"`
	TunAddr   string `proxy:"tun-addr,omitempty"`
	TunMTU    int    `proxy:"tun-mtu,omitempty"`
	Transport string `proxy:"transport,omitempty"`
	UDP       bool   `proxy:"udp,omitempty"`
	Streams   bool   `proxy:"streams,omitempty"`
	FEC       bool   `proxy:"fec,omitempty"`
	Paths     int    `proxy:"paths,omitempty"`
	Obfs      string `proxy:"obfs,omitempty"`
	Look      string `proxy:"look,omitempty"`
	SNI       string `proxy:"sni,omitempty"`
	Via       string `proxy:"via,omitempty"`
	Also      string `proxy:"also,omitempty"`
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
	gate         *semaphore.Weighted
	session      *tsubasaSession
	idle         *idleCloser
}

type tsubasaSession struct {
	stack  ipStack
	client *relay.Client
	cancel context.CancelFunc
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
		FEC:  relay.FECConfig{Enabled: o.FEC, MaxGen: 16, ResidualTarget: 0.001, HARQ: true},
		Look: o.Look, LookName: o.SNI, Calibrate: true,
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
		gate: semaphore.NewWeighted(1),
	}
	password := o.Password
	t.key = sync.OnceValue(func() []byte { return tscrypto.DerivePSK(password) })
	t.ctx, t.cancel = context.WithCancel(context.Background())
	t.idle = newIdleCloser(quicIdleTimeout, t.disconnect)
	return t, nil
}

// A single reader in relay consumes packets emitted by Mihomo's userspace IP
// stack. No second Android VpnService or privileged TUN device is needed.
type tsubasaPackets struct {
	ipStack
	buf []byte
}

func (p *tsubasaPackets) ReadPacket() ([]byte, error) {
	var sizes [1]int
	n, err := p.Read([][]byte{p.buf}, sizes[:], 0)
	if err != nil {
		return nil, err
	}
	if n == 0 {
		return nil, relay.ErrNoPacket
	}
	return p.buf[:sizes[0]], nil
}

func (p *tsubasaPackets) WritePacket(pkt []byte) error {
	_, err := p.Write([][]byte{pkt}, 0)
	return err
}

// Start retries until canceled. Limit the first handshake, but do not attach
// a shared session to the lifetime of the first URL test or application dial.
func (t *Tsubasa) connect(ctx context.Context) (*tsubasaSession, error) {
	start, cancel := context.WithTimeout(ctx, 15*time.Second)
	defer cancel()
	stop := context.AfterFunc(t.ctx, cancel)
	defer stop()
	if err := t.gate.Acquire(start, 1); err != nil {
		return nil, err
	}
	defer t.gate.Release(1)
	if t.ctx.Err() != nil {
		return nil, net.ErrClosed
	}
	if t.session != nil {
		return t.session, nil
	}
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
	stack, err := newIPStack(IPStackOption{Mode: ipStackMips}, t.local, t.mtu)
	if err != nil {
		return nil, err
	}
	if err := stack.Start(); err != nil {
		_ = stack.Close()
		return nil, err
	}
	packets := &tsubasaPackets{ipStack: stack, buf: make([]byte, 65536)}
	client := relay.NewPacketClient(packets, []*net.UDPAddr{server}, cfg, 15*time.Second)
	run, end := context.WithCancel(t.ctx)
	s := &tsubasaSession{stack: stack, client: client, cancel: end}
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
	t.session = s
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
	_ = s.stack.Close() // unblock the packet reader before waiting for relay
	s.client.Wait()
}

func (t *Tsubasa) disconnect() {
	_ = t.gate.Acquire(context.Background(), 1)
	defer t.gate.Release(1)
	if t.session != nil {
		t.session.close()
		t.session = nil
	}
}

func (t *Tsubasa) Close() error {
	t.cancel()
	t.disconnect()
	return nil
}

func (t *Tsubasa) CloseIdle() { t.idle.closeIdle() }

// DNS dials must be resolved up front even if stream negotiation falls back to IP.
func (t *Tsubasa) IsL3Protocol(*C.Metadata) bool { return true }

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
			conn, err = s.stack.DialTCP(ctx, "tcp", netip.AddrPort{}, dst.AddrPort())
		}
	}
	if err != nil {
		return nil, err
	}
	if log.Level() == log.DEBUG {
		now := time.Now()
		conn = &tsubasaTraceConn{Conn: conn, mode: mode, opened: now, dial: now.Sub(start)}
	}
	return NewConn(t.idle.trackConn(conn), t), nil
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
	pc, err := s.stack.ListenUDP(ctx, "udp", netip.AddrPort{})
	if err != nil {
		return nil, err
	}
	return NewPacketConn(t.idle.trackPacketConn(pc), t), nil
}
