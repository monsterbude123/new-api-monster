// Package realtimepipe pumps WebSocket frames bidirectionally between a
// downstream client connection and an upstream connection. It carries no
// protocol knowledge at all: a frame is an RFC 6455 opcode plus an opaque
// payload, and every protocol-specific behavior — frame rewriting, usage
// observation, synthesized error frames — is injected by the calling adaptor
// through the FramePolicy, UsageTap and ErrorFrame seams.
//
// The pipe tears the session down when either peer closes, when the context
// is canceled, when a guard trips, or when an injected hook rejects a frame.
// It never stops on the content of any frame, so relay protocols that keep a
// session alive past their terminal event keep working. Gateway-side
// failures are reported to the client through the injected error-frame
// builder before the sockets close.
package realtimepipe

import (
	"context"
	"errors"
	"fmt"
	"io"
	"sync"
	"sync/atomic"
	"time"

	"github.com/bytedance/gopkg/util/gopool"
	"github.com/gorilla/websocket"
)

// DefaultReadLimit caps a single frame payload on both directions when
// Guards.ReadLimit is not positive.
const DefaultReadLimit = 256 * 1024

// writeTimeout bounds every blocking socket write so a stalled peer can
// never hold a write mutex and wedge the teardown path.
const writeTimeout = 10 * time.Second

// Frame is one WebSocket data frame: the opcode and its payload. The pipe
// treats both as opaque values and never inspects the payload.
type Frame struct {
	Opcode  int
	Payload []byte
}

// FramePolicy inspects and optionally rewrites frames read from the client
// before they are forwarded upstream. It runs synchronously in the client
// read loop; returning an error rejects the frame, emits the synthesized
// gateway-error frame and tears the session down. The input payload must not
// be modified; return a replacement Frame instead.
type FramePolicy interface {
	OnClientFrame(frame Frame) (Frame, error)
}

// UsageTap observes frames read from the upstream connection. It runs
// synchronously in the upstream read loop before the frame is forwarded, so
// observation can never reject or alter a frame. Implementations must be
// safe for concurrent reads of their accumulated state.
type UsageTap interface {
	OnTargetFrame(frame Frame)
}

// Guards holds the connection guard thresholds. A zero duration disables a
// time guard, a non-positive byte limit disables that byte guard, and
// ReadLimit falls back to DefaultReadLimit.
type Guards struct {
	// ReadLimit caps one frame payload on both directions.
	ReadLimit int64
	// IdleTimeout closes the session when no frame arrives from either side
	// for this long.
	IdleTimeout time.Duration
	// MaxConnDuration caps the whole session lifetime.
	MaxConnDuration time.Duration
	// UpstreamByteLimit caps the total bytes forwarded client-to-upstream.
	UpstreamByteLimit int64
	// DownstreamByteLimit caps the total bytes forwarded upstream-to-client.
	DownstreamByteLimit int64
}

// Terminal guard failures. Adaptors map them onto their own error categories
// through Config.ErrorKind.
var (
	ErrIdleTimeout         = errors.New("idle timeout exceeded")
	ErrMaxDuration         = errors.New("max connection duration exceeded")
	ErrFrameTooLarge       = errors.New("frame size limit exceeded")
	ErrUpstreamByteLimit   = errors.New("upstream byte limit exceeded")
	ErrDownstreamByteLimit = errors.New("downstream byte limit exceeded")
)

// Clean-end markers: a peer-ended session or a canceled context ends the
// pipe without synthesizing an error frame for the client.
var (
	errClientClosed = errors.New("realtimepipe: client connection closed")
	errTargetClosed = errors.New("realtimepipe: upstream connection closed")
)

// Config wires one pipe session. Client and Target are required; every hook
// is optional.
type Config struct {
	// Client is the downstream (caller-facing) connection.
	Client *websocket.Conn
	// Target is the upstream connection.
	Target *websocket.Conn
	// Policy rewrites client frames before forwarding; nil forwards as-is.
	Policy FramePolicy
	// Tap observes upstream frames before forwarding; nil observes nothing.
	Tap UsageTap
	// ErrorFrame renders the synthesized gateway-error frame sent to the
	// client before teardown. kind is the adaptor's own error category;
	// detail is a client-safe message.
	ErrorFrame func(kind string, detail string) Frame
	// ErrorKind maps a pipe-internal failure to the adaptor's error category
	// handed to ErrorFrame. Peer closes and cancellation never emit.
	ErrorKind func(err error) string
	// Guards applies the connection guards.
	Guards Guards
}

// Pipe is one bidirectional session. Create it with New and drive it with
// Run; EmitGatewayError is the adaptor-facing failure seam.
type Pipe struct {
	cfg Config

	clientWriteMu sync.Mutex
	targetWriteMu sync.Mutex

	teardownOnce sync.Once
	done         chan struct{}
	termErr      error

	start        time.Time
	lastActivity atomic.Int64

	upBytes   int64
	downBytes int64
}

// New returns a pipe for cfg. Run drives it.
func New(cfg Config) *Pipe {
	return &Pipe{cfg: cfg, done: make(chan struct{})}
}

// EmitGatewayError sends the synthesized error frame for an adaptor-defined
// kind and detail, then tears the session down. Only the first shutdown call
// wins; Run reports nil after an emitted shutdown.
func (p *Pipe) EmitGatewayError(kind string, detail string) {
	p.shutdown(nil, true, func() Frame {
		if p.cfg.ErrorFrame == nil {
			return Frame{}
		}
		return p.cfg.ErrorFrame(kind, detail)
	})
}

// Run pumps frames in both directions until the session ends because either
// peer closed, the context was canceled, a guard tripped, or an injected
// hook rejected a frame. It returns the terminal error, or nil when the
// session ended cleanly (peer close, cancellation, adaptor-emitted shutdown).
func (p *Pipe) Run(ctx context.Context) error {
	if p.cfg.Client == nil || p.cfg.Target == nil {
		return errors.New("realtimepipe: client and target connections are required")
	}
	p.start = time.Now()
	p.lastActivity.Store(p.start.UnixNano())

	readLimit := p.cfg.Guards.ReadLimit
	if readLimit <= 0 {
		readLimit = DefaultReadLimit
	}
	p.cfg.Client.SetReadLimit(readLimit)
	p.cfg.Target.SetReadLimit(readLimit)

	gopool.Go(func() { p.clientLoop(ctx) })
	gopool.Go(func() { p.targetLoop(ctx) })
	gopool.Go(func() { p.guardLoop(ctx) })

	<-p.done
	switch {
	case p.termErr == nil,
		errors.Is(p.termErr, errClientClosed),
		errors.Is(p.termErr, errTargetClosed),
		errors.Is(p.termErr, context.Canceled):
		return nil
	default:
		return p.termErr
	}
}

// shutdown tears the session down exactly once. termErr is what Run reports
// (nil after an adaptor-emitted shutdown). emit controls whether the
// synthesized error frame is written first; buildFrame supplies it.
func (p *Pipe) shutdown(termErr error, emit bool, buildFrame func() Frame) {
	p.teardownOnce.Do(func() {
		p.termErr = termErr
		if emit && buildFrame != nil && p.cfg.ErrorFrame != nil {
			frame := buildFrame()
			_ = p.writeClient(frame.Opcode, frame.Payload)
		}
		p.closeBoth()
		close(p.done)
	})
}

// fail classifies err and tears the session down. Clean-end markers end the
// session silently; everything else emits the synthesized error frame using
// the injected kind mapping and error template.
func (p *Pipe) fail(err error) {
	if err == nil {
		return
	}
	emit := !errors.Is(err, errClientClosed) &&
		!errors.Is(err, errTargetClosed) &&
		!errors.Is(err, context.Canceled)
	p.shutdown(err, emit, func() Frame {
		kind := ""
		if p.cfg.ErrorKind != nil {
			kind = p.cfg.ErrorKind(err)
		}
		return p.cfg.ErrorFrame(kind, err.Error())
	})
}

// clientLoop pumps client frames upstream through the injected policy.
func (p *Pipe) clientLoop(ctx context.Context) {
	defer p.recoverLoop()
	for {
		select {
		case <-ctx.Done():
			return
		default:
		}
		frame, err := p.readFrame(p.cfg.Client)
		if err != nil {
			// The downstream is gone whatever the transport says; nothing
			// synthesized can reach it anymore.
			p.fail(fmt.Errorf("%w (%v)", errClientClosed, err))
			return
		}
		if p.cfg.Guards.UpstreamByteLimit > 0 {
			p.upBytes += int64(len(frame.Payload))
			if p.upBytes > p.cfg.Guards.UpstreamByteLimit {
				p.fail(ErrUpstreamByteLimit)
				return
			}
		}
		if p.cfg.Policy != nil {
			forwarded, err := p.cfg.Policy.OnClientFrame(frame)
			if err != nil {
				p.fail(err)
				return
			}
			frame = forwarded
		}
		if err := p.writeTarget(frame.Opcode, frame.Payload); err != nil {
			p.fail(fmt.Errorf("write to upstream failed: %w", err))
			return
		}
	}
}

// targetLoop pumps upstream frames to the client through the injected tap.
func (p *Pipe) targetLoop(ctx context.Context) {
	defer p.recoverLoop()
	for {
		select {
		case <-ctx.Done():
			return
		default:
		}
		frame, err := p.readFrame(p.cfg.Target)
		if err != nil {
			if isPeerClose(err) {
				// The upstream speaks its own protocol at the end of a
				// session, so a peer close passes through without a
				// synthesized gateway frame.
				p.fail(fmt.Errorf("%w (%v)", errTargetClosed, err))
			} else {
				p.fail(fmt.Errorf("read from upstream failed: %w", err))
			}
			return
		}
		if p.cfg.Guards.DownstreamByteLimit > 0 {
			p.downBytes += int64(len(frame.Payload))
			if p.downBytes > p.cfg.Guards.DownstreamByteLimit {
				p.fail(ErrDownstreamByteLimit)
				return
			}
		}
		if p.cfg.Tap != nil {
			p.cfg.Tap.OnTargetFrame(frame)
		}
		if err := p.writeClient(frame.Opcode, frame.Payload); err != nil {
			p.fail(fmt.Errorf("%w (%v)", errClientClosed, err))
			return
		}
	}
}

// guardLoop watches context cancellation and the time guards while the read
// loops block on their sockets.
func (p *Pipe) guardLoop(ctx context.Context) {
	ticker := time.NewTicker(guardTick(p.cfg.Guards))
	defer ticker.Stop()
	for {
		select {
		case <-ctx.Done():
			p.fail(context.Canceled)
			return
		case <-p.done:
			return
		case <-ticker.C:
			if p.cfg.Guards.MaxConnDuration > 0 && time.Since(p.start) >= p.cfg.Guards.MaxConnDuration {
				p.fail(ErrMaxDuration)
				return
			}
			if p.cfg.Guards.IdleTimeout > 0 && time.Since(time.Unix(0, p.lastActivity.Load())) >= p.cfg.Guards.IdleTimeout {
				p.fail(ErrIdleTimeout)
				return
			}
		}
	}
}

// guardTick picks the guard-check interval: fine enough to fire each guard
// within a quarter of its window, never spinning under 10ms.
func guardTick(guards Guards) time.Duration {
	interval := time.Duration(0)
	if guards.IdleTimeout > 0 {
		interval = guards.IdleTimeout / 4
	}
	if guards.MaxConnDuration > 0 {
		if d := guards.MaxConnDuration / 4; interval == 0 || d < interval {
			interval = d
		}
	}
	if interval <= 0 {
		interval = 250 * time.Millisecond
	}
	if interval < 10*time.Millisecond {
		interval = 10 * time.Millisecond
	}
	return interval
}

// recoverLoop converts an injected-hook panic into a terminal failure so the
// session always winds down instead of hanging.
func (p *Pipe) recoverLoop() {
	if r := recover(); r != nil {
		p.fail(fmt.Errorf("realtimepipe: internal error: %v", r))
	}
}

// readFrame reads one frame and records the activity timestamp.
func (p *Pipe) readFrame(conn *websocket.Conn) (Frame, error) {
	opcode, payload, err := conn.ReadMessage()
	if err != nil {
		return Frame{}, err
	}
	p.touch()
	return Frame{Opcode: opcode, Payload: payload}, nil
}

// isPeerClose reports whether err is a peer-initiated WebSocket close of the
// upstream socket (a real close frame, or the transport's plain EOF).
func isPeerClose(err error) bool {
	return websocket.IsCloseError(err,
		websocket.CloseNormalClosure,
		websocket.CloseGoingAway,
		websocket.CloseNoStatusReceived,
	) || errors.Is(err, io.EOF) || errors.Is(err, io.ErrUnexpectedEOF)
}

// touch records frame activity from either direction.
func (p *Pipe) touch() {
	p.lastActivity.Store(time.Now().UnixNano())
}

func (p *Pipe) writeClient(opcode int, payload []byte) error {
	p.clientWriteMu.Lock()
	defer p.clientWriteMu.Unlock()
	_ = p.cfg.Client.SetWriteDeadline(time.Now().Add(writeTimeout))
	return p.cfg.Client.WriteMessage(opcode, payload)
}

func (p *Pipe) writeTarget(opcode int, payload []byte) error {
	p.targetWriteMu.Lock()
	defer p.targetWriteMu.Unlock()
	_ = p.cfg.Target.SetWriteDeadline(time.Now().Add(writeTimeout))
	return p.cfg.Target.WriteMessage(opcode, payload)
}

// closeBoth says goodbye on both sockets before closing them. Best effort:
// by teardown time one side is usually already gone.
func (p *Pipe) closeBoth() {
	deadline := time.Now().Add(writeTimeout)
	closeMessage := websocket.FormatCloseMessage(websocket.CloseNormalClosure, "")
	_ = p.cfg.Client.WriteControl(websocket.CloseMessage, closeMessage, deadline)
	_ = p.cfg.Target.WriteControl(websocket.CloseMessage, closeMessage, deadline)
	_ = p.cfg.Client.Close()
	_ = p.cfg.Target.Close()
}
