# A machine keeps its address past the DHCP lease

Open bug, recorded and reproduced with a fake DHCP server response
on 2026-12-14 at `b673d51a1`. A machine can keep using an address
after the server is free to give it to another machine.
[Add machines](../../docs/content/docs/guides/add-nodes.md#L21-L24)
advises reserving a fixed address because k3s reads it at startup.
The guide and the generated skill omit the lack of lease renewal.

## Evidence

- `addressInterface` requests a lease on bring-up. `acquireLease`
  closes the client after one exchange. `applyLease` adds the address
  and records its expiry (`init/network.go:220–236,397–437`).
- `init/facts.go:278–284` reports that expiry. None of the components
  started in `init/main.go:403–523` renews the lease or removes an
  expired address. [Milestone 62](../completed/62-wifi.md#L245-L249)
  left renewal open.

## The reproduction

In `init`, use the fixtures from
`TestBringUpNetworkDefaultsToDHCPOnTheFirstCard` inside
`synctest.Test`. Call `useResolvConf(t)`,
`useNetKernel(t, netLoopback(), netCard("eth0", 3))` and
`asked := useFakeDHCP(t, labLease(t), nil)`. The lease lasts one
hour and the fixture accepts another request. Call
`bringUpNetwork(machine.NetworkSpec{}, nil)`, then advance the fake
clock by one hour and one second and call `synctest.Wait()`.
Check that the first connection's `leaseExpires` is still in the
future and report `len(*asked)` on failure.

```text
--- FAIL: TestRecordDHCP (0.00s)
    record_test.go:22: 1 DHCP request(s), lease expired 1s ago
```

The test is not in the tree, because a failing test cannot land on
`main`. It showed the missing renewal in the bring-up path. It did
not exercise a real server reassigning the address.

## What a fix has to decide

What should happen to k3s if the machine cannot keep its address?
The host could renew and rebind on the lease deadlines, withdraw
expired configuration and restart k3s after a change. Another option
is to require static addressing for machines that cannot tolerate
an address change. A machine that loses its only route cannot depend
on a successful API request to restore that route.
