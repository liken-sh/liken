package main

import (
	"slices"
	"strings"
	"testing"
	"testing/synctest"
	"time"

	"github.com/godbus/dbus/v5"
)

func TestRegistrationOnAQuietBus(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		b := watchRadio(t, true)
		for _, kind := range []string{"NameOwnerChanged", "ObjectManager", adapterInterface, mediaInterface} {
			if !slices.ContainsFunc(b.matches, func(rule string) bool { return strings.Contains(rule, kind) }) {
				t.Errorf("subscriptions %v omit %s", b.matches, kind)
			}
		}
		b.after(time.Hour, false)
		if b.reads != 13 {
			t.Errorf("got %d reads in an hour, want one initial read and 12 resyncs", b.reads)
		}
	})
}

func TestRegistrationMissedSignal(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		b := watchRadio(t, true)
		b.register(false)
		b.after(5*time.Minute+39*time.Second, false)
		b.after(time.Second, true)
	})
}

func TestRegistrationAllowsStartup(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		b := watchRadio(t, false)
		b.after(59*time.Second, false)
		b.register(true)
		b.changed()
		b.after(time.Minute, false)
	})
}

func TestRegistrationNoiseCannotMoveConfirmations(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		b := watchRadio(t, true)
		b.register(false)
		b.changed()
		for range 39 {
			time.Sleep(time.Second)
			b.changed()
		}
		b.after(0, false)
		b.after(time.Second, true)
	})
}

func TestRegistrationRestartsTheCount(t *testing.T) {
	cases := []struct {
		name      string
		interrupt func(*registrationBus)
	}{
		{"bus closed", func(b *registrationBus) { b.socket.Close() }},
		{"owner changed", func(b *registrationBus) {
			b.emit("org.freedesktop.DBus", "NameOwnerChanged", bluezService, ":1.6", ":1.9")
		}},
		{"read timeout", func(b *registrationBus) {
			b.pause("GetManagedObjects")
			b.changed()
			b.after(probeBusTimeout, false)
			b.pause("")
		}},
		{"recovered", func(b *registrationBus) {
			b.register(true)
			b.changed()
			b.register(false)
			b.changed()
		}},
		{"adapter removed", func(b *registrationBus) {
			b.publish(nil)
			b.changed()
			b.register(false)
			b.changed()
		}},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			synctest.Test(t, func(t *testing.T) {
				b := watchRadio(t, true)
				b.register(false)
				b.changed()
				b.after(21*time.Second, false)
				c.interrupt(b)
				b.after(39*time.Second, false)
				b.after(6*time.Second, true)
			})
		})
	}
}

func TestRegistrationIgnoresDeviceChatter(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		b := watchRadio(t, true)
		b.emit(managerInterface, "InterfacesAdded", dbus.ObjectPath("/device"), map[string]map[string]dbus.Variant{deviceInterface: {}})
		b.emit(managerInterface, "InterfacesRemoved", dbus.ObjectPath("/device"), []string{deviceInterface})
		b.emit(propertiesInterface, "PropertiesChanged", deviceInterface, map[string]dbus.Variant{}, []string{"UUIDs"})
		b.emit(propertiesInterface, "PropertiesChanged", adapterInterface, map[string]dbus.Variant{}, []string{"Alias"})
		if b.reads != 1 {
			t.Errorf("got %d reads after device changes, want only the initial read", b.reads)
		}
		b.emit(managerInterface, "InterfacesAdded", dbus.ObjectPath("/radio"), map[string]map[string]dbus.Variant{adapterInterface: {}})
		b.emit(managerInterface, "InterfacesRemoved", dbus.ObjectPath("/radio"), []string{mediaInterface})
		b.emit(propertiesInterface, "PropertiesChanged", mediaInterface,
			map[string]dbus.Variant{"SupportedUUIDs": dbus.MakeVariant([]string{})}, []string{})
		if b.reads != 4 {
			t.Errorf("got %d reads after adapter and profile changes, want 4", b.reads)
		}
	})
}

func TestRegistrationMissingSinceBoot(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		b := watchRadio(t, false)
		b.after(59*time.Second, false)
		b.after(time.Second, true)
	})
}

func TestRegistrationBacksOffDuringAnOutage(t *testing.T) {
	for _, method := range []string{"Hello", "AddMatch", "GetManagedObjects"} {
		t.Run(method, func(t *testing.T) {
			synctest.Test(t, func(t *testing.T) {
				b := watchRadio(t, true)
				b.pause(method)
				b.socket.Close()
				b.after(time.Minute, false)
				b.pause("")
				b.after(25*time.Second, false)
				if b.dials > 9 {
					t.Errorf("got %d connections through an outage, want retries to back off", b.dials)
				}
				if b.reads != 2 {
					t.Errorf("got %d reads through an outage, want one before and one after", b.reads)
				}
			})
		})
	}
}

func TestRegistrationChangesDuringTheFirstRead(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		b := &registrationBus{t: t, duringRead: []bool{false}}
		b.register(true)
		b.start()
		b.after(39*time.Second, false)
		b.after(time.Second, true)
	})
}

func TestRegistrationChangesDuringTheThirdMiss(t *testing.T) {
	for _, c := range []struct {
		name    string
		signals []bool
		lost    bool
	}{
		{"recovery", []bool{true}, false},
		{"another change on every read", []bool{false, false, false}, true},
	} {
		t.Run(c.name, func(t *testing.T) {
			synctest.Test(t, func(t *testing.T) {
				b := watchRadio(t, true)
				b.register(false)
				b.changed()
				b.after(21*time.Second, false)
				b.changeDuringReads(c.signals)
				b.after(19*time.Second, c.lost)
				if b.reads != 5 {
					t.Errorf("got %d reads, want startup, three misses and one fresh check", b.reads)
				}
			})
		})
	}
}

func TestRegistrationStopsDuringARead(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		b := watchRadio(t, true)
		b.pause("GetManagedObjects")
		b.changed()
		before := time.Now()
		b.cancel()
		synctest.Wait()
		select {
		case <-b.done:
		default:
			t.Fatal("the cancelled watch still waits for a reply")
		}
		if b.lost || !time.Now().Equal(before) {
			t.Error("stopping the watch reported a failure or waited for the read deadline")
		}
	})
}
