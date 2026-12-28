# Writing safely

The switch is real network equipment with no console: a wrong write can cut the management path or the uplink, and recovery is a physical factory reset. Every write therefore follows the same steps.

1. **Validate.** The arguments are checked and a bad value is refused before anything is sent: `errors.Is(err, model.ErrInvalid)`, and the message names the value and what is allowed. The same checks are public (`Validate` on <!-- validators:begin (generated from model.Settings: make settings-docs) -->`Config`, `Dot1QVLAN`, `Hostname`, `IPConfig`, `Impact`, `Kbps`, `LAG`, `LAGID`, `Method`, `Mirror`, `PortBandwidth`, `PortConfig`, `PortID`, `PortPVID`, `PortPriority`, `PortVLAN`, `PortVLANID`, `Priority`, `QoSMode`, `Speed`, `StormConfig`, `VLANID`, `VLANMode`, `VLANModeSetting`, `VLANName`<!-- validators:end -->), so a front end can refuse a value before it reaches the client, with the very error the writer would give. A writer that names a port also reads the switch's port count once, on the first such write, to refuse ports the switch does not have: that is a read, and it happens before the gate.
2. **Ask the gate.** If `Config.WriteGate` is set it is consulted with the write's `Operation` (the method, the ports it names and its `Impact`). When it refuses, the method returns the gate's error unchanged and sends nothing.
3. **Write.** The write is sent with the credentials, which ride on every SET. If the switch answers with a non-zero code the error is a `*RejectedError` (it matches `ErrRejected`).

```go
c, err := escp.Dial(escp.Config{
	Host: host, Username: user, Password: model.Password(pw),
	WriteGate: safety.Chain(
		safety.FirmwareGate(),                // only firmware builds this client was verified against
		safety.MaxImpact(model.ImpactTraffic), // nothing that can cut the management path: no port setting, VLAN, LAG, address...
		safety.PortGate(),                    // only ports with no link and no LAG
	),
})
err = c.SetBandwidth(ctx, model.PortBandwidth{Port: 3, Ingress: 10240})
var refused *safety.PortUseError
if errors.As(err, &refused) { /* the gate refused; nothing was sent */ }
```

A runnable version is `ExampleConfig_writeGate` in the package documentation.

## Gates

A gate is a plain function, `func(ctx, model.Reader, model.Operation) error`; write your own or combine with `safety.Chain`, which stops at the first refusal.

| Gate | Refuses |
|---|---|
| `safety.FirmwareGate()` | a write on a firmware build this library was not verified against (`*safety.FirmwareError`) |
| `safety.MaxImpact(i)` | a write whose class is above `i` (`*safety.ImpactError`) |
| `safety.PortGate()` | a write that touches a port with a link, in a link aggregation group, or that the switch does not have (`*safety.PortUseError`); for a write that replaces a group of ports it checks the group's current members too |
| `safety.NewDryRun().Gate()` | every write, with `safety.ErrDryRun`, after recording the operation; `Operations()` lists what would have been written |

`PortGate` reads through the client it guards, before every write it checks. A front end with an opt-in of its own (an "allow disruptive" flag) leaves it out and uses `safety.UseOf` and `safety.CheckPorts` to decide.

**`PortGate` only sees ports.** A write that names no port passes it without a read, and some of those can cut the management path: a new address or DHCP (`SetIPConfig`, `EnableDHCP`) and loop prevention (`SetLoopPrevention`) are `ImpactManagement` and name no port. A change of the VLAN mode (`SetVLANMode`) is told to the gate as touching every port (`Operation.AllPorts`), so `PortGate` lets it pass only on a switch with no link and no LAG at all: on any switch you can reach (your own uplink has a link) it refuses, so a front end that offers it uses `MaxImpact` and its own confirmation. Port safety and the kind of change are two separate questions: `PortGate` answers the first, `MaxImpact` the second, and a front end that offers those writes needs its own confirmation for them (a flag, a prompt) whatever `PortGate` says.

## Impact

`Impact` classes the kind of change a method is, by what it can do to the way the switch is reached. A method that can cut the management path or the uplink with the right arguments is `ImpactManagement`, whichever port it is aimed at; the class does not know which port is the uplink (that is what `PortGate` and your own knowledge are for).

- `ImpactCosmetic`: cannot affect traffic or the way the switch is reached.
- `ImpactTraffic`: rate limits, storm control, QoS and IGMP snooping: they slow or drop some traffic but take no port, address or VLAN away.
- `ImpactManagement`: an address or DHCP, the VLAN mode, VLAN membership and PVIDs, a port that is turned off or retuned, link aggregation, mirroring, loop prevention: anything that can cut the management path or the uplink with the right arguments.

The methods of each class (generated from `model.Settings`, the one table the writers, this page and the README read):

<!-- impact-classes:begin (generated from model.Settings: make settings-docs) -->

| Class | Methods |
|---|---|
| `ImpactCosmetic` | `SetHostname`, `SetLED` |
| `ImpactTraffic` | `SetBandwidth`, `SetStormControl`, `SetQoSMode`, `SetPortPriorities`, `SetIGMP` |
| `ImpactManagement` | `SetIPConfig`, `EnableDHCP`, `SetPort`, `SetLAG`, `SetPortMirror`, `SetLoopPrevention`, `SetVLANMode`, `SetPortBasedVLAN`, `SetDot1QVLAN`, `DeleteDot1QVLAN`, `SetPVIDs` |

<!-- impact-classes:end -->

**Choosing a ceiling.** `MaxImpact(ImpactTraffic)` is the strict gate: it refuses every method of the third class, so a front end that only tunes rates and QoS cannot cut anything by mistake. A front end that does write port settings or VLANs allows `ImpactManagement` and puts its protection elsewhere: `PortGate` (free ports only), its own confirmation, a dry run first.

## When a write gets no answer

A write whose reply never comes is **not** known to have failed: the switch may have applied it and lost only the answer. `exchange` sends it `Retries+1` times with the same content, and a write that cannot cut the management path (`ImpactCosmetic`, `ImpactTraffic`) is run once more after a new session key, so the switch may have received it up to twice that often. The call returns `*UnconfirmedWriteError` (it matches `ErrWriteUnconfirmed`, and `ErrNoReply` as before; a key exchange that gets no answer before the first send is only `ErrNoReply`, nothing was sent; one that fails after an unconfirmed first pass keeps the typed error, because the write was sent). A write of `ImpactManagement` first proves that the switch still knows the session with one authenticated read (which opens a new session when it does not), so a session the switch forgot does not turn into an "unconfirmed" write. Do not read it as "not applied":

- read the setting back and compare with what you meant to write; for an absolute value (every setting but the address ones) writing it again is safe;
- a write of `ImpactManagement` is **never** repeated after a new session key, because a second send can be refused for what the first one already did (`DeleteDot1QVLAN` of a VLAN that is gone answers with a rejection that looks like "it did not work"); the session is dropped, so the next call keys again;
- `SetIPConfig` and `EnableDHCP` settle the outcome themselves and return `ErrMoveUnconfirmed` when they cannot. They settle a write that was sent: a call that ends (canceled or past its deadline) after the write was attempted (a write that failed at the socket included) still probes the switch, because "canceled" would not say whether it moved. A call that `Close` ends after that, before the write was answered, is cut short, not settled (an answer that came before `Close` is followed to the new address): it returns `ErrClosed` joined with `ErrMoveUnconfirmed` and sends no probe once Close has begun, because nothing is settled on a closed client. A call that ends before that, while it reads the switch, opens the session or drops what is left in the socket before the write, sent nothing: it returns the context's error (or `ErrClosed`) at once, without a probe and without `ErrMoveUnconfirmed`.

## What the client does not do

- It does not know which ports carry traffic. Deciding whether a write is prudent (is the port in use? in a link aggregation group?) and verifying the result are the caller's job; `PortGate` and `safety.UseOf` answer the common question.
- Apart from `SetIPConfig` and `EnableDHCP`, which wait for the switch to answer at its new address (or to report its lease), no write reads back to check that it took effect.
- A few writes read first, so they can send the rest unchanged or refuse a combination the switch would silently break: `SetHostname`, `SetIPConfig` and `EnableDHCP` (the discovery reply), `SetPortPriorities` (the QoS page), `SetBandwidth` and `SetStormControl` (the other one's page: an ingress limit and storm control exclude each other), `SetPortBasedVLAN` (the port-based VLAN page and the port count, once, for the limit on group ids), and every write that names a port (the port count, once). These reads are not gated; their comments say so.
- **Why `SetHostname` is cosmetic although its request carries the address.** The switch accepts a System-page SET only as a whole (the device description, the DHCP flag, the address, the mask and the gateway; a SET without the DHCP flag and a SET without the gateway were both refused with error code 3, see `PROTOCOL.md`), so the call reads the address settings with `Info` and sends them back byte for byte. No argument of the call can change them, so it cannot move or cut the management path; `writer_bytes_test.go` holds the re-sent values to exactly what `Info` reported.
- **Restoring is explicit.** There is no "reset": to put a setting back, write the value you recorded before.

Deliberately **not** offered: user account and password, config restore, reboot, factory reset and firmware upgrade.
