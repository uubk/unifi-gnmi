# Changelog

## [1.4.0](https://github.com/uubk/unifi-gnmi/compare/v1.3.3...v1.4.0) (2026-12-28)


### Features

* order RADIUS servers by the user ([cb4399c](https://github.com/uubk/unifi-gnmi/commit/cb4399c9fa792967a632fae56803b6627bbe2276))
* order RADIUS servers by the user ([1d82d39](https://github.com/uubk/unifi-gnmi/commit/1d82d398d3e98ffa0ed290a881a226600938b603))

## [1.3.3](https://github.com/uubk/unifi-gnmi/compare/v1.3.2...v1.3.3) (2026-12-28)


### Bug Fixes

* treat a WPA Enterprise SSID as having no passphrase of its own ([9f61730](https://github.com/uubk/unifi-gnmi/commit/9f61730969f302acafa1afe52fd0e161daf06ad4))
* treat a WPA Enterprise SSID as having no passphrase of its own ([8a4ec0f](https://github.com/uubk/unifi-gnmi/commit/8a4ec0f09b771f4b69d4f0785aebdf15807af42c))

## [1.3.2](https://github.com/uubk/unifi-gnmi/compare/v1.3.1...v1.3.2) (2026-12-28)


### Bug Fixes

* let a rollback pass when the controller updated broadcasting_aps ([52d9c56](https://github.com/uubk/unifi-gnmi/commit/52d9c561bc8225f4439857c32e8aa1f8916ceeda))
* SSID private keys without own passphrase; rollback past broadcasting_aps ([1124bf4](https://github.com/uubk/unifi-gnmi/commit/1124bf4b3662394ab2a28f72c7d33942538c547b))
* treat an SSID with private keys as having no passphrase of its own ([5e3992d](https://github.com/uubk/unifi-gnmi/commit/5e3992d090e7b556bb1c1c77efa2739d0936ef15))

## [1.3.1](https://github.com/uubk/unifi-gnmi/compare/v1.3.0...v1.3.1) (2026-12-28)


### Bug Fixes

* name the leaves and fields a controller write could not confirm ([8bc3c2f](https://github.com/uubk/unifi-gnmi/commit/8bc3c2f6ebbe37e25b5b70466eb785983df82b39))
* name the leaves and fields a controller write could not confirm ([c8f098f](https://github.com/uubk/unifi-gnmi/commit/c8f098f3297f7d0880e3de14b95b9d8e123e8878))

## [1.3.0](https://github.com/uubk/unifi-gnmi/compare/v1.2.0...v1.3.0) (2026-12-27)


### Features

* model RADIUS profiles and SSID private keys ([68a44bf](https://github.com/uubk/unifi-gnmi/commit/68a44bfae57d3dbde4cfe3a72243ab1532f15e51))
* report each client's network and VLAN ([c69d6d4](https://github.com/uubk/unifi-gnmi/commit/c69d6d41e7e4b46d96b7160ce9fb22386ceacd80))
* support Network 11.1.65 ([12735a6](https://github.com/uubk/unifi-gnmi/commit/12735a6ec0d018de0fe17d2d1e5c38537a287dd6))

## [1.2.0](https://github.com/uubk/unifi-gnmi/compare/v1.1.0...v1.2.0) (2026-12-18)


### Features

* always serve the gateway over TLS ([008d382](https://github.com/uubk/unifi-gnmi/commit/008d38203e4126dfced12f0e1a6b25317bfc7a8f))
* manage the controller from the gateway target ([5cce5c0](https://github.com/uubk/unifi-gnmi/commit/5cce5c0f5762df48cb772e3405d6ef5d6d12605a))


### Bug Fixes

* report the unconfigured gateway ready ([361327d](https://github.com/uubk/unifi-gnmi/commit/361327d49e3d3c9ee01fb1a5782874e587e4844c))

## [1.1.0](https://github.com/uubk/unifi-gnmi/compare/v1.0.0...v1.1.0) (2026-12-12)


### Features

* add unifitest to serve a gateway against a synthetic controller ([8377d60](https://github.com/uubk/unifi-gnmi/commit/8377d60b1be79373ccc1d8c84765407ca43e4892))
* PROTO telemetry, switch system state and unifitest ([52119b9](https://github.com/uubk/unifi-gnmi/commit/52119b90819731723307da5f3cb728129402625e))
* serve switch system, SFP and spanning-tree state ([dff1e08](https://github.com/uubk/unifi-gnmi/commit/dff1e087ee559d2682f9b38406ab8690728d03ff))


### Bug Fixes

* accept keepalive pings every 30 seconds ([ae29b41](https://github.com/uubk/unifi-gnmi/commit/ae29b41d22c5f5a2ac1b0100778978ebc69499be))
* **deps:** update gnxi-kit to v1.1.0 ([fc92511](https://github.com/uubk/unifi-gnmi/commit/fc925117c783815f679e7392032fd66e729179ae))
* **deps:** update gnxi-kit to v1.1.0 ([99284ee](https://github.com/uubk/unifi-gnmi/commit/99284ee594eb2c1d88ad04736413e9ec99a19494))
* serve PROTO Get and Subscribe on switch and AP targets ([f5543ce](https://github.com/uubk/unifi-gnmi/commit/f5543ce34eac0b0b9044fd75f0417e49a2da49a3))
* withdraw the state of a disconnected switch or AP ([9459c81](https://github.com/uubk/unifi-gnmi/commit/9459c810df12ec6935537b69aaf7329ebee7bfa7))

## 1.0.0 (2026-12-08)


### Features

* Initial import ([0ce33ef](https://github.com/uubk/unifi-gnmi/commit/0ce33ef049fe20a1e337cb0ccd38e83669c816cc))
