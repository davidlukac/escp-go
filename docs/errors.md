# Errors

Test errors with `errors.Is` and `errors.As`, never by message.

| Error | Meaning |
|---|---|
| `ErrInvalid` | an argument was refused before any write was sent, or a text or JSON value was refused by the decoder of a scalar type (`PortID`, `Hostname`, `Speed`, ...) with the rule of its `Validate`; the message names the value and what is allowed |
| `ErrNoReply` | the switch did not answer in time (for `SetIPConfig` and `EnableDHCP`, also the plain answer when the read before the write or the session key exchange went unanswered: nothing was sent, so nothing is probed) |
| `ErrWriteUnconfirmed`, `*UnconfirmedWriteError` | a write was sent and never answered: it may have been applied, once or several times (also matches `ErrNoReply`); read the setting back before deciding, see "When a write gets no answer" in [writing safely](writing-safely.md) |
| `ErrRejected`, `*RejectedError` | the switch answered with a non-zero code: it refused a write, would not report a setting or did not accept the session key; the error carries the code (`ReplyCode`) and, for the known ones, the reason |
| `ErrMoveUnconfirmed` | `SetIPConfig` or `EnableDHCP` lost track of the switch: look at both addresses (or look it up by its MAC) before believing either. Only for a write that was sent: a call canceled or past its deadline after the write was attempted (even a write that failed at the socket) is settled (a probe, within a bounded time) and may return it; a call that `Close` ended after that, before the write was answered, is cut short, not settled (an answer that came before `Close` is followed to the new address): it returns `ErrClosed` joined with `ErrMoveUnconfirmed` and sends no probe once `Close` has begun; a call that ended before the write was sent sent nothing and returns the context's error (or `ErrClosed`) at once |
| `ErrNoInterface` | `Discover` has nowhere to send |
| `ErrInvalidConfigFile` | a configuration backup that is not complete, after the download was repeated |
| `ErrReplyTooLarge` | a fragmented reply bigger than any switch sends |
| `ErrWrongSwitch`, `*WrongSwitchError` | the device that answered is not the switch the client talks to (`Config.MAC`, or the MAC the switch reported on the first contact), or it answered without any MAC address; nothing was written to it |
| `ErrSwitchInUse` | another client of this process already talks to that switch (`Dial`, or the first call of a client made with an address when the other client names the switch by its MAC, or a move onto an address the other holds); close the first one or share it |
| `ErrClosed` | the client was closed (`Close` ends a client for good, and the call in flight with it), or was not made by `Dial` (the zero `Client`); make a new one with `Dial`. Nothing the caller does to its context causes it: a call the caller cancels returns the context's error, whatever cause was given, `ErrClosed` included |
| `ErrNotFound` | no switch with that MAC answered a discovery probe |
| `*safety.FirmwareError`, `*safety.PortUseError`, `*safety.ImpactError` | a gate refused; nothing was sent |
| `safety.ErrDryRun` | the dry-run gate recorded the write and sent nothing |
| `safety.ErrCannotCheckPorts` | `PortGate` could not read what the ports are used for, so it refused |
