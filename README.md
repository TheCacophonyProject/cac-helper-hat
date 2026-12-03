# Cac Helper Hat

This is a Raspberry Pi HAT that is intended to help with the development, update, and production of Cacophony products.

## Field updates

Sometimes a firmware update will be needed for a device like a battery in the field. This might need to be done by a user so for this use we would need to have it so there is no terminal access.

The device can be setup to run a set command when the button is pressed. So if a user has batteries that need updating we can configure the Raspberry Pi + Hat to run the update process with that button pressed.

## Production/Manufacturing

This HAT will help in the production/manufacturing of Cacophony devices.

This includes.

- Programming EEPROM on
  - Camera
  - Solar Battery
  - Spool trap
- Programming ATtiny on Solar Battery
- Programming RP2040 for spool (Over USB it will need to write micropython to it and then upload the code). Don't work on this for now as we might move away from micropython.

## Development

To help with the development of Cacophony products we need to be able to program and read debug messages of the products. This includes:

- Reading Battery serial out
- Programming RP2040 through SWD and also reading logs through RP2040. Have at look at tc2-agent to see how it read the logs from the RP2040.

## Hardware

This is a Hat designed for a Raspberry Pi 3 or Zero 2W.

The main tool for programming is by using a Tag-Connect TC2030-MCP-NL

Pinout:

1) EEPROM_/WC: Write protect for EEPROM
2) SDA: I2C SDA, used for programming EEPROM
3) Target TX/RPi RX: TX pin from target device like ATtiny, connects to a RX pin on Raspberry Pi
4) SCL: I2C SCL, used for programming EEPROM
5) GND
6) UPDI: ATtiny UPDI, used for flashing the ATtiny

There is a single button for triggering a set command to run out in the field.

Three Status LEDs (RGB)

A 0.91" 128x32 OLED (I2C, 0x3C) showing what the HAT is doing.

A 3 pin JST SH header (J103) for SWD to an RP2040, wired like the Raspberry Pi Debug Probe: SWCLK, GND, SWDIO.

Tag-Connect test pads (J3), each pin on its own GPIO, for checking the pogo pin cable: leave the RJ25 end in the
HAT and press the pogo end onto the pads.

## Software

`cac-tool` runs on the Pi. Run with no subcommand (as the `cac-tool` service does) it:

- serves a web page that everything can be driven from, so nobody needs a terminal on the Pi
- runs the job set by `hat.buttonAction` when the HAT button is pressed (field updates)
- shows what's happening on the status LEDs

The same jobs are subcommands for use from a terminal.

```
cac-tool                  Run the service: web page, HAT button and LEDs
├── tc2
│   ├── eeprom            Program the camera EEPROM
│   └── read              Show everything on the camera EEPROM
├── battery
│   ├── eeprom            Program the solar battery EEPROM
│   ├── read              Show everything on the solar battery EEPROM
│   ├── flash             Flash the ATtiny1616 over UPDI
│   ├── check             Check the ATtiny1616 answers over UPDI, without changing anything
│   └── serial            Read the battery's serial output
├── trap
│   ├── eeprom            Program the trap EEPROM
│   └── read              Show everything on the trap EEPROM
├── rp2040
│   ├── flash             Flash an RP2040 over SWD
│   └── logs              Read an RP2040's RTT logs over SWD
├── cable                 Check the pogo pin cable on the HAT's test pads
├── read                  Show everything on the connected EEPROM, whatever the board
└── update                Download the latest firmware releases
```

`cac-tool <command> --help` lists the options for each command.

### `tc2 eeprom`

Writes version 2 of the EEPROM layout. The ID is generated and the time comes from the Pi's clock.

| Option | Description |
| --- | --- |
| `--main v#.#.#` | Main PCB version |
| `--power v#.#.#` | Power PCB version |
| `--touch v#.#.#` | Touch PCB version |
| `--mic v#.#.#` | Microphone PCB version |
| `--audio-only` | Device only makes audio recordings (no Lepton module) |

### `battery eeprom` and `trap eeprom`

Both write version 1 of the EEPROM layout: one PCB version, the ID and the time from the Pi's clock.

| Option | Description |
| --- | --- |
| `--pcb v#.#.#` | PCB version |
| `--id <number>` | Device ID, matching the label on the box |

### `tc2 read`, `battery read`, `trap read` and `read`

Read the EEPROM and list every value: the layout version, the PCB version(s) (main, power, touch and mic for
a camera), audio only, the ID, when it was programmed, the CRC and the raw bytes. The device ones also say if
the layout isn't the one that device is programmed with, which usually means the wrong board is on the
cable. `read` works on any board. A bad CRC still shows the values, then fails.

```
$ sudo cac-tool tc2 read
Layout       v2
Main PCB     v0.9.0
Power PCB    v0.2.0
Touch PCB    v0.1.0
Mic PCB      v0.1.0
Audio only   no
ID           8412365977390140672 (0x74bf1d6e3a2c9000)
Programmed   2026-11-29 22:05:10 NZDT
CRC          0x3A41 ok
Raw          ca 02 00 09 00 00 02 00 ...
```

The Read EEPROM button on each tab of the web page does the same for that device.

### `battery flash`

Checks the ATtiny1616 answers, erases it, writes any fuses set in the config, then writes the firmware and
verifies it. Uses `pymcuprog` on the Pi's UART.

| Option | Description |
| --- | --- |
| `--hex <file>` | Hex file to flash. Defaults to the latest downloaded [solar-battery-firmware](https://github.com/TheCacophonyProject/solar-battery-firmware/releases) release |

### `battery serial`

Prints the status the battery sends every 10 seconds at 9600 baud: cell and pack voltages, currents,
temperatures, charger state and faults. The Pi's UART is used for UPDI, so the target TX pin
(`hat.serialRX`, GPIO17) is read with a software UART: the kernel timestamps each edge on the
pin and `cac-tool` decodes the bytes from the timings.

| Option | Description |
| --- | --- |
| `--raw` | Also print the raw bytes as they arrive |
| `--pin <gpio>` | Read a different GPIO |

The Battery tab on the web page shows the same thing. Only one thing can read the pin at a time, so close
it on the page before using the command.

### `rp2040 flash`

Doesn't use the pogo pin cable: the RP2040's SWD goes to the JST SH header (J103). Writes the ELF with
`openocd` the same way the camera does (`program <elf> verify reset exit`), so it's verified and then the
RP2040 is reset.

| Option | Description |
| --- | --- |
| `--elf <file>` | ELF to flash. Defaults to the one last uploaded on the web page, or `rp2040.firmware` in the config |

### `rp2040 logs`

Reads the RP2040's RTT log buffer over SWD, the same way `tc2-rp2040-logs` in
[tc2-agent](https://github.com/TheCacophonyProject/tc2-agent) does: `openocd` finds the buffer using the
`_SEGGER_RTT` symbol in the ELF and serves it on `rp2040.rttPort`. Firmware built with defmt (it has a
`.defmt` section, like the camera's) is decoded with `defmt-print`, so the ELF has to be what is on the
RP2040. Anything else is printed as text. It keeps reattaching when the RP2040 resets.

| Option | Description |
| --- | --- |
| `--elf <file>` | ELF that is on the RP2040. Defaults to the uploaded one. With none, the whole of RAM is searched for the buffer and it's printed as text |
| `--raw` | Print the buffer as text, without decoding defmt |

The RP2040 tab on the web page shows the same thing, and pauses while the RP2040 is being flashed. As with
`battery serial`, close it on the page before using the command, since only one thing can use the SWD pins.

### `cable`

Checks the TC2030 pogo pin cable for broken and shorted wires. Leave the RJ25 end in the HAT and press the
pogo end onto the HAT's test pads (J3), so each wire comes back to a GPIO of its own. If GND doesn't come
through it stops there, as the cable isn't on the pads, before anything is driven.

- WC and TX are driven high and low from the HAT end and read on the pads.
- SDA, SCL and UPDI stay with their kernel drivers, which send traffic down them: I2C transactions to an
  address nothing answers on (0x55), and 0x55 bytes out of the UART at 9600 baud. The pads have to see
  rising and falling edges from it, and no other pad may pick it up.
- Their pull ups and the UART's idle level should also hold those pads high, and each pad is pulled low in
  turn to check no other wire follows it.

Each wire is reported as ok or what is wrong with it, e.g. `2 SDA  FAIL no signal: saw 0 rising and 0
falling edges during I2C traffic`. UPDI needs the serial port enabled (see Setup).

### `update`

Downloads the newest release of solar-battery-firmware to `/var/lib/cac-tool`, so programming still works
without a network, and says if there's a newer `cac-tool`.

| Option | Description |
| --- | --- |
| `--self` | Also install a newer `cac-tool` from this repo's releases |
| `--force` | With `--self`, reinstall even if it isn't newer |

### Examples

```bash
# Program the EEPROM on a camera
sudo cac-tool tc2 eeprom --main v0.7.1 --power v0.2.0 --touch v0.1.0 --mic v0.1.0

# Program the EEPROM on a battery, then flash its ATtiny with the latest firmware
sudo cac-tool battery eeprom --pcb v0.3.5 --id 123
sudo cac-tool battery flash

# Flash a specific firmware build
sudo cac-tool battery flash --hex ./firmware.hex

# Watch the battery's serial output
sudo cac-tool battery serial

# Check what was written
sudo cac-tool battery read

# Flash an RP2040 and watch its logs
sudo cac-tool rp2040 flash --elf ./tc2-firmware.elf
sudo cac-tool rp2040 logs --elf ./tc2-firmware.elf

# Check a pogo pin cable
sudo cac-tool cable
```

### Web page

Open `http://<hostname>.local/`. There is a tab per product (Battery, Trap, Camera), RP2040 for uploading
an ELF, flashing it and reading the logs, and System for the cable test, firmware updates and shutting the
Pi down. A panel along the bottom shows the running job's progress and
output. Only one job runs at a time, since they share the one cable.

The values entered are saved, so a run of boards doesn't need them typed in again, and after a battery or
trap EEPROM is programmed the device ID steps up by one. There is no login, so keep the Pi on a trusted
network.

### HAT button, LEDs and display

The button runs `hat.buttonAction` from the config (`battery-flash` by default). The job names are
`tc2-eeprom`, `battery-eeprom`, `battery-flash`, `battery-check`, `trap-eeprom`, `rp2040-flash`,
`cable-test` and `update`. The EEPROM jobs use the values last saved on the web page.

The OLED shows the job running, its latest line of output and a progress bar, then `Done` or `FAILED` with
the error. When ready it shows what the button does, swapping with the Pi's IP address. Set
`hat.oled.rotate` if it's upside down.

| LEDs | Meaning |
| --- | --- |
| Red flashing | Ready, press the button |
| Blue flashing | Running |
| Green | Done |
| All three flashing | Failed |

### Configuration

`/etc/cacophony/cac-tool.yaml`, see [_release/cac-tool.yaml](_release/cac-tool.yaml) for the defaults. It
sets the web address, the UPDI UART, firmware paths, and the HAT pins:

| Setting | Default | What it is |
| --- | --- | --- |
| `hat.button` | GPIO21 | Button |
| `hat.ledRed`, `ledGreen`, `ledBlue` | GPIO11, 10, 9 | Status LEDs |
| `hat.eepromWC` | GPIO4 | `EEPROM_/WC`, driven low while an EEPROM is written |
| `hat.serialRX` | GPIO17 | Target TX, read by the software UART |
| `hat.oled` | enabled | The OLED, on the I2C bus at 0x3C |
| `hat.cableTest` | WC 13, SDA 16, TX 12, SCL 20, GND 6, UPDI 26 | The cable test pads (J3) |
| `rp2040.swclk`, `swdio` | GPIO25, 24 | SWD header (J103) |

The UPDI UART is GPIO14/15 (`/dev/serial0`), and the EEPROMs and the OLED are on I2C1 (GPIO2/3). The LEDs
are on the SPI0 pins, so leave SPI turned off.

### Setup

- Flash Raspberry Pi OS Lite (64-bit) with Raspberry Pi Imager, setting the hostname, SSH and Wi-Fi.
- Enable I2C and the serial port with `sudo raspi-config`:
  - `Interface Options` -> `I2C` -> `Yes`
  - `Interface Options` -> `Serial Port` -> login shell `No`, hardware `Yes`
- Free up the good UART for UPDI by adding to `/boot/firmware/config.txt`:

  ```
  dtoverlay=disable-bt
  ```

- Install the programming tools:

  ```bash
  sudo apt update
  sudo apt install -y pipx openocd
  pipx install pymcuprog==3.14.2.9
  sudo ln -s ~/.local/bin/pymcuprog /usr/bin/
  ```

- For decoding defmt logs from an RP2040, install `defmt-print` (this takes a while on a Pi):

  ```bash
  sudo apt install -y cargo
  cargo install defmt-print
  sudo ln -s ~/.cargo/bin/defmt-print /usr/bin/
  ```

- Install the latest `cac-tool` `.deb` from the [releases](https://github.com/TheCacophonyProject/cac-helper-hat/releases)
  with `sudo dpkg -i <package>.deb`. It starts the `cac-tool` service, and replaces the older
  `battery-programmer` package if it's installed.

## Repo layout

| Path | What it is |
| --- | --- |
| `cmd/cac-tool` | The command line and the service |
| `internal/programmer` | The jobs, the saved values, the serial and RP2040 log monitors and self update |
| `internal/prog` | Talking to the EEPROM, `pymcuprog` and `openocd` |
| `internal/cabletest` | The pogo pin cable test |
| `internal/display` | The OLED |
| `internal/softuart` | Software UART receive on a GPIO |
| `internal/battery` | Decoding the battery's status messages |
| `internal/hat` | The HAT button, LEDs and EEPROM write control |
| `internal/web` | The web page and job runner |
| `internal/releases` | Downloading and caching GitHub releases |
| `internal/config` | The config file |
| `kicad/` | The HAT's KiCad project, with the [kicad-library](https://github.com/TheCacophonyProject/kicad-library) submodule |

Clone with `git clone --recurse-submodules`, or run `git submodule update --init` in an existing clone.

### Development

`./run.sh pi@<hostname>.local` cross compiles, copies the binary to the Pi and runs the service there
(stopping the packaged one first). Add arguments to run a subcommand instead, e.g.
`./run.sh pi@<hostname>.local battery serial --raw`.

Still to do:

- Programming the spool RP2040 over USB with MicroPython (on hold, as it may move away from MicroPython).
- No ATtiny fuse values are set in the default config yet.
