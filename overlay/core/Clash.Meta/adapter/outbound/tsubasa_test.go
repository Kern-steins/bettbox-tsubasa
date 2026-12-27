package outbound

import (
	"context"
	"errors"
	"io"
	"net"
	"net/netip"
	"regexp"
	"strings"
	"sync/atomic"
	"syscall"
	"testing"
	"time"

	tscrypto "github.com/AFK-in-RL/tsubasa/crypto"
	"github.com/AFK-in-RL/tsubasa/relay"
	"github.com/metacubex/mihomo/component/dialer"
	C "github.com/metacubex/mihomo/constant"
	"github.com/metacubex/mihomo/log"
	"github.com/metacubex/sing/common"
	"github.com/metacubex/sing/common/bufio"
	"github.com/metacubex/sing/common/network"
)

func tsubasaSocket(t *testing.T) *net.UDPConn {
	t.Helper()
	c, err := net.ListenUDP("udp4", &net.UDPAddr{IP: net.IPv4(127, 0, 0, 1)})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = c.Close() })
	return c
}

func tsubasaOptions(c *net.UDPConn) TsubasaOption {
	return TsubasaOption{Name: "Test", Server: "127.0.0.1", Port: c.LocalAddr().(*net.UDPAddr).Port,
		Password: "local-integration-test-only", TunAddr: "10.9.0.2/24", UDP: true, Streams: true, FEC: true}
}

// Route the server's decrypted IP packets through a second userspace stack.
// Nothing here needs root, a host TUN, a public server or real credentials.
func tsubasaEchoStack(t *testing.T, ctx context.Context, upstream *net.UDPConn, target netip.AddrPort) {
	t.Helper()
	stack, err := newIPStack(IPStackOption{Mode: ipStackMips}, []netip.Prefix{netip.PrefixFrom(target.Addr(), 24)}, 1380)
	if err != nil {
		t.Fatal(err)
	}
	if err := stack.Start(); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = stack.Close() })
	tcp, err := stack.ListenTCP(ctx, "tcp", target)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = tcp.Close() })
	udp, err := stack.ListenUDP(ctx, "udp", target)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = udp.Close() })
	go func() {
		conn, err := tcp.Accept()
		if err == nil {
			defer conn.Close()
			_, _ = io.Copy(conn, conn)
		}
	}()
	go func() {
		buf := make([]byte, 2048)
		for {
			n, addr, err := udp.ReadFrom(buf)
			if err != nil {
				return
			}
			if _, err := udp.WriteTo(buf[:n], addr); err != nil {
				return
			}
		}
	}()
	var peer atomic.Pointer[net.UDPAddr]
	go func() {
		buf := make([]byte, 65536)
		for {
			n, from, err := upstream.ReadFromUDP(buf)
			if err != nil {
				return
			}
			peer.Store(from)
			if _, err := stack.Write([][]byte{buf[:n]}, 0); err != nil {
				return
			}
		}
	}()
	go func() {
		packets := tsubasaPackets{stack: stack, buf: make([]byte, 65536), ready: make(chan struct{})}
		close(packets.ready)
		for {
			pkt, err := packets.ReadPacket()
			if err != nil {
				return
			}
			if to := peer.Load(); to != nil {
				if _, err := upstream.WriteToUDP(pkt, to); err != nil {
					return
				}
			}
		}
	}()
}

type tsubasaTestFinder struct {
	calls atomic.Int32
}

func (f *tsubasaTestFinder) FindInterfaceName(dest netip.Addr) string {
	if dest == netip.MustParseAddr("127.0.0.1") {
		f.calls.Add(1)
	}
	return ""
}

func TestTsubasaTunnel(t *testing.T) {
	for _, streams := range []bool{false, true} {
		name := "packet"
		if streams {
			name = "stream"
		}
		t.Run(name, func(t *testing.T) {
			wire, upstream := tsubasaSocket(t), tsubasaSocket(t)
			ctx, cancel := context.WithTimeout(context.Background(), 15*time.Second)
			defer cancel()
			target := netip.MustParseAddrPort("10.9.0.1:18080")
			tsubasaEchoStack(t, ctx, upstream, target)
			opt := tsubasaOptions(wire)
			if streams {
				// Match the 312.25 server's default -link settings. The share
				// URI carries obfs, but does not encode the server's FEC flag.
				opt.Obfs, opt.FEC = "tls", false
			}
			var streamed atomic.Bool
			cfg := relay.Config{PSK: tscrypto.DerivePSK(opt.Password), MaxWire: 1452, Streams: streams,
				FEC: relay.FECConfig{Enabled: true, HARQ: true, MaxGen: 16},
				Dial: func(ctx context.Context, network, addr string) (net.Conn, error) {
					if network != "tcp" || (addr != "echo.invalid:18080" && addr != "second.invalid:18080") {
						return nil, errors.New("unexpected destination")
					}
					streamed.Store(true)
					client, server := net.Pipe()
					go func() { defer server.Close(); _, _ = io.Copy(server, server) }()
					return client, nil
				},
			}
			srv := relay.NewServer(wire, upstream.LocalAddr().(*net.UDPAddr), cfg)
			done := make(chan error, 1)
			go func() { done <- srv.Run(ctx) }()
			defer func() {
				cancel()
				if err := <-done; err != nil && !errors.Is(err, context.Canceled) {
					t.Errorf("server: %v", err)
				}
			}()
			var protected atomic.Int32
			hook := dialer.DefaultSocketHook
			finder := &tsubasaTestFinder{}
			oldFinder := dialer.DefaultInterfaceFinder.Swap(finder)
			defer dialer.DefaultInterfaceFinder.Store(oldFinder)
			oldInterface := dialer.DefaultInterface.Swap("")
			defer dialer.DefaultInterface.Store(oldInterface)
			dialer.DefaultSocketHook = nil
			if !streams {
				dialer.DefaultSocketHook = func(network, addr string, c syscall.RawConn) error {
					protected.Add(1)
					return nil
				}
			}
			defer func() { dialer.DefaultSocketHook = hook }()
			p, err := NewTsubasa(opt)
			if err != nil {
				t.Fatal(err)
			}
			defer p.Close()
			m := &C.Metadata{NetWork: C.TCP, DstIP: target.Addr(), DstPort: target.Port()}
			if streams {
				m.Host, m.DstIP = "echo.invalid", netip.Addr{}
				defer log.SetLevel(log.Level())
				log.SetLevel(log.DEBUG)
			}
			events := log.Subscribe()
			defer log.UnSubscribe(events)
			first, end := context.WithCancel(ctx)
			conn, err := p.DialContext(first, m)
			end()
			if err != nil {
				t.Fatal(err)
			}
			defer conn.Close()
			p.CloseIdle() // must not close active sockets
			_ = conn.SetDeadline(time.Now().Add(5 * time.Second))
			if _, err := conn.Write([]byte("test")); err != nil {
				t.Fatal(err)
			}
			b := make([]byte, 4)
			if _, err := io.ReadFull(conn, b); err != nil || string(b) != "test" || streamed.Load() != streams {
				t.Fatalf("TCP reply=%q streamed=%v err=%v", b, streamed.Load(), err)
			}
			if !streams && (protected.Load() == 0 || finder.calls.Load() != 0) {
				t.Fatal("Android socket protection must take precedence over interface lookup")
			}
			if streams && finder.calls.Load() == 0 {
				t.Fatal("desktop wire socket skipped Mihomo TUN interface lookup")
			}
			// Diagnostics must contain only durations and mode, never a host,
			// node name, credentials or data from the stream.
			mode := "ip"
			if streams {
				mode = "streams"
			}
			ready := regexp.MustCompile(`^\[Tsubasa\] session ready in [0-9]+ms \(handshake=[0-9]+ms TCP=` + mode + `\)$`)
			reply := regexp.MustCompile(`^\[Tsubasa\] TCP=streams dial=[0-9]+ms first-reply=[0-9]+ms$`)
			for needReady, needReply := true, streams; needReady || needReply; {
				select {
				case event := <-events:
					switch {
					case ready.MatchString(event.Payload):
						needReady = false
					case reply.MatchString(event.Payload):
						needReply = false
					case strings.HasPrefix(event.Payload, "[Tsubasa]"):
						t.Fatal("unexpected Tsubasa event format")
					}
				case <-ctx.Done():
					t.Fatal("missing Tsubasa timing")
				}
			}
			if streams {
				// A different domain must open another stream on the same tunnel.
				firstSession := p.session
				select {
				case <-firstSession.packets.ready:
					t.Fatal("native stream started the fallback stack")
				default:
				}
				if _, ok := common.Cast[network.WriteCloser](conn); !ok {
					t.Fatal("debug tracing lost CloseWrite")
				}
				waiter, ok := bufio.CreateReadWaiter(conn)
				if !ok || waiter.InitializeReadWaiter(network.ReadWaitOptions{MTU: 4096, FrontHeadroom: 4, RearHeadroom: 4}) {
					t.Fatal("stream did not provide a read waiter")
				}
				if _, err := conn.Write([]byte("a")); err != nil {
					t.Fatal(err)
				}
				buf, err := waiter.WaitReadBuffer()
				if err != nil {
					t.Fatal(err)
				}
				if string(buf.Bytes()) != "a" || buf.Start() < 4 || buf.FreeLen() < 4 {
					t.Fatal("invalid stream buffer or headroom")
				}
				buf.Release()
				second := *m
				second.Host = "second.invalid"
				next, err := p.DialContext(ctx, &second)
				if err != nil {
					t.Fatal(err)
				}
				defer next.Close()
				_ = next.SetDeadline(time.Now().Add(5 * time.Second))
				if _, err = next.Write([]byte("next")); err != nil {
					t.Fatal(err)
				}
				if _, err = io.ReadFull(next, b); err != nil || string(b) != "next" || p.session != firstSession {
					t.Fatalf("second domain failed to reuse the tunnel: %v", err)
				}
				_ = next.Close()
				// Several requests arriving together must share the same tunnel.
				results := make(chan error, 8)
				for range cap(results) {
					go func() {
						s, err := p.connect(ctx)
						if err == nil && s != firstSession {
							err = errors.New("unexpected second Tsubasa session")
						}
						results <- err
					}()
				}
				for range cap(results) {
					if err := <-results; err != nil {
						t.Fatal(err)
					}
				}
			}
			u := &C.Metadata{NetWork: C.UDP, DstIP: target.Addr(), DstPort: target.Port()}
			pc, err := p.ListenPacketContext(ctx, u)
			if err != nil {
				t.Fatal(err)
			}
			defer pc.Close()
			_ = pc.SetReadDeadline(time.Now().Add(10 * time.Millisecond))
			if _, _, err := pc.ReadFrom(b); err == nil {
				t.Fatal("missing UDP deadline")
			} else if timeout, ok := err.(net.Error); !ok || !timeout.Timeout() {
				t.Fatalf("not a UDP timeout: %v", err)
			}
			_ = pc.SetDeadline(time.Now().Add(5 * time.Second))
			if _, err := pc.WriteTo([]byte("ping"), u.UDPAddr()); err != nil {
				t.Fatal(err)
			}
			n, addr, err := pc.ReadFrom(b)
			if err != nil || n != 4 || string(b) != "ping" || addr.String() != target.String() {
				t.Fatalf("UDP reply=%q from=%v err=%v", b, addr, err)
			}
			_ = conn.Close()
			_ = pc.Close()
			p.CloseIdle()
			if p.session != nil {
				t.Fatal("session not released")
			}
			_ = p.Close()
			if _, err := p.DialContext(ctx, m); err == nil {
				t.Fatal("closed proxy reopened")
			}
		})
	}
}

func TestTsubasaCancelAndValidate(t *testing.T) {
	o := tsubasaOptions(tsubasaSocket(t))
	p, err := NewTsubasa(o)
	if err != nil {
		t.Fatal(err)
	}
	defer p.Close()
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	if _, err := p.connect(ctx); !errors.Is(err, context.Canceled) {
		t.Fatalf("cancel: %v", err)
	}
	for _, modify := range []func(*TsubasaOption){
		func(o *TsubasaOption) { o.Port = 65536 }, func(o *TsubasaOption) { o.Password = "" },
		func(o *TsubasaOption) { o.TunAddr = "10.9.0.0/24" }, func(o *TsubasaOption) { o.Paths = -1 },
		func(o *TsubasaOption) { o.DialerProxy = "other" }, func(o *TsubasaOption) { o.Look = "quic" },
		func(o *TsubasaOption) { o.Transport = "faketcp" }, func(o *TsubasaOption) { o.TunMTU = -1 },
	} {
		bad := o
		modify(&bad)
		if _, err := NewTsubasa(bad); err == nil {
			t.Error("accepted invalid config")
		}
	}
}
