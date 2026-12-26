# loom-plugin-ffbeast

A [loom](https://github.com/loom-racing/loom) plugin that configures and tests
[FFBeast](https://ffbeast.github.io/) force feedback wheels on Linux. It adds a Wheel
page to loom with the settings from FFBeast's Windows app:

- **Effects:** rotation, strengths, damping, soft stop, and how strong game forces are.
- **Inputs:** pins, buttons, SPI extension and analog axes.
- **Motor:** power limit, encoder, directions, gains and calibration.
- **Test forces**, so you can feel a change without starting a game.
- **Stop motor**: a big red button, or Space while the page has focus. It sets the power limit and total strength to 0 until you turn the motor back on. It needs a working USB connection, so keep the power supply switch within reach.
- **Reverse steering**: changes the steering and force directions together, only while the motor is stopped.
- **Presets** for the Effects settings.

It doesn't activate licences or flash firmware, and never reads the licence key.

## Install

```nix
# flake inputs
loom-plugin-ffbeast.url = "github:loom-racing/loom-plugin-ffbeast";

# NixOS
services.loom.plugins = [ inputs.loom-plugin-ffbeast.packages.${system}.default ];
services.udev.packages = [ inputs.loom-plugin-ffbeast.packages.${system}.default ];
```

Without Nix, build it into `~/.local/share/loom/plugins` and copy
`udev/70-ffbeast.rules` to `/etc/udev/rules.d`. Replug the wheel after adding the rule.

Then add the module to loom's config:

```toml
[[module]]
type = "ffbeast.wheel"
name = "wheel"
# [module.options]
# max_test_force = 30     # highest strength for test forces, in %
# signals = "wheel"       # publishes wheel.connected, wheel.angle (°), wheel.torque (-1..1)
```

## Using it

**Saving.** Changes work immediately, except those marked "after reboot", but the wheel
forgets them when it loses power. "Save and reboot wheel" keeps them. The motor moves the
wheel slightly as it starts, and its position then becomes the center, so point it straight
ahead and let go first. "Undo" returns to the settings from when the wheel connected.

**Test forces** go through Linux's force feedback, as a game's do. A push lasts up to 2 s and
other tests up to 15 s. They also stop with Esc, when you leave or hide the page, and when a
setting changes. They don't start while a game launched through loom is running. loom can't
see other games, so close those yourself.

**Presets** are files in `~/.config/loom/ffbeast`. They don't include the power limit, motor
setup or pins.

**Firmware.** Made for RC.26.1.x. With another version the page is read-only until you allow
changes, because the settings may be stored differently.

## Develop

```sh
nix develop
go test ./...
go build -o ~/.local/share/loom/plugins/loom-plugin-ffbeast .
```

`internal/protocol/fields.go` lists every setting: where it is in the wheel's reports, its
limits and its text on the page. The protocol follows FFBeast's
[documentation](https://ffbeast.github.io/docs/en/wheel_programming.html) and the
[WebHID port](https://github.com/shubham0x13/ffbeast-wheel-webhid-api), which covers the
settings added in RC.26.1.1.

## Contributing

Pull requests are closed. For bugs and ideas, please [open an issue](https://github.com/loom-racing/loom-plugin-ffbeast/issues).

## Licence

[MIT](LICENSE)
