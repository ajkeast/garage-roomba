#include <Adafruit_NeoPixel.h>

#include <string.h>

#include "project_config.h"
#include "sensor.h"

#if !defined(ARDUINO_USB_CDC_ON_BOOT) || ARDUINO_USB_CDC_ON_BOOT != 1
#error Build with ARDUINO_USB_CDC_ON_BOOT=1 (see platformio.ini). USB serial will not appear without it.
#endif
#if !defined(ARDUINO_USB_MODE) || ARDUINO_USB_MODE != 1
#error Build with ARDUINO_USB_MODE=1 (see platformio.ini). USB serial will not appear without it.
#endif

// Desk check for the AtomS3 Lite and the M5Stack ultrasonic unit.
// Prints one distance line about every 250 ms. No Wi-Fi.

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

  uint32_t elapsed = millis() - started;
  if (elapsed < static_cast<uint32_t>(CFG_BENCH_INTERVAL_MS)) {
    delay(static_cast<uint32_t>(CFG_BENCH_INTERVAL_MS) - elapsed);
  }
}
