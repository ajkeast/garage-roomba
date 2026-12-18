#pragma once

// Copy this file to include/config.h to override it. config.h is gitignored.
// If config.h does not exist, these defaults are compiled in and the board
// stays in USB bench-test mode (no Wi-Fi).

// Sensor interface.
// 0 = auto: probe I2C address 0x57, otherwise trig/echo.
// 1 = force the I2C unit (RCWL-9620 at 0x57).
// 2 = force the I/O unit (trig on yellow, echo on white).
#define CFG_SENSOR_MODE 0

// Desk test. Closer than this is NEAR (green). At or beyond it is FAR (blue).
// 40 cm lets the LED change as you move your hand. Use the distance to the
// near face of the parked car once this moves to the garage (often near 180).
#define CFG_CAR_THRESHOLD_CM 40.0f

// Time between printed lines. An I2C read itself waits ~120 ms, so the gap
// is whichever is longer, this period or the measurement.
#define CFG_BENCH_INTERVAL_MS 250

// How many recent good readings the median uses.
#define CFG_MEDIAN_WINDOW 5

// AtomS3 Lite Grove HY2.0-4P, from the M5Stack pin map:
//   black = GND, red = 5V, yellow = G2, white = G1.
// I2C unit: yellow = SDA, white = SCL.
// I/O unit: yellow = TRIG, white = ECHO.
#define CFG_I2C_ADDR 0x57
#define CFG_I2C_SDA 2
#define CFG_I2C_SCL 1
#define CFG_I2C_HZ 100000
// RCWL-9620 datasheet: the 24-bit word is micrometers (divide by 1000 for mm).
// Centimeters = raw / 10000. If a bench test at a known distance is 1000x
// too small, this unit is returning millimeters and the divisor should be 10.
#define CFG_I2C_CM_DIVISOR 10000.0f
#define CFG_I2C_WAIT_MS 120

#define CFG_IO_TRIG 2
#define CFG_IO_ECHO 1
// HC-SR04 style: microseconds of echo / 58 ≈ centimeters at room temperature.
#define CFG_IO_US_PER_CM 58.0f

// No echo is an error (red LED, "no reading" on the serial line). Leave this
// at -1 for the desk test so a missed pulse is obvious.
#define CFG_NO_ECHO_CM -1.0f

// Onboard WS2812C-2020, one pixel under the button. Color order is GRB.
#define CFG_LED_PIN 35
#define CFG_LED_COUNT 1
#define CFG_LED_BRIGHTNESS 40
// Front button, active low.
#define CFG_BUTTON_PIN 41

// Wi-Fi. Leave both SSIDs empty to stay in USB bench-test mode.
// Slot 1 is home Wi-Fi (practice). Slot 2 is parents' Wi-Fi (final install).
// Either or both can be filled in; WiFiMulti joins whichever one is in range
// and reconnects on its own if the connection drops.
#define CFG_WIFI_1_SSID ""
#define CFG_WIFI_1_PASS ""
#define CFG_WIFI_2_SSID ""
#define CFG_WIFI_2_PASS ""

// Telemetry endpoint and device token (the token lives only in the
// gitignored include/config.h).
#define CFG_SERVER_URL "https://garage.dinkscord.com/api/reading"
#define CFG_DEVICE_TOKEN ""

// Periodic POST interval. The board also posts once after boot and right
// away when the median crosses CFG_CAR_THRESHOLD_CM.
#define CFG_REPORT_INTERVAL_MS 30000
