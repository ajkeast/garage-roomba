#include <Adafruit_NeoPixel.h>

#include <string.h>

#include <HTTPClient.h>
#include <WiFi.h>
#include <WiFiClientSecure.h>
#include <WiFiMulti.h>

#include "project_config.h"
#include "sensor.h"

#if !defined(ARDUINO_USB_CDC_ON_BOOT) || ARDUINO_USB_CDC_ON_BOOT != 1
#error Build with ARDUINO_USB_CDC_ON_BOOT=1 (see platformio.ini). USB serial will not appear without it.
#endif
#if !defined(ARDUINO_USB_MODE) || ARDUINO_USB_MODE != 1
#error Build with ARDUINO_USB_MODE=1 (see platformio.ini). USB serial will not appear without it.
#endif

// Desk check for the AtomS3 Lite and the M5Stack ultrasonic unit.
// Prints one distance line about every 250 ms.
// If a Wi-Fi SSID is set in include/config.h, joins home or parents' Wi-Fi
// with WiFiMulti and POSTs the median distance to CFG_SERVER_URL.

namespace {

constexpr int kMedianCap = 8;

Adafruit_NeoPixel gPixel(CFG_LED_COUNT, CFG_LED_PIN, NEO_GRB + NEO_KHZ800);
DistanceSensor gSensor;

float gMedian[kMedianCap];
uint8_t gMedianCount = 0;
uint8_t gMedianPos = 0;
bool gButtonDown = false;

int medianWindow() {
  int window = CFG_MEDIAN_WINDOW;
  if (window < 1) {
    return 1;
  }
  if (window > kMedianCap) {
    return kMedianCap;
  }
  return window;
}

float medianOf(float *values, int count) {
  for (int i = 1; i < count; i++) {
    float key = values[i];
    int j = i - 1;
    while (j >= 0 && values[j] > key) {
      values[j + 1] = values[j];
      j--;
    }
    values[j + 1] = key;
  }
  if ((count % 2) == 1) {
    return values[count / 2];
  }
  return (values[(count / 2) - 1] + values[count / 2]) * 0.5f;
}

void pushMedian(float centimeters) {
  int window = medianWindow();
  gMedian[gMedianPos] = centimeters;
  gMedianPos = static_cast<uint8_t>((gMedianPos + 1) % window);
  if (gMedianCount < window) {
    gMedianCount++;
  }
}

bool rollingMedian(float *out) {
  if (gMedianCount == 0) {
    return false;
  }
  float copy[kMedianCap];
  int count = gMedianCount;
  int window = medianWindow();
  if (count > window) {
    count = window;
  }
  for (int i = 0; i < count; i++) {
    copy[i] = gMedian[i];
  }
  *out = medianOf(copy, count);
  return true;
}

void showColor(uint8_t red, uint8_t green, uint8_t blue) {
  gPixel.setPixelColor(0, gPixel.Color(red, green, blue));
  gPixel.show();
}

void lampTest() {
  showColor(120, 0, 0);
  delay(180);
  showColor(0, 120, 0);
  delay(180);
  showColor(0, 40, 140);
  delay(180);
}

const char *nearFar(float centimeters) {
  if (centimeters < CFG_CAR_THRESHOLD_CM) {
    return "NEAR";
  }
  return "FAR";
}

void showNearFar(const char *level) {
  if (strcmp(level, "NEAR") == 0) {
    showColor(0, 140, 30);
  } else {
    showColor(0, 40, 160);
  }
}

void printInches(float centimeters) {
  Serial.print(centimeters / 2.54f, 1);
  Serial.print(" in");
}

void printSample(const Sample &sample) {
  float median = 0;
  bool haveMedian = rollingMedian(&median);

  Serial.print(gSensor.modeName());
  Serial.print("  ");
  if (!sample.ok) {
    showColor(160, 0, 0);
    Serial.print("no reading (");
    Serial.print(sample.reason);
    Serial.print(")");
    if (sample.rawMicrometers != 0) {
      Serial.print("  raw ");
      Serial.print(sample.rawMicrometers);
    }
    if (haveMedian) {
      Serial.print("  last median ");
      Serial.print(median, 1);
      Serial.print(" cm");
    }
    Serial.println("  RED");
    return;
  }

  const char *level = nearFar(sample.centimeters);
  showNearFar(level);
  if (gSensor.kind() == SensorKind::I2c) {
    Serial.print("raw ");
    Serial.print(sample.rawMicrometers);
    Serial.print("  ");
  }
  Serial.print(sample.centimeters, 1);
  Serial.print(" cm  ");
  printInches(sample.centimeters);
  Serial.print("  median ");
  Serial.print(median, 1);
  Serial.print(" cm  ");
  Serial.print(level);
  Serial.print("  threshold ");
  Serial.print(CFG_CAR_THRESHOLD_CM, 0);
  Serial.println(" cm");
}

void noteButton() {
  bool down = digitalRead(CFG_BUTTON_PIN) == LOW;
  if (down && !gButtonDown) {
    Serial.println("button");
  }
  gButtonDown = down;
}


#ifndef CFG_WIFI_1_SSID
#define CFG_WIFI_1_SSID ""
#endif
#ifndef CFG_WIFI_1_PASS
#define CFG_WIFI_1_PASS ""
#endif
#ifndef CFG_WIFI_2_SSID
#define CFG_WIFI_2_SSID ""
#endif
#ifndef CFG_WIFI_2_PASS
#define CFG_WIFI_2_PASS ""
#endif
#ifndef CFG_SERVER_URL
#define CFG_SERVER_URL ""
#endif
#ifndef CFG_DEVICE_TOKEN
#define CFG_DEVICE_TOKEN ""
#endif
#ifndef CFG_REPORT_INTERVAL_MS
#define CFG_REPORT_INTERVAL_MS 30000
#endif

WiFiMulti gWifi;
bool gWifiEnabled = false;
bool gPostedOnce = false;
bool gHavePostedLevel = false;
bool gLastNear = false;
uint32_t gLastPostMs = 0;
uint32_t gLastWifiLogMs = 0;
bool gLastWifiUp = false;

bool ssidSet(const char *ssid) { return ssid != nullptr && ssid[0] != '\0'; }

void wifiBegin() {
  bool one = ssidSet(CFG_WIFI_1_SSID);
  bool two = ssidSet(CFG_WIFI_2_SSID);
  if (!one && !two) {
    Serial.println("Wi-Fi: no SSID set in include/config.h, staying in USB bench mode.");
    return;
  }
  gWifiEnabled = true;
  WiFi.mode(WIFI_STA);
  WiFi.setAutoReconnect(true);
  if (one) {
    gWifi.addAP(CFG_WIFI_1_SSID, CFG_WIFI_1_PASS);
  }
  if (two) {
    gWifi.addAP(CFG_WIFI_2_SSID, CFG_WIFI_2_PASS);
  }
  Serial.print("Wi-Fi: looking for");
  if (one) {
    Serial.print(" home \"");
    Serial.print(CFG_WIFI_1_SSID);
    Serial.print("\"");
  }
  if (two) {
    Serial.print(" parents \"");
    Serial.print(CFG_WIFI_2_SSID);
    Serial.print("\"");
  }
  Serial.println();
  Serial.print("Wi-Fi: posting to ");
  Serial.println(CFG_SERVER_URL);
}

// Non-blocking-ish: WiFiMulti.run() returns quickly once connected and only
// scans when disconnected, so the ~4 Hz serial log keeps flowing.
void wifiMaintain() {
  if (!gWifiEnabled) {
    return;
  }
  bool up = gWifi.run(4000) == WL_CONNECTED;
  uint32_t now = millis();
  if (up != gLastWifiUp || (!up && now - gLastWifiLogMs > 15000)) {
    if (up) {
      Serial.print("Wi-Fi: connected to \"");
      Serial.print(WiFi.SSID());
      Serial.print("\"  ");
      Serial.print(WiFi.localIP());
      Serial.print("  rssi ");
      Serial.println(WiFi.RSSI());
    } else {
      Serial.println("Wi-Fi: not connected, will retry.");
    }
    gLastWifiUp = up;
    gLastWifiLogMs = now;
  }
}

void postReading(const char *why) {
  if (!gWifiEnabled || WiFi.status() != WL_CONNECTED || !ssidSet(CFG_SERVER_URL)) {
    return;
  }
  float median = 0;
  bool have = rollingMedian(&median);

  String body = "{\"distance_cm\":";
  if (have) {
    body += String(median, 1);
  } else {
    body += "null";
  }
  body += ",\"sensor_mode\":\"";
  body += gSensor.modeName();
  body += "\",\"rssi\":";
  body += String(WiFi.RSSI());
  body += ",\"wifi_ssid\":\"";
  body += WiFi.SSID();
  body += "\",\"uptime_s\":";
  body += String(millis() / 1000);
  body += "}";

  HTTPClient http;
  http.setTimeout(5000);
  bool began;
  WiFiClientSecure secure;
  WiFiClient plain;
  String url = CFG_SERVER_URL;
  if (url.startsWith("https://")) {
    secure.setInsecure();
    began = http.begin(secure, url);
  } else {
    began = http.begin(plain, url);
  }
  int code = -1;
  if (began) {
    http.addHeader("Content-Type", "application/json");
    http.addHeader("Authorization", String("Bearer ") + CFG_DEVICE_TOKEN);
    code = http.POST(body);
    http.end();
  }
  Serial.print("POST (");
  Serial.print(why);
  Serial.print(") ");
  Serial.print(body);
  Serial.print("  -> ");
  if (code > 0) {
    Serial.println(code);
  } else {
    Serial.println(HTTPClient::errorToString(code));
  }
  gPostedOnce = true;
  gLastPostMs = millis();
}

void maybePost() {
  if (!gWifiEnabled || WiFi.status() != WL_CONNECTED) {
    return;
  }
  float median = 0;
  bool have = rollingMedian(&median);
  bool near = have && median < CFG_CAR_THRESHOLD_CM;

  if (!gPostedOnce) {
    if (have || millis() > 10000) {
      postReading("boot");
      gHavePostedLevel = have;
      gLastNear = near;
    }
    return;
  }
  if (have && (!gHavePostedLevel || near != gLastNear)) {
    gHavePostedLevel = true;
    gLastNear = near;
    postReading("threshold");
    return;
  }
  if (millis() - gLastPostMs >= static_cast<uint32_t>(CFG_REPORT_INTERVAL_MS)) {
    postReading("interval");
  }
}

}  // namespace

void setup() {
  Serial.begin(115200);
  gPixel.begin();
  gPixel.setBrightness(CFG_LED_BRIGHTNESS);
  pinMode(CFG_BUTTON_PIN, INPUT_PULLUP);
  lampTest();

  uint32_t start = millis();
  while (!Serial && (millis() - start) < 1500) {
    delay(10);
  }

  Serial.println();
  Serial.println("garage-bay sensor check");
  Serial.println("Wave a hand in front of the ultrasonic unit.");
  Serial.println("Green = closer than the threshold, blue = farther, red = no reading.");
  Serial.print("threshold ");
  Serial.print(CFG_CAR_THRESHOLD_CM, 0);
  Serial.println(" cm");
  gSensor.begin();
  wifiBegin();
  if (gSensor.kind() == SensorKind::I2c) {
    Serial.println("I2C scale check: at about 30 cm, raw should be near 300000.");
    Serial.println("If raw is near 300 instead, set CFG_I2C_CM_DIVISOR to 10 in include/config.h.");
  }
}

void loop() {
  uint32_t started = millis();
  noteButton();
  Sample sample = gSensor.read();
  if (sample.ok) {
    pushMedian(sample.centimeters);
  }
  printSample(sample);
  wifiMaintain();
  maybePost();

  uint32_t elapsed = millis() - started;
  if (elapsed < static_cast<uint32_t>(CFG_BENCH_INTERVAL_MS)) {
    delay(static_cast<uint32_t>(CFG_BENCH_INTERVAL_MS) - elapsed);
  }
}
