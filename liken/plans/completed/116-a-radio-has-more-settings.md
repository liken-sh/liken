# A radio has more settings

Milestone 116. Proposed and built on 2026-12-27. A wireless interface
takes the bands it may use, a hidden network, WPA3 alone, and power
save, and a machine takes the country it is in. Power save is off
unless the manifest asks for it.

## The problem

Milestone 62 gave a wireless interface two fields, `ssid` and
`security`. Five things that a person sets on a radio have no field:

- **The band.** A radio moves to the access point with the best
  signal and rate, on any band. On a home cluster, a machine behind a
  television lost its link for up to 31 minutes at a time on 5 GHz.
  The link was good on 2.4 GHz, and the manifest could not say so. The
  machine moved only as a side effect of a module parameter that turns
  802.11ac off on Intel radios.
- **Power save.** The kernel's build turns it on by default
  (`CONFIG_CFG80211_DEFAULT_PS=y`), so a radio dozes between packets.
  On a machine that is always plugged in, that adds delay and saves
  nothing useful. NFS reads over a strong link took 40 ms to 1.4 s on
  one machine, and 1 to 3 ms on its wired neighbors. The only way to
  turn it off is a module parameter of one driver.
- **A hidden network.** The supplicant looks for a network that does
  not broadcast its name only when its configuration says to, so a
  machine cannot join one.
- **WPA3 alone.** `wpa-psk` joins with WPA2 or WPA3, so nobody can
  refuse WPA2.
- **The country.** The kernel uses its most restrictive rules until
  something names a country.

## The fields

```yaml
network:
  country: US
  interfaces:
    - name: wlan0
      wireless:
        ssid: mynetwork
        security: wpa-psk       # or open, or wpa3-sae
        hidden: false
        bands: [2.4GHz, 5GHz]
        powerSave: false
```

Every new field is optional.

- **`bands`** is a set of `2.4GHz`, `5GHz`, and `6GHz`, the words that
  `status` uses for the band of an access point. When it is absent,
  the radio uses every band. It is a list, because "5 and 6 GHz, and
  never 2.4" is a common rule, and one value cannot say it.
- **`hidden`** makes the radio ask for the network by name.
- **`security: wpa3-sae`** joins with SAE only and requires protected
  management frames. It reads the same passphrase file as `wpa-psk`.
- **`powerSave`** is false when absent. This changes every radio that
  exists. A machine on a battery, such as a portable telescope's, can
  set it to true.
- **`country`** is an ISO 3166 code of two capital letters. It is a
  field of the network and not of an interface, because Linux keeps
  one country for the whole machine. Some radios, many Intel ones
  among them, choose their own country and ignore it.

`open` with `6GHz` as the only band is refused, because 802.11 does
not allow an open network on 6 GHz.

## How each one reaches the radio

`wpa_supplicant` already does all of it, so `init` only writes its
configuration and sends one command:

- `bands` becomes `freq_list` in the network block, with the center
  frequency of each channel in those bands. The supplicant checks that
  list in `wpa_scan_res_match`, which decides the first join, a move
  after a background scan, a move that an access point asks for
  (802.11v), and the extra links of a Wi-Fi 7 association. Scans still
  cover every band. `scan_freq` would limit them, but the kernel can
  refuse a scan that names a channel the radio does not have. A radio
  whose own firmware chooses the access point, such as some Broadcom
  ones, takes the supplicant's choice only as a hint, so it can still
  use another band.
- `hidden` becomes `scan_ssid=1`.
- `wpa3-sae` becomes `key_mgmt=SAE FT-SAE` and `ieee80211w=2`, with no
  `psk`.
- `country` becomes the global `country=`.
- `powerSave` is `SET ps 0` or `SET ps 1` on the control socket, which
  the supplicant sends to the driver through nl80211, so it works on
  each driver that supports it. `init` sends it each time its client
  attaches, before it waits for the join. A radio with no power save
  refuses the command. `init` prints that only when the manifest asked
  for power save, and it never fails the join.

## An edit

Each field is part of `spec.network`, so an edit stages, the next boot
applies it, and a machine that cannot rejoin its cluster within ten
minutes returns to its last working manifest. `status.boot.network`
records each field, and the drift compares each one. The order of
`bands` is not drift, and neither is `false` against an absent field,
so an upgrade to this release reboots no machine twice.

A band that goes away after the edit is proven leaves the machine
offline until the band returns. When no access point answers, the
`NoCarrier` message names the bands, and WPA3 when it is required,
because either one can hide a network that is there.

## Rolling back

A release older than this one reads a proven manifest and skips the
fields that it does not know. It ignores `bands`, `powerSave`, and
`country`, which does no harm. It also ignores `hidden`, so it cannot
find a hidden network. It knows `security` and not the value `wpa3-sae`,
so it refuses the network and brings up no interface, wired ones
included. Before a rollback to such a release, set `security: wpa-psk`,
give a machine on a hidden network another path to its cluster, and wait
until `SpecConverged` is `True`.

## Set aside

- **A single `band`.** See `bands`, above.
- **The supplicant's `setband` command.** It is state in the
  supplicant's memory, so a restart loses it.
- **One access point (`bssid`).** It stops roaming.
- **WPA-Enterprise.** It needs its own credentials, and it checks a
  certificate before the machine has the time from the network. It can
  be another value of `security`, so nothing here is in its way.

## The proof

Unit tests cover the configuration, the drift, the facts, and the
schema. A fake supplicant covers the power save command.

The lab ran the rest on 2026-12-27. A guest loaded `mac80211_hwsim`,
the kernel's simulated radio, with three radios: one for the machine,
and two for `hostapd`, as access points of one network on 2.4 GHz and
5 GHz. The guest upgraded from a build without these fields, and each
edit staged and applied with one reboot.

- **No new field.** The radio chose 5 GHz, before the upgrade and after
  it, and the upgrade caused no second reboot.
- **`bands: [2.4GHz]`.** With only the 5 GHz access point on, the radio
  stayed off the network. With both on, it joined 2.4 GHz, and chose it
  again after a scan that found both. When the 2.4 GHz one stopped, the
  radio waited and did not move.
- **`hidden`.** The radio did not find a hidden network without the
  field, and joined it with the field.
- **`wpa3-sae`.** The radio ignored an access point with WPA2 alone, and
  joined one with WPA3, with `key_mgmt=SAE` and `pmf=2`.
- **`powerSave`.** The kernel reported it on when the manifest asked for
  it, and off when it did not, also after the supplicant was killed.
- **`country: DE`.** The kernel reported `country DE`.
- **A wrong passphrase with WPA3.** The access point refused the SAE
  confirm with status 1. `init` did not know that event, so status said
  that no access point answered. It now says that the passphrase was
  refused, and clears when a join succeeds.

A simulated radio shows nothing about a real driver. No real radio has
run this, and nobody has measured the delay with power save off, tried
6 GHz, or rolled a machine back past `wpa3-sae`.
