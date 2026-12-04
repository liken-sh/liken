use super::*;

fn address(scheme: Scheme, host: &str, port: u16) -> Address {
    Address {
        scheme,
        host: host.into(),
        port,
    }
}

#[test]
fn a_url_names_its_scheme_host_and_port() {
    let cases = [
        (
            "mqtts://bus.liken-system.svc:8883",
            Scheme::Mqtts,
            "bus.liken-system.svc",
            8883,
        ),
        (
            "mqtt://bus.liken-system.svc:1883",
            Scheme::Mqtt,
            "bus.liken-system.svc",
            1883,
        ),
        (" mqtts://broker:9883/ ", Scheme::Mqtts, "broker", 9883),
        ("mqtts://[fd00::1]:8884", Scheme::Mqtts, "fd00::1", 8884),
        ("MQTTS://broker:8883", Scheme::Mqtts, "broker", 8883),
        ("Mqtt://broker:1883", Scheme::Mqtt, "broker", 1883),
    ];
    for (text, scheme, host, port) in cases {
        assert_eq!(
            Address::parse(text),
            Ok(address(scheme, host, port)),
            "Address::parse({text:?})"
        );
    }
}

#[test]
fn a_url_with_no_port_uses_the_default_port_of_its_scheme() {
    let cases = [
        ("mqtts://broker", Scheme::Mqtts, "broker", 8883),
        ("mqtt://broker", Scheme::Mqtt, "broker", 1883),
        ("mqtts://[::1]", Scheme::Mqtts, "::1", 8883),
    ];
    for (text, scheme, host, port) in cases {
        assert_eq!(
            Address::parse(text),
            Ok(address(scheme, host, port)),
            "Address::parse({text:?})"
        );
    }
}

#[test]
fn an_address_with_no_scheme_is_plaintext() {
    let cases = [
        ("broker", "broker", 1883),
        (" broker:1884 ", "broker", 1884),
        ("[::1]:1884", "::1", 1884),
        (" [fd00::1]:1884 ", "fd00::1", 1884),
        ("[::1]", "::1", 1883),
        // An IPv6 address with no brackets is the whole host, because its
        // last colon cannot be told apart from a port.
        ("::1", "::1", 1883),
        ("fd00::1", "fd00::1", 1883),
    ];
    for (text, host, port) in cases {
        assert_eq!(
            Address::parse(text),
            Ok(address(Scheme::Mqtt, host, port)),
            "Address::parse({text:?})"
        );
    }
}

#[test]
fn an_address_that_cannot_be_dialed_says_what_is_wrong_with_it() {
    let cases = [
        (
            "ws://broker:8080",
            r#"the bus address "ws://broker:8080" has the scheme "ws", and a bus address is an mqtt:// or mqtts:// URL"#,
        ),
        (
            "mqtts://:8883",
            r#"the bus address "mqtts://:8883" has no host"#,
        ),
        (
            "mqtts://[]:8883",
            r#"the bus address "mqtts://[]:8883" has no host"#,
        ),
        (
            "broker:soon",
            r#"the bus address "broker:soon" has the port "soon", which is not a number from 1 to 65535"#,
        ),
        (
            "mqtt://broker:0",
            r#"the bus address "mqtt://broker:0" has the port "0", which is not a number from 1 to 65535"#,
        ),
        (
            "[::1]1883",
            r#"the bus address "[::1]1883" has "1883" after the IPv6 address, where only a colon and a port can follow"#,
        ),
        (
            "[::1]:soon",
            r#"the bus address "[::1]:soon" has the port "soon", which is not a number from 1 to 65535"#,
        ),
        (
            "mqtts://broker:8883/media",
            r#"the bus address "mqtts://broker:8883/media" has a path, and a bus address has only a scheme, a host, and a port"#,
        ),
        (
            "mqtts://broker:8883?clean=false",
            r#"the bus address "mqtts://broker:8883?clean=false" has a query after ?, and a bus address has only a scheme, a host, and a port"#,
        ),
        (
            "mqtts://broker#media",
            r#"the bus address "mqtts://broker#media" has a fragment after #, and a bus address has only a scheme, a host, and a port"#,
        ),
        (
            "broker?clean=false",
            r#"the bus address "broker?clean=false" has a query after ?, and a bus address has only a scheme, a host, and a port"#,
        ),
        (
            "mqtts://screen:secret@broker",
            r#"the bus address "mqtts://screen:secret@broker" names a user, and the screen sends no user name or password to a broker"#,
        ),
        (
            "[::1",
            r#"the bus address "[::1" opens an IPv6 address with [ and does not close it"#,
        ),
        (
            "mqtts://fd00::1:8883",
            r#"the bus address "mqtts://fd00::1:8883" has an IPv6 address with no brackets, and a URL puts it in brackets, as in mqtts://[fd00::1]:8883"#,
        ),
    ];
    for (text, message) in cases {
        let error = Address::parse(text).expect_err(text);
        assert_eq!(error.to_string(), message, "Address::parse({text:?})");
    }
}
