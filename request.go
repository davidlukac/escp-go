package escp

import (
	"context"
	"errors"
	"fmt"
	"net"
	"sync"

	"github.com/davidlukac/escp-go/internal/wire"
	"github.com/davidlukac/escp-go/model"
)

// lock takes the client's lock, which is held across a whole exchange (the switch answers one
// request at a time), and gives up when ctx ends first: a call that queues behind another one must
// not outlive its own context. It returns ctx's error, or ErrClosed for a closed client, with nothing
// held, or nil with the lock held.
// The calls that must run to the end whatever their context says (settling the outcome of a write
// that may have been applied) take c.mu directly.
func (c *Client) lock(ctx context.Context) error {
	if c.stop == nil { // the zero Client: not made by Dial, closed
		return ErrClosed
	}
	if err := acquire(ctx, &c.mu); err != nil {
		return err
	}
	if c.closing() {
		c.mu.Unlock()
		return ErrClosed
	}
	return nil
}

// closing reports whether Close has begun, which is before it holds the lock. It is the one source of
// that state: Close closes c.stop first and then waits for c.mu, so a caller that holds c.mu and finds
// the client closed finds the channel closed, and no second flag is needed.
func (c *Client) closing() bool {
	select {
	case <-c.stop:
		return true
	default:
		return false
	}
}

// errStopped is the cause withStop gives a context that Close ended. It is unexported on purpose:
// a context's cause is inherited from the caller's context, so a cause that a caller can name
// (ErrClosed, an error that wraps it) would be taken for Close having begun. The value is not a
// secret, though: every context a call hands to caller-owned code (the logger) carries it once Close
// ended that call, so a caller can read it with context.Cause and give it to a context of its own, or
// of another client. closedBy therefore never trusts it alone: it asks closing() of this client
// as well, which no caller can set.
var errStopped = errors.New("escp: the client was stopped by Close")

// withStop returns ctx ended also when Close begins, and the function that releases it. An exchange
// uses the result for everything it waits on, so that Close does not wait for a silent switch. The
// context is canceled with errStopped when Close ended it (closedBy tells the two ends apart);
// a cancellation by the caller, with whatever cause, keeps the cause it came with.
func (c *Client) withStop(ctx context.Context) (context.Context, context.CancelFunc) {
	ctx, cancel := context.WithCancelCause(ctx)
	go func() {
		select {
		case <-c.stop:
			cancel(errStopped)
		case <-ctx.Done():
		}
	}()
	return ctx, func() { cancel(context.Canceled) }
}

// closedBy turns the cancellation that withStop caused, which is the one that Close made, into
// ErrClosed, and leaves any other error as it is: a cancellation by the caller is the caller's, and
// whatever cause the caller gave its context, ErrClosed and the stop cause that a handed context
// leaks included, it is not Close. Both conditions are needed: the cause says that this call was
// ended by a stop and not by the caller (a caller that canceled first and then saw Close begin keeps
// its own cause), and closing() says that it was this client's Close (the cause is a value one
// process shares, and one a caller can obtain). So an ErrClosed that this function returns always
// means that Close of this client has begun (a client that Dial did not make answers ErrClosed
// before any call, and that is not this function's doing).
func (c *Client) closedBy(ctx context.Context, err error) error {
	if err != nil && c.closing() && errors.Is(context.Cause(ctx), errStopped) {
		return ErrClosed
	}
	return err
}

// acquire takes mu unless ctx ends first. It returns ctx's error with nothing held, or nil with mu
// held; a lock that arrives after ctx ended is handed straight back.
func acquire(ctx context.Context, mu *sync.Mutex) error {
	if err := ctx.Err(); err != nil {
		return err
	}
	got := make(chan struct{})
	go func() {
		mu.Lock()
		close(got)
	}()
	select {
	case <-got:
		return nil
	case <-ctx.Done():
		go func() { // the lock arrives later and is handed straight back
			<-got
			mu.Unlock()
		}()
		return ctx.Err()
	}
}

// beginModify starts a call that reads a setting, changes part of it and writes all of it back:
// SetHostname, SetIPConfig and EnableDHCP (the System page), SetPortPriorities (every port's
// priority) and SetBandwidth and SetStormControl (each checks the other's setting of the port
// before it writes its own). Two such calls at once would each write back what they read, and the later write
// would undo the change of the earlier one. c.mu cannot be held from the read to the write, because
// the write gate reads through the client, so these calls hold c.modify instead. It returns ctx's
// error with nothing held, or the function that ends the call; it is taken before c.mu, never
// while holding it.
func (c *Client) beginModify(ctx context.Context) (end func(), err error) {
	if c.stop == nil {
		return nil, ErrClosed
	}
	if err := acquire(ctx, &c.modify); err != nil {
		return nil, err
	}
	return c.modify.Unlock, nil
}

func boolByte(b bool) byte {
	if b {
		return 1
	}
	return 0
}

// setTLVs sends a SET carrying the credentials plus the given settings. It is
// the only place where the client changes the switch, so the write gate sits
// here: no setting can be added without passing it. (The two other SETs are the
// session key exchange and ConfigBackup, which only reads; a test pins every
// place that sends an OpSet.) The gate runs before the lock is
// taken because it reads through the client. op describes the write to the gate
// (the gate gets a copy of its ports).
func (c *Client) setTLVs(ctx context.Context, op model.Operation, tlvs ...wire.TLV) error {
	_, err := c.setTLVsSent(ctx, op, tlvs...)
	return err
}

// setTLVsSent is setTLVs that also reports whether the request may have reached the switch: false
// means nothing of the write was sent for certain, so there is nothing to settle and the error is
// the whole story. That holds for a write the gate refused, a call canceled or closed before it got
// the lock, a request refused for its size, and a call that ended (or failed) before the write was
// handed to the socket: during the read that precedes a write that is not repeated, during the
// session key exchange, or during the drain before the write. The write counts as sent from its
// first datagram on: a write that was sent and not answered is settled, a cancellation between its
// attempts included.
func (c *Client) setTLVsSent(ctx context.Context, op model.Operation, tlvs ...wire.TLV) (sent bool, err error) {
	if gate := c.cfg.WriteGate; gate != nil {
		if err := gate(ctx, c, op); err != nil {
			c.log.DebugContext(ctx, "write refused by the gate", "operation", op.Name.String(), "impact", op.Impact.String())
			return false, err
		}
	}
	// lockwait: the lock is held across the whole exchange on purpose (the switch answers one request at a time); the wait ends with ctx, or with Close (every exchange runs under withStop), or when the retries are spent
	if err := c.lock(ctx); err != nil {
		return false, err // refused before anything was sent (canceled, or the client is closed): nothing to settle
	}
	defer c.mu.Unlock()
	c.log.InfoContext(ctx, "write", "operation", op.Name.String(), "impact", op.Impact.String(), "ports", op.Ports.String())
	wrote := false // the write itself was handed to the socket, in any pass
	err = c.withSession(ctx, func() error {
		if !repeatable(op.Name) {
			// A write that is not sent twice first proves that the switch still knows the session: a
			// read that gets no answer re-keys (and is repeated), where the write could only be reported
			// as unconfirmed although the switch cannot have decrypted it.
			if _, err := c.exchange(ctx, wire.OpGet, []wire.TLV{{Type: wire.TLVLED}}, false, []*net.UDPAddr{c.dest}); err != nil {
				return err
			}
		}
		req := append([]wire.TLV{
			{Type: wire.TLVUsername, Value: append([]byte(c.cfg.Username), 0)},
			{Type: wire.TLVPassword, Value: append([]byte(c.cfg.Password.Reveal()), 0)},
		}, tlvs...)
		r, written, err := c.exchangeWritten(ctx, wire.OpSet, req, false, []*net.UDPAddr{c.dest})
		wrote = wrote || written
		if errors.Is(err, ErrNoReply) {
			return &UnconfirmedWriteError{Method: op.Name, Err: err}
		}
		if err != nil {
			return err
		}
		if r.err != 0 {
			return &RejectedError{Code: r.err}
		}
		return nil
	})
	return wrote, err
}

// repeatable reports whether a write may be run a second time after a new session key. Only the
// writes that cannot cut the management path are: they set absolute values, so a repeat is
// harmless. A management write may depend on the state its first send changed (a VLAN it deleted,
// the address it moved), so it is not repeated: the caller learns that the outcome is unknown.
func repeatable(m model.Method) bool {
	switch m.Operation().Impact {
	case model.ImpactCosmetic, model.ImpactTraffic:
		return true
	case model.ImpactManagement:
		return false
	}
	return false // a method outside the table has no class: fail closed
}

// getTLVs reads one or more setting types with an authenticated session and
// returns every TLV of the reply. It never writes.
func (c *Client) getTLVs(ctx context.Context, types ...wire.TLVType) ([]wire.TLV, error) {
	// lockwait: the lock is held across the whole exchange on purpose (the switch answers one request at a time); the wait ends with ctx, or with Close (every exchange runs under withStop), or when the retries are spent
	if err := c.lock(ctx); err != nil {
		return nil, err
	}
	defer c.mu.Unlock()
	var out []wire.TLV
	err := c.withSession(ctx, func() error {
		req := make([]wire.TLV, len(types))
		for i, t := range types {
			req[i] = wire.TLV{Type: t}
		}
		r, err := c.exchange(ctx, wire.OpGet, req, false, []*net.UDPAddr{c.dest})
		if err != nil {
			return err
		}
		if r.err != 0 {
			return &RejectedError{Code: r.err, Reason: fmt.Sprintf("the read of TLV types %v was refused", types)}
		}
		out = r.tlvs
		return nil
	})
	return out, err
}

// requirePorts refuses ports the switch does not have. A PortSet only holds ports that fit
// the 32-bit port mask; the switch may have far fewer (8 on a TL-SG108E), and
// what it does with a write for a port beyond them is unknown. The port count is read from
// the switch once and kept, so the first write that names a port costs one extra read; if
// that read fails, so does the write, with that error. It reads only, and so is not gated.
func (c *Client) requirePorts(ctx context.Context, ports model.PortSet) error {
	if ports.IsEmpty() {
		return nil
	}
	have, err := c.portCount(ctx)
	if err != nil {
		return err
	}
	last := model.PortID(have) // the ports are numbered 1 to the count
	for _, p := range ports.Ports() {
		if p > last {
			return invalidf("escp: port %d does not exist: this switch has %d ports", p, have)
		}
	}
	return nil
}

// portCount returns the switch's number of ports, reading it on first use.
func (c *Client) portCount(ctx context.Context) (int, error) {
	if known := int(c.switchPorts.Load()); known > 0 {
		return known, nil
	}
	tlvs, err := c.getTLVs(ctx, wire.TLVPortCount)
	if err != nil {
		return 0, err
	}
	for _, t := range tlvs {
		if t.Type == wire.TLVPortCount && len(t.Value) == 1 && t.Value[0] > 0 {
			c.switchPorts.Store(int64(t.Value[0]))
			return int(t.Value[0]), nil
		}
	}
	return 0, errors.New("escp: the switch did not report its number of ports")
}
