# Sensor check

Flash this on the AtomS3 Lite, open the serial monitor, and move your hand in front of the ultrasonic unit. Each line is one reading. The RGB LED follows it.

- Green: closer than 40 cm
- Blue: 40 cm or farther
- Red: no reading

Nothing here joins Wi-Fi. A missed reading stays red on purpose, so a loose cable cannot look like an empty garage.

The sketch probes I2C address `0x57` once at boot. If that address answers, it uses the I2C unit (write `0x01`, wait 120 ms, read 3 bytes). If it does not, it uses the trig/echo unit on the same Grove plug. Yellow is GPIO2 (SDA or TRIG). White is GPIO1 (SCL or ECHO).

## What a good line looks like

```
garage-bay sensor check
Wave a hand in front of the ultrasonic unit.
Green = closer than the threshold, blue = farther, red = no reading.
threshold 40 cm
sensor=i2c addr=0x57 sda=2 scl=1 found=yes
I2C scale check: at about 30 cm, raw should be near 300000.
i2c  raw 243200  24.3 cm  9.6 in  median 24.3 cm  NEAR  threshold 40 cm
i2c  raw 812000  81.2 cm  32.0 in  median 80.4 cm  FAR  threshold 40 cm
```

An I/O unit prints `io` and no `raw` field. Press the front button and a line that says `button` should appear.

Hold the sensor about 30 cm from a wall. The centimeters should sit near 30 and move when you move the sensor. On the I2C unit, `raw` at that distance should be near 300000. If `raw` is near 300 and the centimeters are tiny, copy `include/config.example.h` to `include/config.h` and set `CFG_I2C_CM_DIVISOR` to `10`, then upload again.

## Flash it on Windows

Use a USB-C data cable. A charge-only cable never shows a COM port.

1. Install [VS Code](https://code.visualstudio.com/) and the PlatformIO IDE extension, or install the command line tool with `pip install platformio`.
2. Open the `firmware` folder (the one that contains `platformio.ini`), not the repo root.
3. Plug in the AtomS3 Lite. In Device Manager, under Ports, note which COM port appears.
4. Put the board in download mode. Press and hold the small **reset** button (not the large front button) for about 2 seconds, until the internal green LED lights, then release it. The green LED goes out. Device Manager may switch to a different COM port here. That new port is the one to upload to. It often shows up as "USB JTAG/serial debug unit".
5. Upload, using the download-mode COM port:

```
pio run -t upload --upload-port COM5
```

In the PlatformIO extension the same action is the Upload arrow. If it cannot see the port, use the port picker, or set `upload_port = COM5` in `platformio.ini`.

6. When the upload ends with `Hash of data verified`, press the reset button once, briefly, so the sketch starts.
7. The running sketch uses a different COM port than the bootloader, often named "USB Serial Device". Find that port, then:

```
pio device monitor --port COM6 --baud 115200
```

Leave this window open and wave your hand. Quit the monitor with Ctrl+C.

`platformio.ini` turns off RTS and DTR on the monitor so opening it does not shove the chip back into the bootloader. Close any other program that has the COM port open (Arduino Serial Monitor, PuTTY) before uploading.

If upload stops at `No serial data received` or `Failed to connect`, the board is not in download mode or the COM port is the wrong one. Hold reset until the green LED lights, release, check Device Manager again, and retry the new port.

You do not need to create `include/config.h` for this test. The defaults in `include/config.example.h` are what gets compiled.

## If the LED stays red

The boot line says which mode it picked.

- `sensor=i2c ... found=no` means nothing answered at `0x57`, and later lines are the trig/echo fallback. Reseat the Grove plug (black/red/yellow/white, latch toward the board) and aim the sensor at something within a few meters.
- `sensor=io fallback=yes` together with endless `no_echo` usually means the I2C unit was not detected. Force it with a config file:

```
copy include\config.example.h include\config.h
```

Set `#define CFG_SENSOR_MODE 1` for the I2C unit, or `2` for the trig/echo unit. Upload again.

- `i2c_nack` or `i2c_short_read` is a cable or mode problem, not a distance.
- `out_of_range` means a pulse came back but it was not between 0.5 cm and 500 cm.

## Board

M5Stack AtomS3 Lite, ESP32-S3FN8, 8 MB flash, no PSRAM. USB serial is native USB CDC at 115200, not a UART adapter. The onboard LED is one WS2812C on GPIO35. The front button is GPIO41, active low.
