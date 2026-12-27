# Known issues

- PROTO Get and Subscribe are available on switch and AP targets only. Controller and gateway reads require JSON or JSON_IETF.
- Operational reads run after startup and then every 30 seconds by default. A subscription to an unloaded area can return `Unavailable`. Heartbeats can repeat the last sample through two failed reads. On the third failure gnxi-kit v1.0.0 leaves the stream open without deletes or heartbeats for that area until recovery. Clients need a freshness timeout.
- CPU percentage, temperatures in °C and optical power in dBm follow observed Network fields, not a versioned unit contract. The fan level and current scales are unverified. The port index is Network's `port_idx`, not a verified SNMP ifIndex. LLDP neighbors use both chassis and port IDs as keys; Network 10.6.109 captures lack system names.
- Remote syslog is site-wide. Network 10.6.109 defines a site `netflow` setting and `mirror_port_idx` on port overrides, but the captures show neither active switch flow export nor a mirror session. Switch applicability, mirror direction and safe writes across supported versions remain unverified. Only mirror mode is modeled, not source selection, remote mirroring or flow export.

- gNOI OS.Install is unimplemented: devices fetch firmware by URL rather than receiving an installation stream. Activate accepts only the controller's offered upgrade.
- The Network `upgrade` command takes a MAC, not a firmware version or adoption ID. The offer or adoption can change between Activate's final read and the command; neither check is atomic. The adoption check before Reboot has the same limit.

- Device management-network changes and port edits affecting the controller uplink (including its LAG) are refused unless `allow-uplink-edits` is enabled in `gateway.json`. An unidentified uplink blocks port edits, not device renames.
- The device partial PUT and provisioning transition are measured on 10.6.109. Other write response shapes, including v2 AP group writes, are not confirmed by the read-only captures.
- An accepted device PUT is not rolled back if readback fails or provisioning times out. Check the controller and device state before retrying.
- Network has no compare-and-swap for configuration writes. A concurrent edit between the last read and the write can be overwritten.
- Merge PUT, rejection of null and pattern-dependent empty-string resets are measured on portconf in 10.6.109; these rules for networkconf, wlanconf, setting and v2 apgroups, and empty-array resets, are inferred. An enum or boolean without a model default cannot be cleared; a rollback requiring that reset is incomplete.
- Omitted setting credentials survive replacement from a redacted Get. The writer receives the resulting tree, so deleting a secret setting leaf also preserves it. Set a new value to rotate it.
- Controller Sets span separate API writes. Rollback can recreate a deleted object with a different ID; references to its old ID are not restored and the Set reports incomplete rollback.
- A rename is a delete and a create, not an in-place change of name. The new object has its own ID.
- Network 11.1 identity authentication and its user/group directories are outside the model; raw identity settings survive unrelated writes.
- Sites and AP groups have capture-based tests, not `api/fields` definitions in the spec matrix.
- The 10.6.109 captures contain no RADIUS profile. The fixture's built-in `Default` profile is reconstructed from the `api/fields` definition and the ID that `global_switch` references; profile write shapes, including the server port as a number, are unverified.
- A private key entry holds only a network and a password, so `private-keys` groups keys by network and a key has no identity besides its value. Whether an SSID's own passphrase still admits clients once private keys are enabled is unverified. Private keys need WPA2 without 6 GHz; the gateway leaves that check to the controller.
- RADIUS-provided passphrases (`wpa_psk_radius` with RADIUS MAC authentication) are outside the model.
- Port profiles support only `auto` and `off` for PoE and `switch` for operation. The additional physical-port choices do not apply to profiles.
- Only `vlan-only` networks can be created, changed or deleted. Networks that require a gateway stay read-only and usable in references; gateway features are out of scope.
- A duplicate name or unresolved reference makes its site read-only. Ambiguous objects and entries with unresolved references are omitted from the configuration tree. The writer sees the edited tree, so it cannot distinguish a no-op Set on that site from no edit at all.
- The process flags `-controller-url`, `-username`, `-cert-sha256`, `-ca-file`, `-api-key-file`, `-password-file`, `-tls-cert`, `-tls-key`, `-auth-file`, `-gnsi-dir`, `-config-poll`, `-state-poll`, `-discovery-poll`, `-provision-timeout`, `-allow-uplink-edits`, `-gnoi` and `-gnsi` are gone. gNMI, gNOI and gNSI are always served.
- `-settings` and `-secrets` are required, but they can name Kubernetes stores and need no initial `gateway.json` or controller credential. Without a configured controller and its credential, the empty target serves only the gateway models. An admin can Set `/gateway/controller` with its credential, or delete it to stop discovery and remove the controller, its devices and its stored credential. The Set writes `gateway.json` to `-settings` (`ca` is PEM text) and `api-key.controller` or `password.controller` to `-secrets`. A Set can keep a credential as `redacted` only while `url`, `cert-sha256` and `ca` are unchanged.
- `/readyz` is ready before a controller is configured so clients can reach the gateway to configure it. With a controller configured, at least one target must have loaded configuration.
