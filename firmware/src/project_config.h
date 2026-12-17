#pragma once

// config.h wins when it exists. A fresh clone compiles with the example,
// which is bench mode.
#if __has_include(<config.h>)
#include <config.h>
#else
#include <config.example.h>
#endif
