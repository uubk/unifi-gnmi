package models

import "github.com/uubk/gnxi-kit/v2/schema"

func controllerConfig(sites *schema.Node) *schema.Node {
	return container("controller", sites,
		container("identity", str("name"), str("hostname")),
		container("maintenance", boolean("automatic-backups"), str("backup-schedule"), str("backup-timezone"), uint("maximum-backups"), boolean("discoverable")),
		container("mail", boolean("enabled"), str("host"), number("port", 1, 65535), str("sender"), boolean("use-sender"), boolean("ssl"), boolean("authentication"), str("username"), secret("password")))
}

func number(name string, min, max int64) *schema.Node {
	n := uint(name)
	n.Type.Ranges = []schema.Range{{Min: min, Max: max}}
	return n
}

func siteSettings() *schema.Node {
	constrain := func(n *schema.Node, p string) *schema.Node { n.Type.Pattern = p; return n }
	steps := func(name string, max, step int64) *schema.Node {
		n := uint(name)
		for i := int64(0); i <= max; i += step {
			n.Type.Ranges = append(n.Type.Ranges, schema.Range{Min: i, Max: i})
		}
		return n
	}
	return container("settings",
		container("management", boolean("device-leds"), boolean("automatic-upgrades"), number("upgrade-hour", 0, 23), boolean("alerts"), boolean("ssh-enabled"), constrain(secret("ssh-username"), "[_A-Za-z0-9][-_.A-Za-z0-9]{0,29}"), constrain(secret("ssh-password"), ".{1,128}"), many(secret("ssh-keys"))),
		container("time-servers", str("server-1"), str("server-2"), str("server-3"), str("server-4")),
		container("country", constrain(str("code"), "[0-9]{1,3}")), container("locale", str("timezone")),
		container("switching", enum("spanning-tree", "stp", "rstp", "disabled"), boolean("jumbo-frames"), boolean("flow-control"), boolean("dhcp-snooping"), boolean("port-authentication"), str("fallback-network"), str("radius-profile"), boolean("automatic-edge-detection"), steps("poe-staging-delay-ms", 2000, 200), steps("link-debounce-ms", 5000, 100), many(leaf("excluded-switches", schema.MACAddress))),
		container("channel-optimization", boolean("enabled"), str("schedule")),
		container("wireless-uplink", boolean("enabled"), str("type"), secret("mesh-ssid"), secret("mesh-key")),
		container("remote-syslog", boolean("enabled"), str("host"), number("port", 1, 65535), boolean("all-contents")))
}
