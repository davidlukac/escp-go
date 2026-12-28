package escp

import (
	"context"
	"errors"
	"fmt"
	"net"
	"os"
	"sync"
	"syscall"
	"time"

	"github.com/davidlukac/escp-go/internal/wire"
	"github.com/davidlukac/escp-go/model"
)

// datagramConn is the part of the UDP socket that the client uses. It is a *net.UDPConn; tests wrap
// one to make a read fail.
type datagramConn interface {
	ReadFromUDP(b []byte) (int, *net.UDPAddr, error)
	WriteToUDP(b []byte, addr *net.UDPAddr) (int, error)
	SetReadDeadline(t time.Time) error
	LocalAddr() net.Addr
	Close() error
}

var _ datagramConn = (*net.UDPConn)(nil)

// errSilent is what recv reports when no acceptable reply arrived before the deadline (or the
// call was canceled): the retry logic's cue, never returned to a caller.
var errSilent = errors.New("escp: no reply yet")

// errWSAConnReset is the Windows socket error WSAECONNRESET (10054). An unconnected UDP socket reports
// it from a read after a datagram it sent was answered with ICMP "port unreachable"; it says
// nothing about the reply being waited for (Go issue 5834). Linux and macOS report the same ICMP
// message as ECONNREFUSED to a connected socket, which this one is not; it is skipped here as well,
// so that a later change of the socket cannot turn a notice into a failure.
const errWSAConnReset syscall.Errno = 10054

// icmpNoise reports whether a read error is only that notice of an earlier send, and the read
// should go on.
func icmpNoise(err error) bool {
	return errors.Is(err, syscall.ECONNREFUSED) || errors.Is(err, errWSAConnReset)
}

// maxDatagram is the receive buffer size; ESCP packets are well below it.
const maxDatagram = 4096

// maxFragmentedReply bounds a reply reassembled from fragments. The largest real
// one is the configuration file (a few KiB); the cap keeps a misbehaving or
// spoofed sender from growing the buffer until the deadline.
const maxFragmentedReply = 64 << 10

// maxFragmentPackets bounds the number of packets of one fragmented reply, whatever they carry:
// the configuration file is two, and a packet without the wanted TLV adds no bytes, so the byte
// cap alone would not end a sender that never stops.
const maxFragmentPackets = 64

type reply struct {
	op   byte
	err  ReplyCode
	tlvs []wire.TLV
	// fragment is non-zero when more packets of the same reply follow.
	fragment uint16
}

func (r reply) tlv(t wire.TLVType) ([]byte, bool) {
	for _, x := range r.tlvs {
		if x.Type == t {
			return x.Value, true
		}
	}
	return nil, false
}

// joined is the values of every TLV of the given type in the packet, one after the other.
func (r reply) joined(t wire.TLVType) ([]byte, bool) {
	var out []byte
	found := false
	for _, x := range r.tlvs {
		if x.Type == t {
			out, found = append(out, x.Value...), true
		}
	}
	return out, found
}

func (c *Client) encrypt(b []byte, static bool) []byte {
	if static || c.session == nil {
		return wire.RC4Static(b)
	}
	return wire.RC4Session(b, c.session)
}

func (c *Client) decrypt(b []byte) []byte {
	if p := wire.RC4Static(b); wire.LooksLikeHeader(p) {
		return p
	}
	if c.session != nil {
		return wire.RC4Session(b, c.session)
	}
	return wire.RC4Static(b)
}

// accept decides whether a datagram is the reply to the request in flight: it
// must come from the switch, decode to a valid packet, echo the current
// sequence number and not be our own broadcast discovery coming back.
func (c *Client) accept(from *net.UDPAddr, data []byte) (reply, bool) {
	// c.alsoFrom == nil is required, not redundant: net.IP(nil).Equal(net.IP(nil)) is true, so a source with
	// no address would match an absent second address (TestAcceptTakesAReplyFromTheSwitchAndFromTheAddressItIsMovingTo).
	if !from.IP.Equal(c.dest.IP) && (c.alsoFrom == nil || !from.IP.Equal(c.alsoFrom)) {
		return reply{}, false
	}
	h, t, err := wire.Unmarshal(c.decrypt(data))
	if err != nil || h.Seq != c.seq || h.Op == wire.OpDiscovery {
		return reply{}, false
	}
	if !c.ident.judge(model.MAC(h.SwitchMAC), from.IP) {
		// the address answers, but it is another device: judge remembered it, exchange says so
		return reply{}, false
	}
	return reply{op: h.Op, err: ReplyCode(h.ErrCode), tlvs: t, fragment: h.Fragment}, true
}

// recv reads packets until one is an acceptable reply to the current request. It returns errSilent
// when the deadline passes first (or the call is canceled), the WrongSwitchError when another
// device answers in place of the switch (waiting longer or resending will not change that), and a
// read error of the socket itself as it is: a failing socket is not a silent switch.
func (c *Client) recv(ctx context.Context, deadline time.Time) (reply, error) {
	buf := make([]byte, maxDatagram)
	for c.now().Before(deadline) && ctx.Err() == nil {
		_ = c.conn.SetReadDeadline(deadline)
		n, from, err := c.conn.ReadFromUDP(buf)
		switch {
		case errors.Is(err, os.ErrDeadlineExceeded):
			return reply{}, errSilent
		case err != nil && icmpNoise(err):
			continue
		case err != nil:
			return reply{}, fmt.Errorf("escp: receive: %w", err)
		}
		if rep, ok := c.accept(from, buf[:n]); ok {
			return rep, nil
		}
		if wrong := c.ident.wrongDevice(); wrong != nil {
			return reply{}, wrong
		}
	}
	return reply{}, errSilent
}

// interruptOnDone makes a read that is waiting for a reply return when ctx is done, instead of
// after the attempt's timeout. The returned function undoes it; call it when the exchange ends.
// Callers hold c.mu and have opened the socket.
//
// The interrupt runs in its own goroutine and may start after the exchange has ended, when the
// next call is already waiting with a deadline of its own: it must not cut that one short. The
// returned function therefore waits for a running interrupt and disarms a late one.
func (c *Client) interruptOnDone(ctx context.Context) func() {
	conn := c.conn // the function may run after Close has dropped the field
	var mu sync.Mutex
	finished := false
	stop := context.AfterFunc(ctx, func() {
		mu.Lock()
		defer mu.Unlock()
		if !finished {
			_ = conn.SetReadDeadline(time.Now())
		}
	})
	return func() {
		stop()
		mu.Lock()
		finished = true
		mu.Unlock()
	}
}

// expired reports why the call must stop: the context was canceled, or its
// deadline has passed. The socket deadline equals the context deadline and can
// fire slightly before the context's own timer does, so the deadline is
// compared directly instead of waiting for ctx.Err() to catch up.
func expired(ctx context.Context) error {
	if err := ctx.Err(); err != nil {
		return err
	}
	if dl, ok := ctx.Deadline(); ok && !time.Now().Before(dl) {
		return context.DeadlineExceeded
	}
	return nil
}

// attemptDeadline is the end of the current attempt: the per-attempt timeout,
// capped by the context deadline.
func (c *Client) attemptDeadline(ctx context.Context) time.Time {
	deadline := time.Now().Add(c.cfg.Timeout)
	if dl, ok := ctx.Deadline(); ok && dl.Before(deadline) {
		return dl
	}
	return deadline
}

// drainWait is how long discard waits for a datagram that is not there: the last, empty read.
const drainWait = time.Millisecond

// drainMinWait is the least a read must have waited for its timeout to count as the end of the
// drain. Go's poller looks at the deadline before it looks at the socket, so a read that starts
// after its deadline (the goroutine was not scheduled for longer than drainWait) times out at once
// even though a datagram is queued. Such a timeout waited for nothing; a timeout that proves the
// socket empty is one the read sat through, which takes about drainWait. The rule narrows the
// window and does not close it: a hold-up after the clock read and before the poller's check
// (the entry into ReadFromUDP, the read lock, the check itself) is not seen. Closing it takes a
// read that never consults a deadline (a non-blocking recvfrom through RawConn) or a second,
// confirming read, which doubles the cost of an empty drain.
const drainMinWait = drainWait / 2

// maxDiscarded bounds discard, so a sender that never stops cannot hold a request back. A read
// whose timeout proved nothing counts toward the bound like one that returned a datagram.
const maxDiscarded = 64

// discard drops the datagrams already waiting in the socket. A request has not been sent yet, so
// nothing that has arrived can be its reply: it is a late reply to an earlier request or to a
// discovery, or a reply meant for another client, which share the port (see PROTOCOL.md). Left in
// the buffer, one that carries the number the request is about to use would be taken for its reply.
//
// The drain ends at the first read that waited out its timeout, at a read error that is more than
// ICMP noise (a closed socket among them; noise is skipped, as recv does, and counts toward the
// bound), when ctx ends (the exchange's context, so Close and a cancellation end it too) and after
// maxDiscarded reads. An early stop for ctx is not reported here: send looks at ctx again before it
// writes, so a call canceled or closed during the drain sends nothing.
func (c *Client) discard(ctx context.Context) {
	buf := make([]byte, maxDatagram)
	for range maxDiscarded {
		if ctx.Err() != nil {
			return
		}
		_ = c.conn.SetReadDeadline(c.now().Add(drainWait))
		began := c.now() // after the deadline is set, so a goroutine held up in between shows as a short wait
		_, _, err := c.conn.ReadFromUDP(buf)
		switch {
		case err == nil, icmpNoise(err):
		case !errors.Is(err, os.ErrDeadlineExceeded) || c.now().Sub(began) >= drainMinWait:
			return
		}
	}
}

// notWrittenError marks an error that send returns for a request it refused before the write (see
// send). It matches what it wraps (ErrInvalid for a size refusal, the context's error for a call that
// ended) and reads as it does. It exists only between send and its callers, which take the mark off
// (writtenAfter, exchangeFragments): no error a method of Client returns carries it.
type notWrittenError struct{ err error }

func (e *notWrittenError) Error() string { return e.err.Error() }
func (e *notWrittenError) Unwrap() error { return e.err }

// notWritten marks err as a refusal before the write; nil and an error already marked stay as they are.
func notWritten(err error) error {
	if err == nil || isNotWritten(err) {
		return err
	}
	return &notWrittenError{err}
}

// isNotWritten reports whether err itself (not an error it was joined with) carries the mark.
func isNotWritten(err error) bool {
	_, ok := err.(*notWrittenError) //nolint:errorlint // the mark is looked for on the error itself: a joined or wrapped error may hold a request that was written
	return ok
}

// unmarked is err without the mark, for the places that know a request was written already.
func unmarked(err error) error {
	if n, ok := err.(*notWrittenError); ok { //nolint:errorlint // the mark is on the error itself
		return n.err
	}
	return err
}

// writtenAfter is what an exchange knows after one attempt's send returned err: whether the request
// was handed to the socket by now (in this attempt or an earlier one, before) and the error to
// return, without the mark. A refusal before the write leaves it unwritten only while nothing was
// written: once an earlier attempt was, the request may have reached the switch, whatever stopped the
// next one.
func writtenAfter(err error, before bool) (written bool, out error) {
	if err == nil {
		return true, nil
	}
	return before || !isNotWritten(err), unmarked(err)
}

// send transmits one request with a fresh sequence number, after dropping what was left in the
// socket. A request whose lengths do not fit the wire (a TLV value over wire.MaxTLVValue bytes, a
// packet over wire.MaxPacket, which a very long Username or Password makes) is refused first with
// an error that matches ErrInvalid: nothing is drained, no sequence number is used and nothing is
// written, so the client is as it was. A call whose context ended during the drain (a cancellation,
// a deadline, or Close, which ends the context of the call) returns its error the same way: the
// context is looked at after the drain and before the sequence number is used, so nothing is
// written and the client is as it was. Both refusals are marked as coming before the write
// (notWrittenError), and an error from the write itself is not.
func (c *Client) send(ctx context.Context, op byte, tlvs []wire.TLV, static bool, to []*net.UDPAddr) error {
	if err := wire.CheckLengths(tlvs); err != nil {
		return notWritten(err)
	}
	c.discard(ctx)
	if err := expired(ctx); err != nil { // the drain ends early when ctx ends: nothing is sent for a call that has ended
		return notWritten(err)
	}
	c.seq = requestSeq(c.seq, op)
	pkt := c.encrypt(wire.Marshal(wire.Header{Op: op, SwitchMAC: c.ident.header(), HostMAC: c.hostMAC, Seq: c.seq}, tlvs), static)
	for _, d := range to {
		if _, err := c.conn.WriteToUDP(pkt, d); err != nil {
			return fmt.Errorf("escp: send: %w", err)
		}
	}
	return nil
}

// mayExchange is the check before anything is sent: a closed or closing client sends nothing and
// does not open its socket again, and a client whose claim on the switch is refused (another client
// of this process holds it) sends nothing either, because its key exchange would replace the session
// of the client that owns the switch. Callers hold c.mu.
func (c *Client) mayExchange() error {
	if c.closing() {
		return ErrClosed
	}
	return c.reclaim()
}

// exchange sends one packet and waits for the reply with the same sequence
// number from the switch, retrying on silence. Callers hold c.mu.
func (c *Client) exchange(ctx context.Context, op byte, tlvs []wire.TLV, static bool, to []*net.UDPAddr) (reply, error) {
	rep, _, err := c.exchangeWritten(ctx, op, tlvs, static, to)
	return rep, err
}

// exchangeWritten is exchange that also reports whether a datagram of the request was handed to the
// socket (or the write failed, which may have left in part): false means nothing of it was sent, for
// certain, whatever the error says (a closed client, a socket that does not open, a request refused
// for its size, a call that ended before or during the drain of the first attempt). From the first
// write on it is true, a cancellation between two attempts included. The error is the plain one: the
// mark send puts on a refusal before the write never leaves this function.
func (c *Client) exchangeWritten(ctx context.Context, op byte, tlvs []wire.TLV, static bool, to []*net.UDPAddr) (rep reply, wrote bool, err error) {
	if err := c.mayExchange(); err != nil {
		return reply{}, false, err
	}
	ctx, release := c.withStop(ctx)
	defer release()
	defer func() { err = c.closedBy(ctx, err) }()
	if err := c.open(ctx); err != nil {
		return reply{}, false, err
	}
	defer c.interruptOnDone(ctx)()
	c.ident.forget()
	for attempt := 0; attempt <= c.cfg.Retries; attempt++ {
		if err := expired(ctx); err != nil { // a call canceled before an attempt sends nothing, not even a retry (send looks again after the drain, so one canceled during it sends nothing either)
			return reply{}, wrote, err
		}
		var sendErr error
		if wrote, sendErr = writtenAfter(c.send(ctx, op, tlvs, static, to), wrote); sendErr != nil {
			return reply{}, wrote, sendErr
		}
		c.log.DebugContext(ctx, "request sent", "op", wire.OpName(op), "seq", c.seq, "attempt", attempt+1, "tlvs", tlvTypes(tlvs), "bytes", tlvBytes(tlvs))
		rep, err := c.recv(ctx, c.attemptDeadline(ctx))
		if err == nil {
			c.log.DebugContext(ctx, "reply received", "op", wire.OpName(rep.op), "seq", c.seq, "error_code", int(rep.err), "tlvs", tlvTypes(rep.tlvs), "bytes", tlvBytes(rep.tlvs))
			if err := c.reclaim(); err != nil { // the first contact names the switch by its MAC
				return reply{}, wrote, err
			}
			return rep, wrote, nil
		}
		if !errors.Is(err, errSilent) {
			return reply{}, wrote, err
		}
		if err := expired(ctx); err != nil {
			return reply{}, wrote, err
		}
		c.log.WarnContext(ctx, "no reply", "op", wire.OpName(op), "seq", c.seq, "attempt", attempt+1, "attempts", c.cfg.Retries+1)
	}
	return reply{}, wrote, ErrNoReply
}

// exchangeFragments is exchange for replies that span several packets: it collects the values
// of the TLVs of the given type, one element per packet, until a packet without the fragment
// flag arrives. A missing final fragment restarts the request. The flag says only that more
// packets follow (the header carries no index, no total and no checksum), so nothing here can
// tell that an earlier packet was lost: the caller checks what it gets (see assembleConfig).
func (c *Client) exchangeFragments(ctx context.Context, op byte, tlvs []wire.TLV, typ wire.TLVType) (parts [][]byte, err error) {
	if err := c.mayExchange(); err != nil {
		return nil, err
	}
	ctx, release := c.withStop(ctx)
	defer release()
	defer func() { err = c.closedBy(ctx, err) }()
	// Callers hold c.mu and run inside withSession, so the socket is open.
	defer c.interruptOnDone(ctx)()
	c.ident.forget()
	for attempt := 0; attempt <= c.cfg.Retries; attempt++ {
		if err := expired(ctx); err != nil {
			return nil, err
		}
		if err := c.send(ctx, op, tlvs, false, []*net.UDPAddr{c.dest}); err != nil {
			return nil, unmarked(err) // a read: nothing to settle, so no mark
		}
		c.log.DebugContext(ctx, "request sent", "op", wire.OpName(op), "seq", c.seq, "attempt", attempt+1, "tlvs", tlvTypes(tlvs), "bytes", tlvBytes(tlvs))
		got, err := c.collectFragments(ctx, typ, c.attemptDeadline(ctx))
		if err != nil {
			return nil, err
		}
		if got.complete {
			return got.parts, nil
		}
		if err := expired(ctx); err != nil {
			return nil, err
		}
		c.log.WarnContext(ctx, "final fragment missing; asking again", "seq", c.seq, "attempt", attempt+1, "attempts", c.cfg.Retries+1, "packets", len(got.parts), "bytes", got.bytes)
	}
	return nil, ErrNoReply
}

// fragments is what one attempt of exchangeFragments collected.
type fragments struct {
	parts    [][]byte // the values of the wanted TLV, one per packet
	bytes    int      // their total length
	complete bool     // a packet without the fragment flag arrived
	packets  int      // the packets received, whatever they carried
}

// collectFragments reads the packets of one reply until the last one arrives or the switch goes
// silent or the deadline of the attempt passes (then the result is incomplete): the deadline is one
// for the whole reply, not one per packet, so a sender that keeps sending cannot hold the call.
// A refusal by the switch and a reply larger than any real one (in bytes or in packets) are errors.
func (c *Client) collectFragments(ctx context.Context, typ wire.TLVType, deadline time.Time) (fragments, error) {
	var got fragments
	for {
		rep, err := c.recv(ctx, deadline)
		if errors.Is(err, errSilent) {
			return got, nil
		}
		if err != nil {
			return got, err
		}
		if rep.err != 0 {
			return got, &RejectedError{Code: rep.err}
		}
		got.packets++
		if part, found := rep.joined(typ); found {
			got.parts = append(got.parts, part)
			got.bytes += len(part)
			c.log.DebugContext(ctx, "fragment received", "seq", c.seq, "packet", len(got.parts), "bytes", len(part), "more", rep.fragment != 0)
		}
		if got.bytes > maxFragmentedReply || got.packets > maxFragmentPackets {
			return got, ErrReplyTooLarge
		}
		if rep.fragment == 0 {
			got.complete = true
			return got, nil
		}
	}
}

func (c *Client) discoverTargets() []*net.UDPAddr {
	return []*net.UDPAddr{c.dest, {IP: net.IP(c.cfg.BroadcastAddr.AsSlice()), Port: c.cfg.SwitchPort}}
}
