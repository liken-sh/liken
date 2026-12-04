# mqtt-operator

`mqtt-operator` runs MQTT brokers in a Kubernetes cluster, gives each
client pod a certificate to connect with, and connects brokers with
bridges. Each domain of a cluster, such as media, gets its own private
broker, and a bridge sends only the topics that you name to another
broker, such as the one that Home Assistant reads.

Nothing is built yet. [`plans/00-design.md`](plans/00-design.md) is
the design.

MIT. See [LICENSE](LICENSE).
