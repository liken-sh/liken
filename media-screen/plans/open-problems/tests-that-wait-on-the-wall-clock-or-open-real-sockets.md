# The reader tests open loopback sockets

Open problem, recorded on 2026-11-18. Checked again on 2026-12-13.

The broker fixtures in `src/reader/tests.rs` and `src/tls/tests.rs`
bind a TCP listener on `127.0.0.1:0`. Both use the real MQTT client.
The plaintext tests check the bytes it writes. The TLS tests check
the certificate it presents and the trust roots it reads on the next
connection. A runner that forbids loopback sockets cannot run them.

The question is whether the client can use an in-memory transport
that still exercises its MQTT encoder, TLS handshake and reconnect
path. A fixture that supplies decoded messages would skip all three.

[Root plan 97](../../../plans/completed/97-tests-wait-for-events.md)
covers the waits. The alarm reports when it starts waiting and the
TLS fixture releases a retry after it changes the credentials.
