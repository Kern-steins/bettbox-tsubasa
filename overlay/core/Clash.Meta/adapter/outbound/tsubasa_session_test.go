package outbound

import (
	"context"
	"errors"
	"io"
	"net"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	tscrypto "github.com/AFK-in-RL/tsubasa/crypto"
	"github.com/AFK-in-RL/tsubasa/relay"
	C "github.com/metacubex/mihomo/constant"
)

func tsubasaLocalStreams(t *testing.T) (*Tsubasa, context.Context) {
	t.Helper()
	wire, local := tsubasaSocket(t), tsubasaSocket(t)
	ctx, cancel := context.WithTimeout(context.Background(), 20*time.Second)
	t.Cleanup(cancel)
	opt := tsubasaOptions(wire)
	opt.Look, opt.SNI, opt.Preconnect = "quic", "www.example.org", true
	server := relay.NewServer(wire, local.LocalAddr().(*net.UDPAddr), relay.Config{
		PSK: tscrypto.DerivePSK(opt.Password), MaxWire: 1452, Streams: true,
		LookTarget: local.LocalAddr().String(), // Keep all traffic on loopback.
		FEC:        relay.FECConfig{Enabled: true, MaxGen: 16, HARQ: true},
		Dial: func(ctx context.Context, network, addr string) (net.Conn, error) {
			client, echo := net.Pipe()
			go func() { defer echo.Close(); _, _ = io.Copy(echo, echo) }()
			return client, nil
		},
	})
	done := make(chan error, 1)
	go func() { done <- server.Run(ctx) }()
	t.Cleanup(func() {
		cancel()
		if err := <-done; err != nil && !errors.Is(err, context.Canceled) {
			t.Errorf("local relay: %v", err)
		}
	})
	p, err := NewTsubasa(opt)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = p.Close() })
	return p, ctx
}

func TestTsubasaPrewarm(t *testing.T) {
	p, ctx := tsubasaLocalStreams(t)
	if !p.cfg.Rests || p.idle.timeout != 5*time.Minute || p.session != nil {
		t.Fatal("wrong resting policy or eager dial during import")
	}
	wrapped := NewAutoCloseProxyAdapter(p)
	defer wrapped.Close()
	warm := TsubasaPreconnector(wrapped)
	if warm == nil {
		t.Fatal("explicit opt-in lost under proxy wrapper")
	}
	warm(ctx)
	session := p.session
	if session == nil || !session.client.StreamsAvailable() || session.client.StreamsOpen() != 0 {
		t.Fatal("preconnect must establish a tunnel without a target stream")
	}
	conn, err := p.DialContext(ctx, &C.Metadata{NetWork: C.TCP, Host: "test.invalid", DstPort: 443})
	if err != nil {
		t.Fatal(err)
	}
	if p.session != session || session.packets.stack != nil {
		t.Fatal("unexpected cold dial or IP stack")
	}
	_ = conn.Close()
	p.CloseIdle()
	if p.session != nil {
		t.Fatal("explicit idle cleanup must override the longer timeout")
	}
	plain, err := NewTsubasa(tsubasaOptions(tsubasaSocket(t)))
	if err != nil {
		t.Fatal(err)
	}
	defer plain.Close()
	if TsubasaPreconnector(plain) != nil || plain.cfg.Rests || plain.idle.timeout != quicIdleTimeout {
		t.Fatal("unexpected background behavior for a default node")
	}
}

func TestTsubasaSharedColdStart(t *testing.T) {
	p, ctx := tsubasaLocalStreams(t)
	waiting, release := make(chan struct{}), make(chan struct{})
	var unblock sync.Once
	defer unblock.Do(func() { close(release) })
	key := p.key
	var starts atomic.Int32
	p.key = func() []byte {
		if starts.Add(1) == 1 {
			close(waiting)
			<-release
		}
		return key()
	}
	leader, cancel := context.WithCancel(ctx)
	defer cancel()
	first := make(chan error, 1)
	go func() { _, err := p.connect(leader); first <- err }()
	select {
	case <-waiting:
	case <-ctx.Done():
		t.Fatal("first request never entered handshake")
	}
	const count = 8
	results := make(chan *tsubasaSession, count)
	for range count {
		go func() { s, _ := p.connect(ctx); results <- s }()
	}
	for {
		p.mu.Lock()
		joined := p.opening != nil && p.opening.waiters == count+1
		p.mu.Unlock()
		if joined {
			break
		}
		select {
		case <-ctx.Done():
			t.Fatal("concurrent requests did not join")
		case <-time.After(time.Millisecond):
		}
	}
	cancel()
	select {
	case err := <-first:
		if !errors.Is(err, context.Canceled) {
			t.Fatal("leader did not cancel")
		}
	case <-ctx.Done():
		t.Fatal("cancellation blocked behind the handshake")
	}
	unblock.Do(func() { close(release) })
	var shared *tsubasaSession
	for range count {
		select {
		case s := <-results:
			if s == nil || shared != nil && shared != s {
				t.Fatal("cold start not shared")
			}
			shared = s
		case <-ctx.Done():
			t.Fatal("waiters timed out")
		}
	}
	if starts.Load() != 1 {
		t.Fatal("abandoned leader restarted a shared handshake")
	}
}

func TestTsubasaCloseBeforePackets(t *testing.T) {
	p := &tsubasaPackets{ready: make(chan struct{})}
	done := make(chan error, 1)
	go func() { _, err := p.ReadPacket(); done <- err }()
	_ = p.Close()
	_ = p.Close()
	select {
	case err := <-done:
		if !errors.Is(err, net.ErrClosed) {
			t.Fatal(err)
		}
	case <-time.After(time.Second):
		t.Fatal("reader leaked before IP stack startup")
	}
	if _, err := p.device(); !errors.Is(err, net.ErrClosed) {
		t.Fatal("closed device started")
	}
}
