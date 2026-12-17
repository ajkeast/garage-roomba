#include "sensor.h"

#include <Wire.h>

namespace {

constexpr uint32_t kMaxValidMicrometers = 5000000UL;  // 500 cm
constexpr uint32_t kEchoTimeoutUs = 30000UL;

int clampBurstWait() { return CFG_I2C_WAIT_MS < 0 ? 0 : CFG_I2C_WAIT_MS; }

}  // namespace

void DistanceSensor::startBus() {
  // The Grove unit has its own pull-ups. The internal ones cover a short cable.
  pinMode(CFG_I2C_SDA, INPUT_PULLUP);
  pinMode(CFG_I2C_SCL, INPUT_PULLUP);
  Wire.begin(CFG_I2C_SDA, CFG_I2C_SCL, CFG_I2C_HZ);
  Wire.setTimeOut(200);
  delay(20);
}

void DistanceSensor::startIoPins() {
  pinMode(CFG_IO_TRIG, OUTPUT);
  digitalWrite(CFG_IO_TRIG, LOW);
  // Pulldown so a disconnected echo pin times out instead of floating high.
  pinMode(CFG_IO_ECHO, INPUT_PULLDOWN);
  delay(10);
}

bool DistanceSensor::probe(uint8_t address) {
  Wire.beginTransmission(address);
  return Wire.endTransmission() == 0;
}

void DistanceSensor::begin() {
  const int mode = CFG_SENSOR_MODE;
  if (mode == 2) {
    kind_ = SensorKind::Io;
    i2cFound_ = false;
    fellBack_ = false;
    startIoPins();
    Serial.printf("sensor=io trig=%d echo=%d\n", CFG_IO_TRIG, CFG_IO_ECHO);
    return;
  }

  // One probe, not a full bus scan. A scan can sit on the timeout once per
  // address when the trig/echo unit is plugged in, and the first test would
  // look hung.
  startBus();
  i2cFound_ = probe(CFG_I2C_ADDR);

  if (mode == 1 || i2cFound_) {
    kind_ = SensorKind::I2c;
    fellBack_ = false;
    Serial.printf("sensor=i2c addr=0x%02X sda=%d scl=%d found=%s\n", CFG_I2C_ADDR,
                  CFG_I2C_SDA, CFG_I2C_SCL, i2cFound_ ? "yes" : "no");
    return;
  }

  // Auto mode and nothing acknowledged 0x57: this is the trig/echo unit,
  // or the cable is unplugged. I/O reads time out cleanly when unplugged.
  Wire.end();
  kind_ = SensorKind::Io;
  fellBack_ = true;
  startIoPins();
  Serial.printf("sensor=io fallback=yes trig=%d echo=%d\n", CFG_IO_TRIG, CFG_IO_ECHO);
}

Sample DistanceSensor::noEcho() {
  Sample sample{false, 0.0f, 0, "no_echo"};
  if (CFG_NO_ECHO_CM >= 0.0f) {
    sample.ok = true;
    sample.centimeters = CFG_NO_ECHO_CM;
    sample.reason = "no_echo_as_empty";
  }
  return sample;
}

Sample DistanceSensor::readI2c() {
  Sample sample{false, 0.0f, 0, "i2c_nack"};
  Wire.beginTransmission(CFG_I2C_ADDR);
  Wire.write(0x01);
  if (Wire.endTransmission() != 0) {
    return sample;
  }

  delay(clampBurstWait());

  uint8_t got = Wire.requestFrom(static_cast<uint8_t>(CFG_I2C_ADDR), static_cast<uint8_t>(3));
  if (got < 3 || Wire.available() < 3) {
    while (Wire.available() > 0) {
      Wire.read();
    }
    sample.reason = "i2c_short_read";
    return sample;
  }

  uint32_t raw = 0;
  for (int i = 0; i < 3; i++) {
    raw = (raw << 8) | static_cast<uint32_t>(Wire.read());
  }
  sample.rawMicrometers = raw;

  // Datasheet: millimeters = raw / 1000, so raw is micrometers.
  if (raw == 0 || raw > kMaxValidMicrometers || CFG_I2C_CM_DIVISOR <= 0.0f) {
    Sample missing = noEcho();
    missing.rawMicrometers = raw;
    return missing;
  }

  sample.ok = true;
  sample.centimeters = static_cast<float>(raw) / CFG_I2C_CM_DIVISOR;
  sample.reason = "ok";
  return sample;
}

Sample DistanceSensor::readIo() {
  digitalWrite(CFG_IO_TRIG, LOW);
  delayMicroseconds(2);
  digitalWrite(CFG_IO_TRIG, HIGH);
  delayMicroseconds(10);
  digitalWrite(CFG_IO_TRIG, LOW);

  unsigned long duration = pulseIn(CFG_IO_ECHO, HIGH, kEchoTimeoutUs);
  if (duration == 0 || CFG_IO_US_PER_CM <= 0.0f) {
    return noEcho();
  }

  float centimeters = static_cast<float>(duration) / CFG_IO_US_PER_CM;
  if (centimeters > 500.0f && CFG_NO_ECHO_CM >= 0.0f) {
    return noEcho();
  }
  if (centimeters < 0.5f || centimeters > 500.0f) {
    Sample missing{false, 0.0f, 0, "out_of_range"};
    return missing;
  }

  Sample sample{true, centimeters, 0, "ok"};
  return sample;
}

Sample DistanceSensor::read() {
  if (kind_ == SensorKind::I2c) {
    return readI2c();
  }
  return readIo();
}
