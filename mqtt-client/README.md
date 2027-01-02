# mqtt-client

`mqtt-client` is the Rust crate that connects a program in a pod to a
`Broker` of [`mqtt-operator`](https://liken.sh/mqtt/). It reads the
broker's address, opens a TLS session with the pod's certificate,
connects again after an outage, and subscribes again. It knows no
topic, so any program of a `liken` component can use it.

An outage of the broker means something different for a key press than
for the end of a film. So a program says what kind of message it
sends, and the crate decides from that what an outage does to it:

| Call | While there is no session | In the next session | For |
| --- | --- | --- | --- |
| `event` | Refused | Never sent | A key press, a request to play |
| `state` | Kept, the last one of each topic | Sent again, in every session | An availability, the report of a player |
| `record` | Kept, all of them, in order | Sent again until the broker acknowledges it | The end of a film, a mark, clearing a topic |

`record` returns a receipt that a program can wait for, and it waits
itself while too many records have no acknowledgement. `retained`
reads the retained message of one topic.

```rust
let options = Options::new(&address, client_id("remote", "den", "pad"))?
    .will("liken/media/remotes/den/pad/availability", "offline")
    .subscribe(["liken/media/remotes/den/pad/keymap"])
    .log(|line| eprintln!("remote: {line}"));
let (client, mut events, connection) = mqtt_client::open(options);
tokio::spawn(connection.run());

client.state("liken/media/remotes/den/pad/availability", "online")?;
while let Some(event) = events.recv().await {
    // ...
}
```

The connection needs one thread. A program with no runtime calls
`Connection::run_blocking` on a thread of its own, and reads the
events with `Events::blocking_recv`.

## In a pod

- **The address** is an `mqtts://` or `mqtt://` URL. A value with no
  scheme, such as `bus.liken-system.svc:1883`, is refused, as the Go
  clients of `liken` refuse it.
- **The certificate** of the pod is read from
  `/var/run/mqtt/certificate/credentialbundle.pem`, and the broker's
  CA from `/var/run/mqtt/trust/ca.crt`. The client reads both files
  again at each connection, because the kubelet renews the certificate
  while the program runs. Without a trust volume, it checks the broker
  against the Mozilla roots.
- **TLS** runs on rustls with the `aws-lc-rs` provider, which offers
  the hybrid key exchange X25519MLKEM768 first.

## In a test

The feature `fake-broker` adds `fake_broker::FakeBroker`, a broker in
the test's own process. A test decides when it answers, when it
acknowledges a record, and when it goes away.

MIT. See [LICENSE](LICENSE).
