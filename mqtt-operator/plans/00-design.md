# The mqtt-operator design

`mqtt-operator` runs MQTT brokers in a cluster, gives each client pod a
certificate to connect with, and connects brokers with bridges.

## Why the bus is a component of its own

Several components send their messages over MQTT, and none of them
owns the broker. A home cluster often runs a broker for other software
as well, such as Home Assistant and Zigbee2MQTT. So the brokers, their
certificates, and the connections between them have one owner, which
is this component, and every other component is a client.

The component ships separately from the OS, so a change to a broker
does not need a release that reboots the fleet.

## A broker for each domain

A `Broker` is one MQTT broker. Each domain of a cluster, such as media
or an observatory, declares its own `Broker`, so each domain keeps its
own topics and its own clients. No single bus carries every message in
the cluster.

## Mutual TLS by default

A broker requires a client certificate from each client and presents
one of its own. A plaintext listener is an exception that the owner
declares on a `Broker`, for a device that cannot present a
certificate.

The operator is the signer of these certificates. Kubernetes requests
and renews each pod's certificate, and the operator signs it only for
a pod whose `ServiceAccount` is allowed to use the signer. The identity
in a certificate comes from the pod's namespace and `ServiceAccount`,
so a broker's access rules can name a client.

## An outside broker is a `Broker` too

A broker that the operator does not run, such as one that a person
already has for Home Assistant, is a `Broker` that names the outside
address. Bridges and clients name every broker the same way, so a
broker that moves under the operator later changes nothing that names
it.

## Bridges

A `Bridge` connects two brokers and names each topic that crosses, in
each direction. It is a kind of its own, not a field of one broker,
because it is a relation between two brokers. The bridges show which
domains talk to each other, and to a broker outside the cluster, such
as the one that Home Assistant reads.

## Clients

A client reads its bus address as a URL. The scheme decides whether it
connects with TLS and presents its certificate, or connects in
plaintext to a broker that a person runs.
