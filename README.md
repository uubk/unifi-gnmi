# unifi-gnmi

A gNMI gateway (with gNOI and gNSI) for a UniFi Network controller, release 9.0 or newer. It serves the controller and
its sites as one target and each adopted switch or access point as a target named by its MAC, through
hand-written YANG models that are mapped to the controller's internal API for each Network version.

Build with `bazel build //cmd/unifi-gnmi` or `go build ./cmd/unifi-gnmi`, or use `ghcr.io/uubk/unifi-gnmi`.
Run `unifi-gnmi -h` for its flags.

Status: pre-alpha. Not affiliated with Ubiquiti.
