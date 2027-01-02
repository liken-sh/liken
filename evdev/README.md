# evdev

`evdev` is the Rust crate that reads the input devices of Linux:
keyboards, controllers, and remotes. The kernel gives each of them a
node under `/dev/input`, and this crate has the parts of that ABI that
a program of a `liken` component needs:

- `paths` lists the nodes.
- `Device` opens a node, and asks for its name and for the keys and
  axes that it has. `Device::allow` tells the kernel which of them to
  send, so the program never sees the other ones.
- `Records` reads the events, without a thread of its own.

```rust
for path in evdev::paths(Path::new(evdev::DIRECTORY)) {
    let device = Device::open(&path)?;
    if !device.codes(Kind::Keys)?.has(SPACE_BAR) {
        continue;
    }
    device.allow(Kind::Keys, &Codes::from_iter([SPACE_BAR]))?;
    let mut records = Records::of(device.events()?);
    while let Ok(record) = records.next().await {
        // ...
    }
}
```

The crate knows no keys, and it chooses no node. A program decides
both.

MIT. See [LICENSE](LICENSE).
