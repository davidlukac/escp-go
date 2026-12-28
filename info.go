package escp

import (
	"context"
	"errors"
	"net"
	"net/netip"
	"time"

	"github.com/davidlukac/escp-go/internal/wire"
	"github.com/davidlukac/escp-go/model"
)

// Info asks the switch to describe itself with a discovery probe: model, firmware, hardware,
// hostname, MAC and its network settings. It needs no credentials and works on any firmware,
// which is why a WriteGate reads the firmware through it. Each attempt is sent to the
// switch's address and to Config.BroadcastAddr, and repeated up to Config.Retries times; if
// nothing answers the error is ErrNoReply.
func (c *Client) Info(ctx context.Context) (model.Info, error) {
	// lockwait: the lock is held across the discovery on purpose (the switch answers one request at a time), and across the lookup by MAC when the address is stale; both end with ctx, or with Close (withStop), or when the retries and the lookup window are spent
	if err := c.lock(ctx); err != nil {
		return model.Info{}, err
	}
	defer c.mu.Unlock()
	return c.discover(ctx)
}

// SwitchMAC is the MAC address of the switch this client talks to: Config.MAC or, without one, the
// MAC the switch reported on the client's first contact. It is zero before that first contact of a
// client that has no Config.MAC. It reads state of its own and never waits for a call in flight.
func (c *Client) SwitchMAC() model.MAC { return c.ident.mac() }

func (c *Client) discover(ctx context.Context) (model.Info, error) {
	if c.dest.IP == nil {
		if err := c.relocate(ctx); err != nil {
			return model.Info{}, err
		}
	}
	if c.ident.known() || !c.mayRelocate() { // mayRelocate is false without a MAC
		return c.discoverOnce(ctx)
	}
	// First contact with a switch that is pinned by MAC: the address gets a short budget (a switch
	// answers a discovery within half a second), because a stale address would otherwise cost
	// every attempt of the normal timeout before the lookup by MAC starts.
	quick, cancel := context.WithTimeout(ctx, c.firstContactBudget())
	info, err := c.discoverOnce(quick)
	cancel()
	if err != nil && ctx.Err() == nil && (errors.Is(err, ErrNoReply) || errors.Is(err, context.DeadlineExceeded)) {
		// the configured address does not answer: the switch may have another one now
		if rerr := c.relocate(ctx); rerr != nil {
			return model.Info{}, rerr
		}
		info, err = c.discoverOnce(ctx)
	}
	return info, err
}

// mayRelocate reports whether the client may look its switch up by MAC and follow it to the
// address found: it has a MAC and either no address of its own or Config.RelocateByMAC.
func (c *Client) mayRelocate() bool {
	return !c.cfg.MAC.IsZero() && (c.cfg.Host == "" || c.cfg.RelocateByMAC)
}

// firstContactBudget returns how long the configured address gets to answer the first discovery.
func (c *Client) firstContactBudget() time.Duration {
	if c.firstContact > 0 {
		return c.firstContact
	}
	return defaultFirstContactBudget
}

// defaultFirstContactBudget is how long the configured address gets to answer the first discovery of a
// client that pins the switch by MAC before the switch is looked up by it.
const defaultFirstContactBudget = 1500 * time.Millisecond

// discoverOnce is one discovery exchange with the switch's current address. A reply whose MAC is not
// Config.MAC is refused, whichever way the MAC was carried.
func (c *Client) discoverOnce(ctx context.Context) (model.Info, error) {
	r, err := c.exchange(ctx, wire.OpDiscovery, nil, true, c.discoverTargets())
	if err != nil {
		return model.Info{}, err
	}
	info := infoFromReply(r)
	if want := c.ident.mac(); !want.IsZero() && info.MAC != want {
		return model.Info{}, &WrongSwitchError{Want: want, Got: info.MAC, IP: addrOf(c.dest.IP)}
	}
	return info, nil
}

// relocate finds the switch by Config.MAC and points the client at the address it answers from.
// Callers hold c.mu. The destination is changed in place, because requests in flight hold it.
func (c *Client) relocate(ctx context.Context) error {
	ctx, release := c.withStop(ctx) // a lookup is cut short by Close: it is not "nobody answered"
	defer release()
	found, err := c.locator(ctx, c.cfg.MAC)
	if errors.Is(err, ErrNotFound) && ctx.Err() == nil {
		c.log.WarnContext(ctx, "lookup by MAC found nobody; asking once more")
		// Once in a while a lookup finds nobody although the switch is there: seen right after a
		// management move, when the first lookup missed and the next one, half a second later, found it.
		// Failing a whole run for that costs more than the second window of a lookup that was going to fail.
		found, err = c.locator(ctx, c.cfg.MAC)
	}
	if err != nil {
		return c.closedBy(ctx, err)
	}
	c.log.InfoContext(ctx, "switch located by MAC", "ip", found.IP.String())
	return c.follow(found)
}

// infoFromReply maps the TLVs of a discovery reply to Info; absent or
// malformed fields stay empty.
func infoFromReply(r reply) model.Info { return infoFromTLVs(r.tlvs) }

// infoFromTLVs is infoFromReply for a bare TLV list, which Discover also has.
func infoFromTLVs(tlvs []wire.TLV) model.Info {
	r := reply{tlvs: tlvs}
	str := func(t wire.TLVType) string { v, _ := r.tlv(t); return wire.CString(v) }
	ip := func(t wire.TLVType) (a netip.Addr) {
		if v, ok := r.tlv(t); ok && len(v) == net.IPv4len {
			a, _ = netip.AddrFromSlice(v)
		}
		return a
	}
	info := model.Info{Model: str(wire.TLVModel), Hostname: model.Hostname(str(wire.TLVHostname)), Firmware: model.ParseFirmware(str(wire.TLVFirmware)),
		Hardware: str(wire.TLVHardware), IP: ip(wire.TLVIP), Netmask: ip(wire.TLVNetmask), Gateway: ip(wire.TLVGateway)}
	if v, ok := r.tlv(wire.TLVMAC); ok {
		info.MAC, _ = model.MACFromBytes(v) // a reply with a malformed MAC has none
	}
	if v, ok := r.tlv(wire.TLVDHCP); ok && len(v) == 1 {
		info.DHCP = v[0] != 0
	}
	if v, ok := r.tlv(wire.TLVFactoryDefault); ok && len(v) == 1 {
		info.FactoryDefault = v[0] != 0
	}
	return info
}
