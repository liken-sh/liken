package main

// The Bridges that would copy a message without end. A bridge copies
// each message that matches its topics, also a message that another
// bridge copied, because Mosquitto marks no message as copied. A bridge
// whose remote end is its own local broker copies each message back to
// the broker it came from, again and again. Two Bridges between the same
// two managed Brokers, one each way, loop the same way when their
// topics overlap. A bridge does not loop with itself on a Both topic,
// because MQTT 5's no local option keeps its own copies from coming
// back.
//
// The operator refuses a Bridge whose remote end is its local end, and
// the later of two Bridges that loop. It does not look for a longer
// cycle through three or more Brokers, or through an external Broker,
// whose own bridges the operator cannot read. The Bridge guide says so.

import (
	"cmp"
	"fmt"
	"slices"
	"strings"
)

// isLocal answers whether a Bridge's remote end is its local end: the
// same Broker, or a Broker at the local end's address.
func isLocal(local, remote *broker) bool {
	return local == remote || addressOf(local) == addressOf(remote)
}

// copyRule is one direction of one topic of a Bridge: a message on the
// broker from that matches fromFilter is copied to the broker to, on a
// topic that matches toFilter.
type copyRule struct {
	from, to             string
	fromFilter, toFilter string
	pattern              string
}

// copyRules answers the rules of each topic of a Bridge whose remote
// end is the Broker remoteKey.
func copyRules(b *bridge, remoteKey string) []copyRule {
	localKey := b.Namespace + "/" + b.Spec.Local.BrokerName
	var rules []copyRule
	for _, topic := range b.Spec.Topics {
		local, remote := topic.LocalPrefix+topic.Pattern, topic.RemotePrefix+topic.Pattern
		if topic.Direction != directionIn {
			rules = append(rules, copyRule{localKey, remoteKey, local, remote, topic.Pattern})
		}
		if topic.Direction == directionIn || topic.Direction == directionBoth {
			rules = append(rules, copyRule{remoteKey, localKey, remote, local, topic.Pattern})
		}
	}
	return rules
}

// loopOf answers a pair of rules, one of each Bridge, that copy a
// message from one broker to the other and back.
func loopOf(first, second []copyRule) (copyRule, copyRule, bool) {
	for _, there := range first {
		for _, back := range second {
			if there.to == back.from && back.to == there.from &&
				filtersOverlap(there.toFilter, back.fromFilter) && filtersOverlap(back.toFilter, there.fromFilter) {
				return there, back, true
			}
		}
	}
	return copyRule{}, copyRule{}, false
}

// refuseLoops refuses the later of each two Bridges between two managed
// Brokers that loop. The earlier Bridge is the one with the older
// creationTimestamp, then the one first in the order of
// namespace/name, so every pass refuses the same one. A Bridge that the
// pass refused for another reason copies nothing, so it loops with no
// other.
func refuseLoops(bridges []bridge, brokers map[string]*broker, outcomes map[string]bridgeOutcome) {
	type candidate struct {
		b     *bridge
		key   string
		rules []copyRule
	}
	var candidates []candidate
	for index := range bridges {
		b := &bridges[index]
		key := b.Namespace + "/" + b.Name
		outcome, found := outcomes[key]
		remoteKey := b.remoteNamespace() + "/" + b.Spec.Remote.BrokerName
		if !found || outcome.reason != "" || outcome.unknown || !brokers[remoteKey].managed() {
			continue
		}
		candidates = append(candidates, candidate{b, key, copyRules(b, remoteKey)})
	}
	slices.SortFunc(candidates, func(x, y candidate) int {
		return cmp.Or(x.b.CreationTimestamp.Compare(y.b.CreationTimestamp.Time), strings.Compare(x.key, y.key))
	})
	var kept []candidate
	for _, c := range candidates {
		looped := false
		for _, earlier := range kept {
			there, back, loops := loopOf(earlier.rules, c.rules)
			if !loops {
				continue
			}
			outcomes[c.key] = bridgeOutcome{reason: reasonLoop, message: fmt.Sprintf(
				"The Bridge %s copies %s from the Broker %s to %s, and this Bridge copies %s back, so Mosquitto would copy each message between the two without end; change spec.topics so that no topic is copied both ways by two Bridges",
				earlier.key, there.fromFilter, there.from, there.to, back.fromFilter)}
			looped = true
			break
		}
		if !looped {
			kept = append(kept, c)
		}
	}
}

// filtersOverlap answers whether one topic matches both MQTT topic
// filters. A + matches one level, and a # matches the rest of the
// topic, including no level at all, as weather/# matches weather.
func filtersOverlap(a, b string) bool {
	x, y := strings.Split(a, "/"), strings.Split(b, "/")
	for i := 0; ; i++ {
		switch {
		case i < len(x) && x[i] == "#", i < len(y) && y[i] == "#":
			return true
		case i == len(x) || i == len(y):
			return i == len(x) && i == len(y)
		case x[i] != y[i] && x[i] != "+" && y[i] != "+":
			return false
		}
	}
}
