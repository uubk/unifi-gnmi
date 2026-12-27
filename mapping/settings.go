package mapping

import (
	"strings"

	"github.com/uubk/gnxi-kit/v2/schema"
	"github.com/uubk/unifi-gnmi/models"
	"github.com/uubk/unifi-gnmi/unifiapi"
)

type setting struct {
	container string
	fields    []field
}

var settings = map[kind]setting{
	"super_identity": {"identity", []field{name, f("hostname", "hostname")}},
	"super_mgmt":     {"maintenance", []field{f("automatic-backups", "autobackup_enabled"), f("backup-schedule", "autobackup_cron_expr"), f("backup-timezone", "autobackup_timezone"), f("maximum-backups", "autobackup_max_files"), f("discoverable", "discoverable")}},
	"super_smtp":     {"mail", []field{f("enabled", "enabled"), f("host", "host"), f("port", "port"), f("sender", "sender"), f("use-sender", "use_sender"), f("ssl", "use_ssl"), f("authentication", "use_auth"), f("username", "username"), f("password", "x_password")}},
	"mgmt":           {"management", []field{f("device-leds", "led_enabled"), f("automatic-upgrades", "auto_upgrade"), f("upgrade-hour", "auto_upgrade_hour"), f("alerts", "alert_enabled"), f("ssh-enabled", "x_ssh_enabled"), f("ssh-username", "x_ssh_username"), f("ssh-password", "x_ssh_password"), f("ssh-keys", "x_ssh_keys")}},
	"ntp":            {"time-servers", []field{f("server-1", "ntp_server_1"), f("server-2", "ntp_server_2"), f("server-3", "ntp_server_3"), f("server-4", "ntp_server_4")}},
	"country":        {"country", []field{f("code", "code")}}, "locale": {"locale", []field{f("timezone", "timezone")}},
	"global_switch": {"switching", []field{f("spanning-tree", "stp_version"), f("jumbo-frames", "jumboframe_enabled"), f("flow-control", "flowctrl_enabled"), f("dhcp-snooping", "dhcp_snoop"), f("port-authentication", "dot1x_portctrl_enabled"), ref("fallback-network", "dot1x_fallback_networkconf_id", unifiapi.Networks), ref("radius-profile", "radiusprofile_id", unifiapi.RadiusProfiles), f("automatic-edge-detection", "auto_stp_edge_detection_enabled").from(1005), f("poe-staging-delay-ms", "poe_staging_delay_msec").from(1005), f("link-debounce-ms", "link_debounce").from(1004), f("excluded-switches", "switch_exclusions")}},
	"radio_ai":      {"channel-optimization", []field{f("enabled", "enabled"), f("schedule", "cron_expr")}},
	"connectivity":  {"wireless-uplink", []field{f("enabled", "enabled"), f("type", "uplink_type"), f("mesh-ssid", "x_mesh_essid"), f("mesh-key", "x_mesh_psk")}},
	"rsyslogd":      {"remote-syslog", []field{f("enabled", "enabled"), f("host", "ip"), f("port", "port"), f("all-contents", "log_all_contents")}},
}

// SettingKey identifies the singleton behind a settings container.
func SettingKey(container string) string {
	for k, s := range settings {
		if s.container == container {
			return string(k)
		}
	}
	return ""
}

func (k kind) global() bool { return strings.HasPrefix(string(k), "super_") }

func settingAllowsEmpty(k kind, n *schema.Node) bool {
	if _, ok := settings[k]; !ok {
		return false
	}
	return n.Type.Base == schema.String && n.Type.Pattern == "" || k == "super_smtp" && n.Name == "port" || k == "mgmt" && n.Name == "upgrade-hour"
}

func (k kind) settingModel() *schema.Node {
	root := models.Controller.Root
	if !k.global() {
		root = root.Child("sites").Child("site").Child("settings")
	}
	return root.Child(settings[k].container)
}
