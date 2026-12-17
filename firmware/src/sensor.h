#pragma once

#include <Arduino.h>

#include "project_config.h"

// One measurement. reason is a short literal: "ok", "no_echo",
// "no_echo_as_empty", "out_of_range", "i2c_nack", or "i2c_short_read".
struct Sample {
  bool ok;
  float centimeters;
  uint32_t rawMicrometers;
  const char *reason;
};

enum class SensorKind { I2c, Io };

// M5Stack Ultrasonic Distance Unit, both variants of the RCWL-9620 board.
// Auto mode probes I2C 0x57 and falls back to trig/echo on the same Grove pins.
class DistanceSensor {
 public:
  void begin();
  Sample read();

  SensorKind kind() const { return kind_; }
  bool i2cFound() const { return i2cFound_; }
  bool fellBackToIo() const { return fellBack_; }
  const char *modeName() const { return kind_ == SensorKind::I2c ? "i2c" : "io"; }

 private:
  void startBus();
  void startIoPins();
  bool probe(uint8_t address);
  Sample readI2c();
  Sample readIo();
  Sample noEcho();

  SensorKind kind_ = SensorKind::Io;
  bool i2cFound_ = false;
  bool fellBack_ = false;
};
