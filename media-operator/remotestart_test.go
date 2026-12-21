package main

import (
	"bytes"
	"context"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"testing/synctest"
	"time"
)

func remotePod(t *testing.T) {
	t.Helper()
	t.Setenv(remoteNamespaceVariable, "house")
	t.Setenv(remoteNameVariable, "sofa")
	t.Setenv(busAddressVariable, "mqtt://pipe")
	t.Setenv(topicBaseVariable, "")
	t.Setenv(remoteDiscoveryVariable, "")
}

func TestRemotePodRejectsMissingSettingsAndMalformedAddresses(t *testing.T) {
	for _, tc := range []struct{ name, variable, value string }{
		{"namespace", remoteNamespaceVariable, ""},
		{"remote", remoteNameVariable, ""},
		{"broker", busAddressVariable, ""},
		{"malformed", busAddressVariable, "bad"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			remotePod(t)
			t.Setenv(tc.variable, tc.value)
			_, err := readerFromEnvironment()
			mustFail(t, err)
			mustMatch(t, strings.Contains(err.Error(), tc.variable), true)
		})
	}
}

// Each file holds the events the device sends before it disappears.
// Only the kernel's EVIOCGBIT and EVIOCGNAME replies need a substitute.
func inputFixture(t *testing.T, dir string, events ...inputEvent) string {
	t.Helper()
	path := filepath.Join(dir, "event0")
	mustSucceed(t, os.WriteFile(path, eventBytes(events...), 0600))
	return path
}

func TestRemotePodPublishesAControllerThatAppearsAfterStartup(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		remotePod(t)
		r, err := readerFromEnvironment()
		mustSucceed(t, err)
		broker := podBroker(t, r.bus)
		var logged bytes.Buffer
		r.log = &logged
		dir := t.TempDir()
		r.inputPattern = filepath.Join(dir, "event*")
		r.inspect = func(_ int, path string) (openNode, bool) {
			// The next scan should see no device, like an unplug after the key.
			if err := os.Remove(path); err != nil {
				t.Error(err)
			}
			return openNode{path: path, name: "Controller", keys: bitmapOf(keyBitmapBytes, 0x130)}, true
		}
		ctx, cancel := context.WithTimeout(t.Context(), 10*nodePollDelay)
		defer cancel()
		go r.run(ctx)
		mustMatch(t, waitForString(t, broker.subs), remoteKeysTopic(defaultTopicBase, "house", "sofa"))
		online := waitForPublish(t, broker.pubs)
		mustMatch(t, online.topic, remoteAvailabilityTopic(defaultTopicBase, "house", "sofa"))
		mustMatch(t, string(online.payload), availabilityOnline)
		mustMatch(t, len(waitForPublish(t, broker.pubs).payload), 0)
		synctest.Wait()

		inputFixture(t, dir, inputEvent{Type: evAbs, Code: 1, Value: 30}, inputEvent{Type: evKey, Code: 0x130, Value: 1})
		time.Sleep(nodePollDelay)
		codes := waitForPublish(t, broker.pubs)
		mustMatch(t, codes.topic, remoteCodesTopic(defaultTopicBase, "house", "sofa"))
		mustMatch(t, string(codes.payload), `{"keys":[304]}`)
		event := waitForPublish(t, broker.pubs)
		mustMatch(t, event.topic, remoteEventsTopic(defaultTopicBase, "house", "sofa"))
		mustMatch(t, string(event.payload), `{"key":"KEY_ENTER","value":1}`)
		cleared := waitForPublish(t, broker.pubs)
		mustMatch(t, cleared.topic, codes.topic)
		mustMatch(t, len(cleared.payload), 0)
		// The broker can receive the clear before the reader logs the
		// disconnect. Cancelling then would suppress the log as a shutdown.
		synctest.Wait()
		cancel()
		synctest.Wait()
		mustMatch(t, strings.Contains(logged.String(), "controller disconnected"), true)
	})
}

func TestDiscoveryKeepsAnEventDeviceWithoutBindableCodes(t *testing.T) {
	for _, tc := range []struct {
		name, setting, verdict string
		kept                   int
	}{
		{"normal", "", "reject", 0}, {"discovery", discoveryOn, "keep", 1},
	} {
		t.Run(tc.name, func(t *testing.T) {
			remotePod(t)
			t.Setenv(remoteDiscoveryVariable, tc.setting)
			r, err := readerFromEnvironment()
			mustSucceed(t, err)
			var log bytes.Buffer
			r.log = &log
			r.inputPattern = inputFixture(t, t.TempDir())
			r.inspect = func(_ int, path string) (openNode, bool) { return openNode{path: path, name: "Motion"}, true }

			nodes := r.matchingNodes()
			defer closeNodes(nodes)
			mustMatch(t, len(nodes), tc.kept)
			mustMatch(t, strings.Contains(log.String(), `"Motion" `+tc.verdict), true)
		})
	}
}

func TestRemotePodSkipsUnavailableAndNonInputNodes(t *testing.T) {
	remotePod(t)
	t.Setenv(remoteDiscoveryVariable, discoveryOn)
	r, err := readerFromEnvironment()
	mustSucceed(t, err)
	dir := t.TempDir()
	path := inputFixture(t, dir)
	mustSucceed(t, os.Symlink("missing", filepath.Join(dir, "event1")))
	r.inputPattern = filepath.Join(dir, "event*")
	mustMatch(t, len(r.matchingNodes()), 0)

	node, err := os.Open(path)
	mustSucceed(t, err)
	defer node.Close()
	_, err = deviceName(int(node.Fd()))
	mustFail(t, err)
	r.inputPattern = "["
	mustMatch(t, len(r.matchingNodes()), 0)
}

func TestReaderShutdownReleasesAnUndeliveredPress(t *testing.T) {
	path := inputFixture(t, t.TempDir(), inputEvent{Type: evKey, Code: 0x130, Value: 1})
	file, err := os.Open(path)
	mustSucceed(t, err)
	defer file.Close()
	stop, cancel := context.WithCancel(t.Context())
	cancel()
	readNode(stop, openNode{file: file, path: path}, make(chan nodeEvent))
}
